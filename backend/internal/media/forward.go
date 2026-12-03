package media

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/emiago/sipgo"
	"github.com/emiago/sipgo/sip"
)

type forwardTarget struct {
	user string
	host string
	port int
}

func (c *Call) startForward(ctx context.Context, forward Forward) {
	if c.server == nil {
		return
	}
	c.mu.RLock()
	already := c.forwardSIP != nil
	c.mu.RUnlock()
	if already {
		return
	}

	target, err := parseForwardURI(forward.URI)
	if err != nil {
		c.logf("call %s: invalid forward URI %q: %v", c.SID, forward.URI, err)
		c.Hangup(ctx)
		return
	}

	localIP := c.server.localIPForTarget(target.host, target.port)
	mediaPort := c.server.mediaSIPPort()
	targetRTP, err := NewRTP(c.server.cfg.RTPMin, c.server.cfg.RTPMax)
	if err != nil {
		c.logf("call %s: forward RTP allocation failed: %v", c.SID, err)
		c.Hangup(ctx)
		return
	}
	offer := buildOffer(localIP, targetRTP.LocalPort())

	contact := sip.ContactHeader{Address: sip.Uri{
		Scheme: "sip", User: c.server.cfg.ContactUser, Host: localIP, Port: mediaPort,
	}}
	fromUser := forwardUser(c.From)
	if fromUser == "" {
		fromUser = c.server.cfg.ContactUser
	}
	from := &sip.FromHeader{
		DisplayName: "Vani",
		Address:     sip.Uri{Scheme: "sip", User: fromUser, Host: localIP, Port: mediaPort},
	}
	from.Params.Add("tag", sip.GenerateTagN(16))
	recipient := sip.Uri{Scheme: "sip", User: target.user, Host: target.host, Port: target.port}

	invite := sip.NewRequest(sip.INVITE, recipient)
	invite.AppendHeader(from)
	invite.AppendHeader(&contact)
	invite.AppendHeader(sip.NewHeader("X-Vani-Call-SID", c.SID))
	contentType := sip.ContentTypeHeader("application/sdp")
	invite.AppendHeader(&contentType)
	invite.SetBody(offer)

	dialCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	c.logf("call %s: forwarding to %s", c.SID, forward.URI)
	sess, err := c.server.dialogCli.WriteInvite(dialCtx, invite)
	if err != nil {
		targetRTP.Close()
		c.logf("call %s: forward INVITE failed: %v", c.SID, err)
		c.Hangup(ctx)
		return
	}
	c.server.mu.Lock()
	if cid := sess.InviteRequest.CallID(); cid != nil {
		c.server.byCallID[cid.Value()] = c
	}
	c.server.mu.Unlock()
	if err := sess.WaitAnswer(dialCtx, sipgo.AnswerOptions{}); err != nil {
		targetRTP.Close()
		c.logf("call %s: forward answer failed: %v", c.SID, err)
		c.Hangup(ctx)
		return
	}
	if sess.InviteResponse.StatusCode != sip.StatusOK {
		targetRTP.Close()
		c.logf("call %s: forward answered %s", c.SID, sess.InviteResponse.StartLine())
		c.Hangup(ctx)
		return
	}
	info, err := parseAnswer(sess.InviteResponse.Body())
	if err != nil {
		targetRTP.Close()
		c.logf("call %s: forward SDP invalid: %v", c.SID, err)
		c.Hangup(ctx)
		return
	}
	if err := targetRTP.SetRemote(info.RemoteIP, info.RemotePort, info.PayloadType, info.DTMFType); err != nil {
		targetRTP.Close()
		c.logf("call %s: forward RTP setup failed: %v", c.SID, err)
		c.Hangup(ctx)
		return
	}

	targetRTP.SetCallbacks(func(payloadType uint8, payload []byte) {
		muLaw := toMuLaw(payloadType, payload)
		c.mu.RLock()
		jioRTP := c.rtp
		c.mu.RUnlock()
		if jioRTP == nil || len(muLaw) == 0 {
			return
		}
		out := muLaw
		if jioRTP.PayloadType() == payloadPCMA {
			out = muLawToPCMA(out)
		}
		jioRTP.SendAudio(out)
	}, func(digit string) {
		c.SendDigits(digit)
	})

	c.mu.Lock()
	if terminalState(c.state) {
		c.mu.Unlock()
		targetRTP.Close()
		_ = sess.Bye(context.Background())
		return
	}
	c.forwardRTP = targetRTP
	c.forwardSIP = sess
	c.mu.Unlock()

	if err := sess.Ack(ctx); err != nil {
		c.logf("call %s: forward ACK failed: %v", c.SID, err)
		c.Hangup(ctx)
		return
	}
	targetRTP.Start()

	sess.OnState(func(state sip.DialogState) {
		if state == sip.DialogStateEnded {
			c.mu.RLock()
			current := c.forwardSIP == sess
			c.mu.RUnlock()
			if current {
				go c.Hangup(context.Background())
			}
		}
	})
	c.logf("call %s: forward connected to %s", c.SID, forward.URI)
}

