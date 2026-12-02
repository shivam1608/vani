//go:build integration

package media

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emiago/sipgo"
	"github.com/emiago/sipgo/sip"
	"github.com/gorilla/websocket"
)

func freeUDPPort(t *testing.T) int {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).Port
}

func TestInboundCallMediaPath(t *testing.T) {
	mediaPort := freeUDPPort(t)
	mediaAddr := net.JoinHostPort("127.0.0.1", itoa(mediaPort))

	var wsMu sync.Mutex
	var wsConn *websocket.Conn
	events := make(chan map[string]any, 32)
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		wsMu.Lock()
		wsConn = conn
		wsMu.Unlock()
		go func() {
			for {
				var msg map[string]any
				if err := conn.ReadJSON(&msg); err != nil {
					return
				}
				events <- msg
			}
		}()
	})
	wsServer := httptest.NewServer(mux)
	defer wsServer.Close()
	wsURL := "ws" + strings.TrimPrefix(wsServer.URL, "http") + "/ws"

	incoming := make(chan IncomingInfo, 1)
	states := make(chan string, 32)

	srv, err := NewServer(ServerConfig{
		Listen:      mediaAddr,
		SIPAddr:     net.JoinHostPort("127.0.0.1", itoa(freeUDPPort(t))),
		Advertise:   "127.0.0.1",
		ContactUser: "vani",
		LocalRealm:  "vani",
		RecordDir:   t.TempDir(),
		Logger:      nil,
	}, Callbacks{
		OnIncoming: func(ctx context.Context, info IncomingInfo) (*IncomingPlan, error) {
			incoming <- info
			return &IncomingPlan{
				SID:        "CAtest",
				AccountSID: "ACtest",
				Direction:  "inbound",
				TwiML: &TwiML{Connect: &Stream{
					URL:   wsURL,
					Name:  "test",
					Track: "inbound",
				}},
			}, nil
		},
		OnState: func(call *Call, prev, next string) {
			states <- next
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()

	// Client RTP socket.
	rtpConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer rtpConn.Close()
	localRTP := rtpConn.LocalAddr().(*net.UDPAddr).Port

	ua, err := sipgo.NewUA()
	if err != nil {
		t.Fatal(err)
	}
	defer ua.Close()
	cli, err := sipgo.NewClient(ua, sipgo.WithClientHostname("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	contact := sip.ContactHeader{Address: sip.Uri{
		Scheme: "sip", User: "tester", Host: "127.0.0.1", Port: freeUDPPort(t),
	}}
	dialogs := sipgo.NewDialogClientCache(cli, contact)

	from := &sip.FromHeader{
		DisplayName: "Jio Caller",
		Address:     sip.Uri{Scheme: "sip", User: "+919999999999", Host: "127.0.0.1", Port: contact.Address.Port},
	}
	from.Params.Add("tag", sip.GenerateTagN(16))
	recipient := sip.Uri{Scheme: "sip", User: "vani", Host: "127.0.0.1", Port: mediaPort}
	invite := sip.NewRequest(sip.INVITE, recipient)
	invite.AppendHeader(from)
	invite.AppendHeader(&contact)
	invite.AppendHeader(sip.NewHeader("X-Jio-Caller-ID", "+919999999999"))
	contentType := sip.ContentTypeHeader("application/sdp")
	invite.AppendHeader(&contentType)
	offer := buildOffer("127.0.0.1", localRTP)
	invite.SetBody(offer)

	callCtx, callCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer callCancel()
	sess, err := dialogs.WriteInvite(callCtx, invite)
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.WaitAnswer(callCtx, sipgo.AnswerOptions{}); err != nil {
		t.Fatal(err)
	}
	if sess.InviteResponse.StatusCode != 200 {
		t.Fatalf("unexpected status %d", sess.InviteResponse.StatusCode)
	}
	info, err := parseAnswer(sess.InviteResponse.Body())
	if err != nil {
		t.Fatal(err)
	}
	if info.PayloadType != payloadPCMU && info.PayloadType != payloadPCMA {
		t.Fatalf("unexpected payload type %d", info.PayloadType)
	}
	if err := sess.Ack(callCtx); err != nil {
		t.Fatal(err)
	}

	select {
	case got := <-incoming:
		if got.From != "+919999999999" {
			t.Fatalf("caller id = %q", got.From)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no incoming callback")
	}

	// Wait for the Twilio Media Stream handshake.
	var streamSID string
	deadline := time.After(5 * time.Second)
	for streamSID == "" {
		select {
		case msg := <-events:
			if msg["event"] == "start" {
				start, _ := msg["start"].(map[string]any)
				streamSID, _ = start["streamSid"].(string)
			}
		case <-deadline:
			t.Fatal("media stream did not start")
		}
	}

	// RTP -> WebSocket.
	rtpPacket := make([]byte, 12+rtpFrameSamples)
	rtpPacket[0] = 0x80
	rtpPacket[1] = info.PayloadType & 0x7f
	binary.BigEndian.PutUint16(rtpPacket[2:4], 1)
	binary.BigEndian.PutUint32(rtpPacket[4:8], 160)
	binary.BigEndian.PutUint32(rtpPacket[8:12], rand.Uint32())
	for i := 12; i < len(rtpPacket); i++ {
		rtpPacket[i] = 0xaa
	}
	if _, err := rtpConn.WriteToUDP(rtpPacket, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: info.RemotePort}); err != nil {
		t.Fatal(err)
	}
	deadline = time.After(3 * time.Second)
	gotInbound := false
	for !gotInbound {
		select {
		case msg := <-events:
			if msg["event"] != "media" {
				continue
			}
			media, _ := msg["media"].(map[string]any)
			payload, _ := media["payload"].(string)
			decoded, err := base64.StdEncoding.DecodeString(payload)
			if err == nil && len(decoded) == rtpFrameSamples && decoded[0] == 0xaa {
				gotInbound = true
			}
		case <-deadline:
			t.Fatal("no inbound media event")
		}
	}

	// WebSocket -> RTP.
	wsMu.Lock()
	conn := wsConn
	wsMu.Unlock()
	if conn == nil {
		t.Fatal("no websocket connection")
	}
	outPayload := bytes.Repeat([]byte{0x55}, rtpFrameSamples)
	if err := conn.WriteJSON(map[string]any{
		"event":     "media",
		"streamSid": streamSID,
		"media": map[string]any{
			"payload": base64.StdEncoding.EncodeToString(outPayload),
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := rtpConn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2048)
	gotOutbound := false
	for !gotOutbound {
		n, _, err := rtpConn.ReadFromUDP(buf)
		if err != nil {
			t.Fatalf("no outbound RTP: %v", err)
		}
		if n >= 12+rtpFrameSamples && bytes.Equal(buf[12:12+rtpFrameSamples], outPayload) {
			gotOutbound = true
		}
	}

	// BYE should complete the call.
	if err := sess.Bye(callCtx); err != nil {
		t.Fatal(err)
	}
	deadline = time.After(3 * time.Second)
	for {
		select {
		case state := <-states:
			if terminalState(state) {
				return
			}
		case <-deadline:
			t.Fatal("call did not reach a terminal state")
		}
	}
}

func TestInboundGatherAction(t *testing.T) {
	mediaPort := freeUDPPort(t)
	mediaAddr := net.JoinHostPort("127.0.0.1", itoa(mediaPort))

	digits := make(chan string, 1)
	action := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		select {
		case digits <- r.Form.Get("Digits"):
		default:
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, `<Response><Hangup/></Response>`)
	}))
	defer action.Close()

	tw, err := ParseTwiML([]byte(`<Response><Gather action="` + action.URL + `" numDigits="1" timeout="5"><Say voice="woman">Press five.</Say></Gather></Response>`))
	if err != nil {
		t.Fatal(err)
	}

	srv, err := NewServer(ServerConfig{
		Listen:      mediaAddr,
		SIPAddr:     net.JoinHostPort("127.0.0.1", itoa(freeUDPPort(t))),
		Advertise:   "127.0.0.1",
		ContactUser: "vani",
		LocalRealm:  "vani",
		RecordDir:   t.TempDir(),
	}, Callbacks{
		OnIncoming: func(ctx context.Context, info IncomingInfo) (*IncomingPlan, error) {
			return &IncomingPlan{
				SID:        "CAgather",
				AccountSID: "ACtest",
				Direction:  "inbound",
				From:       info.From,
				To:         info.To,
				TwiML:      tw,
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()

	rtpConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer rtpConn.Close()
	localRTP := rtpConn.LocalAddr().(*net.UDPAddr).Port

	ua, err := sipgo.NewUA()
	if err != nil {
		t.Fatal(err)
	}
	defer ua.Close()
	cli, err := sipgo.NewClient(ua, sipgo.WithClientHostname("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	contact := sip.ContactHeader{Address: sip.Uri{
		Scheme: "sip", User: "tester", Host: "127.0.0.1", Port: freeUDPPort(t),
	}}
	dialogs := sipgo.NewDialogClientCache(cli, contact)

	from := &sip.FromHeader{
		DisplayName: "Jio Caller",
		Address:     sip.Uri{Scheme: "sip", User: "+919999999999", Host: "127.0.0.1", Port: contact.Address.Port},
	}
	from.Params.Add("tag", sip.GenerateTagN(16))
	recipient := sip.Uri{Scheme: "sip", User: "vani", Host: "127.0.0.1", Port: mediaPort}
	invite := sip.NewRequest(sip.INVITE, recipient)
	invite.AppendHeader(from)
	invite.AppendHeader(&contact)
	invite.AppendHeader(sip.NewHeader("X-Jio-Caller-ID", "+919999999999"))
	contentType := sip.ContentTypeHeader("application/sdp")
	invite.AppendHeader(&contentType)
	invite.SetBody(buildOffer("127.0.0.1", localRTP))

	callCtx, callCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer callCancel()
	sess, err := dialogs.WriteInvite(callCtx, invite)
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.WaitAnswer(callCtx, sipgo.AnswerOptions{}); err != nil {
		t.Fatal(err)
	}
	if sess.InviteResponse.StatusCode != 200 {
		t.Fatalf("unexpected status %d", sess.InviteResponse.StatusCode)
	}
	answer, err := parseAnswer(sess.InviteResponse.Body())
	if err != nil {
		t.Fatal(err)
	}
	if answer.DTMFType == 0 {
		t.Fatal("no telephone-event payload in answer")
	}
	if err := sess.Ack(callCtx); err != nil {
		t.Fatal(err)
	}

	packet := make([]byte, 16)
	packet[0] = 0x80
	packet[1] = answer.DTMFType
	binary.BigEndian.PutUint16(packet[2:4], 1)
	binary.BigEndian.PutUint32(packet[4:8], 160)
	binary.BigEndian.PutUint32(packet[8:12], rand.Uint32())
	packet[12] = 5
	packet[13] = 10
	binary.BigEndian.PutUint16(packet[14:16], 160)
	time.Sleep(150 * time.Millisecond)
	if _, err := rtpConn.WriteToUDP(packet, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: answer.RemotePort}); err != nil {
		t.Fatal(err)
	}

	select {
	case got := <-digits:
		if got != "5" {
			t.Fatalf("Digits = %q, want 5", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("gather action was not called")
	}
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
