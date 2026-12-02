package media

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/emiago/sipgo"
	"github.com/emiago/sipgo/sip"
)

const (
	CallQueued     = "queued"
	CallInitiated  = "initiated"
	CallRinging    = "ringing"
	CallInProgress = "in-progress"
	CallCompleted  = "completed"
	CallBusy       = "busy"
	CallFailed     = "failed"
	CallNoAnswer   = "no-answer"
	CallCanceled   = "canceled"
)

func terminalState(state string) bool {
	switch state {
	case CallCompleted, CallBusy, CallFailed, CallNoAnswer, CallCanceled:
		return true
	}
	return false
}

type Call struct {
	SID        string
	AccountSID string
	Direction  string
	From       string
	To         string
	Headers    map[string]string
	ParentSID  string

	mu        sync.RWMutex
	state     string
	errText   string
	created   time.Time
	started   *time.Time
	answered  *time.Time
	ended     *time.Time
	duration  int
	streams   []*mediaStream
	recorder  *Recorder
	recording bool

	rtp        *RTP
	dialog     *sipgo.DialogClientSession
	inbound    *sipgo.DialogServerSession
	cancel     context.CancelFunc
	cancelErr  context.CancelCauseFunc
	answerSDP  []byte
	endOnce    sync.Once
	mediaCtx   context.Context
	mediaStop  context.CancelFunc
	flowCancel context.CancelFunc
	dtmfCh     chan string
	forwardRTP *RTP
	forwardSIP *sipgo.DialogClientSession
	server     *Server
}

