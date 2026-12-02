package media

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxTwiMLDepth = 8

// ApplyTwiML starts a fresh TwiML flow, replacing any flow already running.
func (c *Call) ApplyTwiML(tw *TwiML) {
	if tw == nil {
		return
	}
	c.mu.Lock()
	if c.flowCancel != nil {
		c.flowCancel()
	}
	base := c.mediaCtx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	c.flowCancel = cancel
	c.mu.Unlock()
	go c.executeTwiML(ctx, tw, 0)
}

func (c *Call) executeTwiML(ctx context.Context, tw *TwiML, depth int) {
	if tw == nil || ctx.Err() != nil || terminalState(c.State()) {
		return
	}
	if depth > maxTwiMLDepth {
		c.logf("call %s: TwiML redirect limit reached", c.SID)
		return
	}
	steps := tw.steps
	if len(steps) == 0 {
		steps = legacyTwiMLSteps(tw)
	}
	for _, step := range steps {
		if ctx.Err() != nil || terminalState(c.State()) {
			return
		}
		switch step.kind {
		case "say":
			if step.say != nil {
				c.playSay(ctx, *step.say)
			}
		case "play":
			if step.play != nil {
				c.playAudio(ctx, *step.play)
			}
		case "pause":
			if step.pause != nil {
				c.playPause(ctx, *step.pause)
			}
		case "gather":
			if step.gather != nil && c.runGather(ctx, step.gather, tw.baseURL, depth) {
				return
			}
		case "stream":
			if step.stream != nil {
				go c.startStream(*step.stream, step.sendOnly)
			}
		case "record":
			if step.record != nil || c.recording {
				c.startRecording()
			}
		case "hangup":
			c.Hangup(ctx)
			return
		case "reject":
			c.Hangup(ctx)
			return
		case "dial":
			c.logf("call %s: <Dial> is not implemented yet", c.SID)
		case "forward":
			if step.forward != nil {
				c.startForward(ctx, *step.forward)
				return
			}
		case "redirect":
			if step.redirect != nil && c.runRedirect(ctx, step.redirect, tw.baseURL, depth) {
				return
			}
		}
	}
}

func legacyTwiMLSteps(tw *TwiML) []twimlStep {
	var steps []twimlStep
	if tw.Connect != nil {
		steps = append(steps, twimlStep{kind: "stream", stream: tw.Connect})
	}
	if tw.Start != nil {
		steps = append(steps, twimlStep{kind: "stream", stream: tw.Start, sendOnly: true})
	}
	for _, text := range tw.Says {
		steps = append(steps, twimlStep{kind: "say", say: &sayVerb{Text: text, Loop: 1}})
	}
	for i := range tw.Plays {
		steps = append(steps, twimlStep{kind: "play", play: &tw.Plays[i]})
	}
	for i := range tw.Pauses {
		steps = append(steps, twimlStep{kind: "pause", pause: &tw.Pauses[i]})
	}
	if tw.Record != nil {
		steps = append(steps, twimlStep{kind: "record", record: tw.Record})
	}
	if tw.Forward != nil {
		steps = append(steps, twimlStep{kind: "forward", forward: tw.Forward})
	}
	if tw.Redirect != "" {
		method := strings.ToUpper(strings.TrimSpace(tw.RedirectMethod))
		if method != http.MethodGet {
			method = http.MethodPost
		}
		steps = append(steps, twimlStep{kind: "redirect", redirect: &redirectVerb{URL: tw.Redirect, Method: method}})
	}
	if tw.Hangup {
		steps = append(steps, twimlStep{kind: "hangup"})
	}
	if tw.Reject != "" {
		steps = append(steps, twimlStep{kind: "reject", reject: tw.Reject})
	}
	return steps
}

func (c *Call) playSay(ctx context.Context, say sayVerb) {
	if c.server == nil || c.server.tts == nil {
		c.logf("call %s: TTS engine unavailable", c.SID)
		return
	}
	audio, err := c.server.tts.synthesize(ctx, say.Text, say.Language, say.Voice)
	if err != nil {
		c.logf("call %s: <Say> failed: %v", c.SID, err)
		return
	}
	if len(audio) == 0 {
		return
	}
	loops := say.Loop
	if loops < 1 {
		loops = 1
	}
	for i := 0; i < loops; i++ {
		if ctx.Err() != nil {
			return
		}
		c.playMuLaw(ctx, audio)
	}
}

func (c *Call) playAudio(ctx context.Context, play Play) {
	if c.server == nil {
		return
	}
	loops := play.Loop
	if loops < 1 {
		loops = 1
	}
	for i := 0; i < loops; i++ {
		if ctx.Err() != nil {
			return
		}
		raw, err := loadWAV(ctx, c.server.http, play.URL)
		if err != nil {
			c.logf("call %s: play %s failed: %v", c.SID, play.URL, err)
			return
		}
		info, err := parseWAV(raw)
		if err != nil {
			c.logf("call %s: play %s invalid WAV: %v", c.SID, play.URL, err)
			return
		}
		audio, err := wavToMuLaw(info)
		if err != nil {
			c.logf("call %s: play %s: %v", c.SID, play.URL, err)
			return
		}
		c.playMuLaw(ctx, audio)
	}
}

