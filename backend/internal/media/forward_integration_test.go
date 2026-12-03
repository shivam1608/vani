//go:build integration

package media

import (
	"bytes"
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/emiago/sipgo"
	"github.com/emiago/sipgo/sip"
)

type forwardTargetServer struct {
	rtp      *RTP
	ready    chan struct{}
	received chan []byte
}

func startForwardTarget(t *testing.T, port int) (*forwardTargetServer, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ua, err := sipgo.NewUA(sipgo.WithUserAgent("VaniForwardTarget/1.0"))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	client, err := sipgo.NewClient(ua, sipgo.WithClientHostname("127.0.0.1"))
	if err != nil {
		cancel()
		ua.Close()
		t.Fatal(err)
	}
	server, err := sipgo.NewServer(ua)
	if err != nil {
		cancel()
		ua.Close()
		t.Fatal(err)
	}
	contact := sip.ContactHeader{Address: sip.Uri{
		Scheme: "sip", User: "target", Host: "127.0.0.1", Port: port,
	}}
	dialogs := sipgo.NewDialogServerCache(client, contact)
	rtp, err := NewRTP(0, 0)
	if err != nil {
		cancel()
		ua.Close()
		t.Fatal(err)
	}
	target := &forwardTargetServer{
		rtp:      rtp,
		ready:    make(chan struct{}),
		received: make(chan []byte, 16),
	}
	var readyOnce sync.Once

	server.OnInvite(func(req *sip.Request, tx sip.ServerTransaction) {
		dlg, err := dialogs.ReadInvite(req, tx)
		if err != nil {
			tx.Respond(sip.NewResponseFromRequest(req, 400, "Bad Request", nil))
			return
		}
		answer, info, err := buildAnswer("127.0.0.1", rtp.LocalPort(), req.Body())
		if err != nil {
			_ = dlg.Respond(488, "Not Acceptable Here", nil)
			return
		}
		if err := rtp.SetRemote(info.RemoteIP, info.RemotePort, info.PayloadType, info.DTMFType); err != nil {
			_ = dlg.Respond(500, "Server Internal Error", nil)
			return
		}
		rtp.SetCallbacks(func(payloadType uint8, payload []byte) {
			if len(payload) != rtpFrameSamples {
				return
			}
			select {
			case target.received <- append([]byte(nil), payload...):
			default:
			}
		}, nil)
		rtp.Start()
		_ = dlg.RespondSDP(answer)
		readyOnce.Do(func() { close(target.ready) })
	})
	server.OnAck(func(req *sip.Request, tx sip.ServerTransaction) {
		_ = dialogs.ReadAck(req, tx)
	})
	server.OnBye(func(req *sip.Request, tx sip.ServerTransaction) {
		_ = dialogs.ReadBye(req, tx)
	})

	ready := make(chan struct{}, 1)
	listenCtx := context.WithValue(ctx, sipgo.ListenReadyCtxKey, sipgo.ListenReadyCtxValue(ready))
	go func() {
		_ = server.ListenAndServe(listenCtx, "udp", net.JoinHostPort("127.0.0.1", itoa(port)))
	}()
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("target SIP server did not start")
	}

	stop := func() {
		rtp.Close()
		cancel()
		_ = server.Close()
		_ = ua.Close()
	}
	return target, stop
}

func TestForwardToSIP(t *testing.T) {
	targetPort := freeUDPPort(t)
	target, stopTarget := startForwardTarget(t, targetPort)
	defer stopTarget()

	mediaPort := freeUDPPort(t)
	mediaAddr := net.JoinHostPort("127.0.0.1", itoa(mediaPort))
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
				SID:        "CAforward",
				AccountSID: "ACtest",
				Direction:  "inbound",
				TwiML: &TwiML{Forward: &Forward{
					URI: "sip:target@127.0.0.1:" + itoa(targetPort),
				}},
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
	answer, err := parseAnswer(sess.InviteResponse.Body())
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.Ack(callCtx); err != nil {
		t.Fatal(err)
	}

	select {
	case <-target.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("target did not answer the forwarded INVITE")
	}

	// Target -> Jio leg.
	payload := bytes.Repeat([]byte{0x55}, rtpFrameSamples)
	target.rtp.SendAudio(payload)
	if err := rtpConn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2048)
	gotTargetToJio := false
	for !gotTargetToJio {
		n, _, err := rtpConn.ReadFromUDP(buf)
		if err != nil {
			t.Fatalf("no RTP from target: %v", err)
		}
		if n >= 12+rtpFrameSamples && bytes.Equal(buf[12:12+rtpFrameSamples], payload) {
			gotTargetToJio = true
		}
	}

	// Jio leg -> target.
	jioPayload := bytes.Repeat([]byte{0xaa}, rtpFrameSamples)
	rtpPacket := make([]byte, 12+len(jioPayload))
	rtpPacket[0] = 0x80
	rtpPacket[1] = answer.PayloadType & 0x7f
	rtpPacket[2] = 0
	rtpPacket[3] = 1
	rtpPacket[4] = 0
	rtpPacket[5] = 0
	rtpPacket[6] = 0
	rtpPacket[7] = 160
	rtpPacket[8] = 0
	rtpPacket[9] = 0
	rtpPacket[10] = 0
	rtpPacket[11] = 1
	copy(rtpPacket[12:], jioPayload)
	if _, err := rtpConn.WriteToUDP(rtpPacket, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: answer.RemotePort}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-target.received:
		if !bytes.Equal(got, jioPayload) {
			t.Fatalf("target received %d bytes, want %d", len(got), len(jioPayload))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("target did not receive forwarded RTP")
	}

	_ = sess.Bye(callCtx)
}