func (c *Call) forwarding() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.forwardSIP != nil
}

func (s *Server) mediaSIPPort() int {
	_, portText, err := net.SplitHostPort(s.cfg.Listen)
	if err == nil {
		if port, convErr := strconv.Atoi(portText); convErr == nil && port > 0 {
			return port
		}
	}
	return s.contact.Address.Port
}

func (s *Server) localIPForTarget(host string, port int) string {
	conn, err := net.DialTimeout("udp4", net.JoinHostPort(host, strconv.Itoa(port)), 2*time.Second)
	if err == nil {
		local := conn.LocalAddr()
		_ = conn.Close()
		if addr, ok := local.(*net.UDPAddr); ok && addr.IP != nil && !addr.IP.IsUnspecified() {
			return addr.IP.String()
		}
	}
	if s.cfg.Advertise != "" {
		return s.cfg.Advertise
	}
	return "127.0.0.1"
}

func parseForwardURI(value string) (forwardTarget, error) {
	original := strings.TrimSpace(value)
	original = strings.Trim(original, "<>")
	if !strings.HasPrefix(strings.ToLower(original), "sip:") {
		return forwardTarget{}, errors.New("forward URI must start with sip:")
	}
	rest := original[4:]
	rest = strings.Trim(rest, "<>")
	if index := strings.Index(rest, ";"); index >= 0 {
		rest = rest[:index]
	}
	if rest == "" {
		return forwardTarget{}, errors.New("missing SIP target")
	}

	user := ""
	hostPort := rest
	if index := strings.Index(rest, "@"); index >= 0 {
		user = rest[:index]
		hostPort = rest[index+1:]
	}
	if hostPort == "" {
		return forwardTarget{}, errors.New("missing SIP host")
	}

	host := hostPort
	port := 5060
	if strings.Contains(hostPort, ":") {
		parsedHost, parsedPort, err := net.SplitHostPort(hostPort)
		if err != nil {
			return forwardTarget{}, fmt.Errorf("invalid SIP host/port: %w", err)
		}
		host = parsedHost
		parsed, err := strconv.Atoi(parsedPort)
		if err != nil || parsed <= 0 || parsed > 65535 {
			return forwardTarget{}, errors.New("invalid SIP port")
		}
		port = parsed
	}
	if strings.Contains(host, ":") {
		return forwardTarget{}, errors.New("IPv6 forwarding is not supported")
	}
	if strings.TrimSpace(host) == "" {
		return forwardTarget{}, errors.New("missing SIP host")
	}
	return forwardTarget{user: user, host: host, port: port}, nil
}

func forwardUser(value string) string {
	user := strings.TrimSpace(value)
	user = strings.Trim(user, "<>")
	lower := strings.ToLower(user)
	if index := strings.Index(lower, "sip:"); index >= 0 {
		user = user[index+4:]
	} else if index := strings.Index(lower, "sips:"); index >= 0 {
		user = user[index+5:]
	}
	if index := strings.Index(user, "@"); index >= 0 {
		user = user[:index]
	}
	return strings.TrimSpace(user)
}