func (c *Call) playPause(ctx context.Context, pause Pause) {
	if pause.Length <= 0 {
		return
	}
	timer := time.NewTimer(time.Duration(pause.Length) * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func (c *Call) playMuLaw(ctx context.Context, audio []byte) {
	if c.rtp == nil || len(audio) == 0 {
		return
	}
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for len(audio) > 0 {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n := len(audio)
			if n > rtpFrameSamples {
				n = rtpFrameSamples
			}
			c.rtp.SendAudio(audio[:n])
			audio = audio[n:]
		}
	}
}

func (c *Call) runGather(ctx context.Context, g *gatherVerb, baseURL string, depth int) bool {
	input := strings.ToLower(strings.TrimSpace(g.Input))
	if input == "" {
		input = "dtmf"
	}
	if !strings.Contains(input, "dtmf") {
		c.logf("call %s: <Gather> speech input is not implemented", c.SID)
		return false
	}

	c.drainDTMF()
	for _, step := range g.Prompts {
		if ctx.Err() != nil {
			return false
		}
		switch step.kind {
		case "say":
			if step.say != nil {
				c.playSay(ctx, *step.say)
			}
		case "play":
			if step.play != nil {
				c.playAudio(ctx, *step.play)
			}
		case "pause":
			if step.pause != nil {
				c.playPause(ctx, *step.pause)
			}
		}
	}

	timeout := time.Duration(g.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	digits := collectDTMF(ctx, c.dtmfCh, g.NumDigits, g.FinishOnKey, timeout)
	if ctx.Err() != nil || terminalState(c.State()) {
		return true
	}
	if digits == "" && !g.ActionOnEmptyResult {
		return false
	}

	endpoint := strings.TrimSpace(g.Action)
	if endpoint == "" {
		endpoint = baseURL
	}
	if endpoint == "" {
		c.logf("call %s: <Gather> has no action URL", c.SID)
		return false
	}
	endpoint = resolveTwiMLURL(baseURL, endpoint)
	next, err := c.fetchTwiML(ctx, endpoint, g.Method, map[string]string{"Digits": digits})
	if err != nil {
		c.logf("call %s: gather action failed: %v", c.SID, err)
		return true
	}
	c.executeTwiML(ctx, next, depth+1)
	return true
}

func (c *Call) runRedirect(ctx context.Context, redirect *redirectVerb, baseURL string, depth int) bool {
	endpoint := resolveTwiMLURL(baseURL, redirect.URL)
	if endpoint == "" {
		return true
	}
	next, err := c.fetchTwiML(ctx, endpoint, redirect.Method, nil)
	if err != nil {
		c.logf("call %s: redirect failed: %v", c.SID, err)
		return true
	}
	c.executeTwiML(ctx, next, depth+1)
	return true
}

func (c *Call) fetchTwiML(ctx context.Context, endpoint, method string, extra map[string]string) (*TwiML, error) {
	if c.server == nil {
		return nil, http.ErrServerClosed
	}
	params := c.twilioParams()
	for key, value := range extra {
		params.Set(key, value)
	}
	client := c.server.http
	if client == nil {
		client = http.DefaultClient
	}
	tw, _, err := FetchTwiML(ctx, client, endpoint, method, params)
	return tw, err
}

func (c *Call) twilioParams() url.Values {
	params := url.Values{}
	params.Set("CallSid", c.SID)
	params.Set("AccountSid", c.AccountSID)
	params.Set("From", c.From)
	params.Set("To", c.To)
	params.Set("CallStatus", c.State())
	params.Set("Direction", c.Direction)
	params.Set("ApiVersion", "v1")
	return params
}

func (c *Call) drainDTMF() {
	for {
		select {
		case <-c.dtmfCh:
		default:
			return
		}
	}
}

func collectDTMF(
	ctx context.Context,
	digits <-chan string,
	numDigits int,
	finishOnKey string,
	timeout time.Duration,
) string {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	var collected strings.Builder
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return collected.String()
		case digit, ok := <-digits:
			if !ok {
				return collected.String()
			}
			if digit == "" {
				continue
			}
			if finishOnKey != "" && digit == finishOnKey {
				return collected.String()
			}
			collected.WriteString(digit)
			if numDigits > 0 && collected.Len() >= numDigits {
				return collected.String()
			}
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(timeout)
		case <-timer.C:
			return collected.String()
		}
	}
}

func (c *Call) logf(format string, args ...any) {
	if c.server != nil {
		c.server.logf(format, args...)
	}
}