type CallSnapshot struct {
	SID        string     `json:"sid"`
	AccountSID string     `json:"account_sid"`
	Direction  string     `json:"direction"`
	From       string     `json:"from"`
	To         string     `json:"to"`
	State      string     `json:"state"`
	Error      string     `json:"error,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	AnsweredAt *time.Time `json:"answered_at,omitempty"`
	EndedAt    *time.Time `json:"ended_at,omitempty"`
	Duration   int        `json:"duration"`
}

func (c *Call) Snapshot() CallSnapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return CallSnapshot{
		SID: c.SID, AccountSID: c.AccountSID, Direction: c.Direction,
		From: c.From, To: c.To, State: c.state, Error: c.errText,
		CreatedAt: c.created, StartedAt: c.started, AnsweredAt: c.answered,
		EndedAt: c.ended, Duration: c.duration,
	}
}

func (c *Call) State() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state
}

func (c *Call) Answered() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.answered != nil
}

func (c *Call) setState(next, errText string) {
	c.mu.Lock()
	if c.state == next && errText == c.errText {
		c.mu.Unlock()
		return
	}
	if terminalState(c.state) && !terminalState(next) {
		c.mu.Unlock()
		return
	}
	prev := c.state
	c.state = next
	if errText != "" {
		c.errText = errText
	}
	now := time.Now()
	if next == CallRinging && c.started == nil {
		c.started = &now
	}
	if next == CallInitiated && c.started == nil {
		c.started = &now
	}
	if next == CallInProgress {
		if c.started == nil {
			c.started = &now
		}
		if c.answered == nil {
			c.answered = &now
		}
	}
	if terminalState(next) {
		if c.ended == nil {
			c.ended = &now
		}
		if c.answered != nil && c.duration == 0 {
			c.duration = int(now.Sub(*c.answered).Seconds())
		}
	}
	c.mu.Unlock()

	if c.server != nil && c.server.callbacks.OnState != nil {
		c.server.callbacks.OnState(c, prev, next)
	}
}

func (c *Call) finish(state, errText string) {
	c.endOnce.Do(func() {
		c.setState(state, errText)
		c.mu.Lock()
		streams := append([]*mediaStream(nil), c.streams...)
		c.streams = nil
		recorder := c.recorder
		c.recorder = nil
		flowCancel := c.flowCancel
		c.flowCancel = nil
		forwardRTP := c.forwardRTP
		c.forwardRTP = nil
		forwardSIP := c.forwardSIP
		c.forwardSIP = nil
		c.mu.Unlock()

		if flowCancel != nil {
			flowCancel()
		}
		if forwardRTP != nil {
			forwardRTP.Close()
		}
		if forwardSIP != nil {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = forwardSIP.Bye(ctx)
			}()
		}

		for _, stream := range streams {
			stream.Close()
		}
		if recorder != nil {
			path, duration, err := recorder.Close()
			if err == nil && c.server != nil && c.server.callbacks.OnRecording != nil {
				c.server.callbacks.OnRecording(c, path, duration)
			}
		}
		if c.rtp != nil {
			c.rtp.Close()
		}
		if c.mediaStop != nil {
			c.mediaStop()
		}
		if c.server != nil {
			c.server.unregister(c)
		}
	})
}

func (c *Call) runOutbound(ctx context.Context, sess *sipgo.DialogClientSession) {
	err := sess.WaitAnswer(ctx, sipgo.AnswerOptions{
		Username: c.server.cfg.LocalUser,
		Password: c.server.cfg.LocalPassword,
		OnResponse: func(res *sip.Response) error {
			switch res.StatusCode {
			case 180, 183:
				c.setState(CallRinging, "")
			}
			return nil
		},
	})
	if err != nil {
		state := CallFailed
		var responseErr sipgo.ErrDialogResponse
		switch {
		case errors.As(err, &responseErr):
			switch responseErr.Res.StatusCode {
			case 486, 600:
				state = CallBusy
			case 408, 480:
				state = CallNoAnswer
			case 487:
				state = CallCanceled
			case 603:
				state = CallBusy
			}
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded),
			errors.Is(err, sipgo.WaitAnswerForceCancelErr):
			state = CallCanceled
		}
		c.finish(state, err.Error())
		return
	}

	if c.State() == CallCanceled {
		return
	}
	info, err := parseAnswer(sess.InviteResponse.Body())
	if err != nil {
		c.finish(CallFailed, err.Error())
		return
	}
	if err := c.rtp.SetRemote(info.RemoteIP, info.RemotePort, info.PayloadType, info.DTMFType); err != nil {
		c.finish(CallFailed, err.Error())
		return
	}
	c.rtp.Start()
	if err := sess.Ack(ctx); err != nil {
		c.finish(CallFailed, err.Error())
		return
	}
	c.mu.Lock()
	c.answerSDP = sess.InviteResponse.Body()
	c.mu.Unlock()

	sess.OnState(func(state sip.DialogState) {
		if state == sip.DialogStateEnded {
			c.finish(CallCompleted, "")
		}
	})
	c.setState(CallInProgress, "")
	if c.server.callbacks.OnAnswered != nil {
		c.server.callbacks.OnAnswered(c)
	}
}

func (c *Call) waitInbound() {
	<-c.inbound.Context().Done()
	c.finish(CallCompleted, "")
}

func (c *Call) startStream(stream Stream, sendOnly bool) {
	if stream.URL == "" {
		c.server.logf("call %s: stream URL is empty", c.SID)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ms, err := newMediaStream(ctx, StreamConfig{
		URL:          stream.URL,
		Name:         stream.Name,
		CustomParams: stream.Params,
		SendOnly:     sendOnly,
	}, c)
	if err != nil {
		c.server.logf("call %s: stream failed: %v", c.SID, err)
		return
	}
	c.mu.Lock()
	if terminalState(c.state) {
		c.mu.Unlock()
		ms.Close()
		return
	}
	c.streams = append(c.streams, ms)
	c.mu.Unlock()
	c.server.logf("call %s: media stream connected (%s)", c.SID, stream.URL)
}

func (c *Call) handleDTMF(digit string) {
	c.mu.RLock()
	forwardRTP := c.forwardRTP
	c.mu.RUnlock()
	if forwardRTP != nil {
		forwardRTP.SendDTMF(digit)
	}
	select {
	case c.dtmfCh <- digit:
	default:
	}
	if c.server != nil && c.server.callbacks.OnDTMF != nil {
		c.server.callbacks.OnDTMF(c, digit)
	}
}

func (c *Call) audioFromRTP(payloadType uint8, payload []byte) {
	muLaw := toMuLaw(payloadType, payload)
	c.mu.RLock()
	recorder := c.recorder
	streams := append([]*mediaStream(nil), c.streams...)
	forwardRTP := c.forwardRTP
	c.mu.RUnlock()
	if recorder != nil {
		recorder.WriteMuLaw(muLaw)
	}
	for _, stream := range streams {
		stream.SendAudio(muLaw)
	}
	if forwardRTP != nil && len(muLaw) > 0 {
		out := muLaw
		if forwardRTP.PayloadType() == payloadPCMA {
			out = muLawToPCMA(out)
		}
		forwardRTP.SendAudio(out)
	}
}

func (c *Call) audioFromStream(payload []byte) {
	if c.rtp == nil || len(payload) == 0 {
		return
	}
	if c.rtp.PayloadType() == payloadPCMA {
		payload = muLawToPCMA(payload)
	}
	c.rtp.SendAudio(payload)
}

func (c *Call) clearOutbound() {
	if c.rtp != nil {
		c.rtp.ClearOutbound()
	}
}

func (c *Call) sendDTMF(digits string) {
	if c.rtp != nil && digits != "" {
		go c.rtp.SendDTMF(digits)
	}
}

func (c *Call) SendDigits(digits string) {
	c.sendDTMF(digits)
}

func (c *Call) streamClosed(stream *mediaStream) {
	c.mu.Lock()
	for i, existing := range c.streams {
		if existing == stream {
			c.streams = append(c.streams[:i], c.streams[i+1:]...)
			break
		}
	}
	c.mu.Unlock()
}

func (c *Call) startRecording() {
	c.mu.Lock()
	if c.recorder != nil {
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	recorder, err := NewRecorder(c.server.recordingPath(c.SID))
	if err != nil {
		c.server.logf("call %s: recording failed: %v", c.SID, err)
		return
	}
	c.mu.Lock()
	if terminalState(c.state) {
		c.mu.Unlock()
		recorder.Close()
		return
	}
	c.recorder = recorder
	c.recording = true
	c.mu.Unlock()
	c.server.logf("call %s: recording started", c.SID)
}

// Hangup ends the call. It is safe to call more than once.
func (c *Call) Hangup(ctx context.Context) {
	state := c.State()
	if terminalState(state) {
		return
	}
	if state == CallInitiated || state == CallQueued || state == CallRinging {
		if c.cancelErr != nil {
			c.cancelErr(sipgo.WaitAnswerForceCancelErr)
			return
		}
		if c.cancel != nil {
			c.cancel()
			return
		}
	}
	byeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if c.dialog != nil {
		if err := c.dialog.Bye(byeCtx); err == nil {
			c.finish(CallCompleted, "")
			return
		}
	}
	if c.inbound != nil {
		_ = c.inbound.Bye(byeCtx)
	}
	c.finish(CallCompleted, "")
}

func (c *Call) SetRecording(enabled bool) {
	c.mu.Lock()
	c.recording = enabled
	c.mu.Unlock()
}

func (c *Call) StartRecording() {
	c.startRecording()
}

func (c *Call) MediaInfo() map[string]any {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := map[string]any{}
	if c.rtp != nil {
		out["rtp_port"] = c.rtp.LocalPort()
		out["rtp_remote"] = c.rtp.RemoteString()
		out["payload_type"] = c.rtp.PayloadType()
	}
	out["streams"] = len(c.streams)
	out["recording"] = c.recorder != nil
	return out
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func sipUser(raw string) string {
	value := strings.TrimSpace(raw)
	value = strings.Trim(value, "<>")
	if i := strings.Index(strings.ToLower(value), "sip:"); i >= 0 {
		value = value[i+4:]
	} else if i := strings.Index(strings.ToLower(value), "sips:"); i >= 0 {
		value = value[i+5:]
	}
	if i := strings.IndexAny(value, "@;>"); i >= 0 {
		value = value[:i]
	}
	return strings.TrimSpace(value)
}
