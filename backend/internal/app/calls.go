package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/shivam1608/vani/backend/internal/jio"
	"github.com/shivam1608/vani/backend/internal/media"
	"github.com/shivam1608/vani/backend/internal/secret"
	"github.com/shivam1608/vani/backend/internal/store"
)

func (a *App) mediaServer() *media.Server {
	a.mediaMu.Lock()
	defer a.mediaMu.Unlock()
	return a.media
}

func (a *App) mediaCallbacks() media.Callbacks {
	return media.Callbacks{
		OnIncoming:  a.handleIncomingCall,
		OnAnswered:  a.handleAnswered,
		OnState:     a.handleCallState,
		OnRecording: a.handleRecording,
		OnDTMF: func(call *media.Call, digit string) {
			a.store.AddEvent("dtmf", call.SID, map[string]string{"digit": digit})
		},
	}
}

func (a *App) handleIncomingCall(ctx context.Context, info media.IncomingInfo) (*media.IncomingPlan, error) {
	account, err := a.ensureAccount()
	if err != nil {
		return nil, err
	}
	creds, ok, _ := a.loadJio()
	to := info.To
	if ok && creds.PublicID != "" {
		to = creds.PublicID
	}
	sid := "CA" + secret.RandomHex(16)
	now := time.Now()
	rec := &store.Call{
		SID:                  sid,
		AccountSID:           account.SID,
		From:                 info.From,
		To:                   to,
		Direction:            "inbound",
		Status:               media.CallRinging,
		StatusCallbackMethod: "POST",
		Metadata: map[string]any{
			"headers":     info.Headers,
			"remote_addr": info.RemoteAddr,
			"sip_call_id": info.CallID,
			"sip_to":      info.To,
		},
		CreatedAt: now,
		StartedAt: &now,
	}
	if err := a.store.CreateCall(rec); err != nil {
		return nil, err
	}
	a.store.AddEvent("incoming", sid, map[string]any{"from": info.From, "to": info.To})

	tw := a.resolveInboundRoute(ctx, rec)
	return &media.IncomingPlan{
		SID:        sid,
		AccountSID: account.SID,
		Direction:  "inbound",
		TwiML:      tw,
	}, nil
}

func (a *App) resolveInboundRoute(ctx context.Context, rec *store.Call) *media.TwiML {
	if route := a.selectRoute(routingInbound, rec.From, rec.To); route != nil {
		a.logRoutingEvent(routingInbound, rec.SID, route)
		switch route.Action {
		case "reject":
			reason := route.RejectReason
			if reason == "" {
				reason = "rejected"
			}
			return &media.TwiML{Reject: reason}
		case "stream":
			return &media.TwiML{Connect: &media.Stream{
				URL:   route.StreamURL,
				Name:  "vani",
				Track: "inbound",
			}}
		case "twiml_url":
			tw, _, err := media.FetchTwiML(ctx, a.httpClient, route.TwiMLURL, http.MethodPost, a.twilioParams(rec))
			if err != nil {
				a.logf("inbound routing TwiML fetch failed: %v", err)
				return nil
			}
			rec.URL = route.TwiMLURL
			_ = a.store.UpdateCall(rec)
			return tw
		case "inline_twiml":
			tw, err := media.ParseTwiML([]byte(route.InlineTwiML))
			if err != nil {
				a.logf("inbound routing TwiML invalid: %v", err)
				return nil
			}
			return tw
		case "forward":
			return &media.TwiML{Forward: &media.Forward{URI: route.SIPURI}}
		case "softphone":
			return a.softphoneTwiML(rec)
		}
	}

	if a.routingDefault(routingInbound).Action == "softphone" {
		return a.softphoneTwiML(rec)
	}
	if endpoint := a.inboundURL(); endpoint != "" {
		tw, _, err := media.FetchTwiML(ctx, a.httpClient, endpoint, http.MethodPost, a.twilioParams(rec))
		if err != nil {
			a.logf("inbound TwiML fetch failed: %v", err)
			return nil
		}
		rec.URL = endpoint
		_ = a.store.UpdateCall(rec)
		return tw
	}
	if stream := a.inboundStreamURL(); stream != "" {
		return &media.TwiML{Connect: &media.Stream{URL: stream, Name: "vani", Track: "inbound"}}
	}
	a.logf("inbound call %s has no TwiML URL or stream configured; answering with silence", rec.SID)
	return nil
}

func (a *App) softphoneTwiML(rec *store.Call) *media.TwiML {
	if a.externalSoftphoneContact(rec) == "" {
		a.logf("inbound call %s needs the softphone fallback but no softphone is registered", rec.SID)
		return &media.TwiML{Reject: "softphone unavailable"}
	}
	return &media.TwiML{Forward: &media.Forward{URI: a.softphoneBridgeURI()}}
}

func (a *App) externalSoftphoneContact(rec *store.Call) string {
	if headers, ok := rec.Metadata["headers"].(map[string]string); ok {
		return strings.TrimSpace(headers["X-Vani-Softphone-Contact"])
	}
	return ""
}

func (a *App) softphoneBridgeURI() string {
	addr := strings.TrimSpace(a.cfg.SIPAddr)
	if addr == "" {
		addr = "127.0.0.1:5061"
	}
	return "sip:softphone@" + addr
}

func (a *App) handleAnswered(call *media.Call) {
	rec, err := a.store.GetCall(call.SID)
	if err != nil {
		return
	}
	if timer, ok := a.timers.LoadAndDelete(call.SID); ok {
		if t, ok := timer.(*time.Timer); ok {
			t.Stop()
		}
	}
	if rec.Record {
		call.SetRecording(true)
		call.StartRecording()
	}
	if digits, ok := rec.Metadata["send_digits"].(string); ok && digits != "" {
		go func() {
			time.Sleep(400 * time.Millisecond)
			call.SendDigits(digits)
		}()
	}
	a.applyOutboundTwiML(call, rec)
}

func (a *App) applyOutboundTwiML(call *media.Call, rec *store.Call) {
	if strings.TrimSpace(rec.TwiML) != "" {
		tw, err := media.ParseTwiML([]byte(rec.TwiML))
		if err != nil {
			a.logf("call %s inline TwiML invalid: %v", rec.SID, err)
			return
		}
		call.ApplyTwiML(tw)
		return
	}
	if strings.TrimSpace(rec.URL) != "" {
		tw, _, err := media.FetchTwiML(context.Background(), a.httpClient, rec.URL, "POST", a.twilioParams(rec))
		if err != nil {
			a.logf("call %s TwiML fetch failed: %v", rec.SID, err)
			return
		}
		call.ApplyTwiML(tw)
		return
	}
	if rec.StreamURL != "" {
		call.ApplyTwiML(&media.TwiML{Connect: &media.Stream{URL: rec.StreamURL, Name: "vani", Track: "inbound"}})
	}
}

func (a *App) handleCallState(call *media.Call, prev, next string) {
	rec, err := a.store.GetCall(call.SID)
	if err != nil {
		return
	}
	if terminalStoreState(rec.Status) && !terminalStoreState(next) {
		return
	}
	snap := call.Snapshot()
	rec.Status = next
	rec.StartedAt = snap.StartedAt
	rec.AnsweredAt = snap.AnsweredAt
	rec.EndedAt = snap.EndedAt
	rec.Duration = snap.Duration
	rec.Error = snap.Error
	if err := a.store.UpdateCall(rec); err != nil {
		a.logf("update call %s failed: %v", rec.SID, err)
		return
	}
	a.store.AddEvent("call-state", rec.SID, map[string]string{"from": prev, "to": next})

	switch next {
	case media.CallInProgress:
		if timer, ok := a.timers.LoadAndDelete(rec.SID); ok {
			if t, ok := timer.(*time.Timer); ok {
				t.Stop()
			}
		}
	case media.CallCompleted, media.CallBusy, media.CallFailed, media.CallNoAnswer, media.CallCanceled:
		if timer, ok := a.timers.LoadAndDelete(rec.SID); ok {
			if t, ok := timer.(*time.Timer); ok {
				t.Stop()
			}
		}
	}
	a.sendStatusCallback(rec)
}

func (a *App) handleRecording(call *media.Call, path string, duration int) {
	rec, err := a.store.GetCall(call.SID)
	if err != nil {
		return
	}
	_ = a.store.AddRecording(&store.Recording{
		SID:        "RE" + secret.RandomHex(16),
		CallSID:    rec.SID,
		AccountSID: rec.AccountSID,
		Path:       path,
		Duration:   duration,
	})
	a.store.AddEvent("recording", rec.SID, map[string]any{"duration": duration})
}

func terminalStoreState(state string) bool {
	switch state {
	case media.CallCompleted, media.CallBusy, media.CallFailed, media.CallNoAnswer, media.CallCanceled:
		return true
	}
	return false
}

func (a *App) twilioParams(rec *store.Call) url.Values {
	params := url.Values{}
	params.Set("CallSid", rec.SID)
	params.Set("AccountSid", rec.AccountSID)
	params.Set("From", rec.From)
	params.Set("To", rec.To)
	params.Set("CallStatus", rec.Status)
	params.Set("Direction", rec.Direction)
	params.Set("ApiVersion", "v1")
	return params
}

func (a *App) sendStatusCallback(rec *store.Call) {
	target := strings.TrimSpace(rec.StatusCallback)
	if target == "" {
		return
	}
	method := strings.ToUpper(strings.TrimSpace(rec.StatusCallbackMethod))
	if method != http.MethodGet {
		method = http.MethodPost
	}
	params := a.twilioParams(rec)
	params.Set("Timestamp", time.Now().UTC().Format(time.RFC1123))
	params.Set("CallDuration", strconv.Itoa(rec.Duration))

	go func() {
		var req *http.Request
		var err error
		if method == http.MethodGet {
			u, parseErr := url.Parse(target)
			if parseErr != nil {
				a.logf("status callback URL invalid: %v", parseErr)
				return
			}
			q := u.Query()
			for key, values := range params {
				for _, value := range values {
					q.Set(key, value)
				}
			}
			u.RawQuery = q.Encode()
			req, err = http.NewRequest(http.MethodGet, u.String(), nil)
		} else {
			req, err = http.NewRequest(http.MethodPost, target, strings.NewReader(params.Encode()))
			if err == nil {
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
		}
		if err != nil {
			a.logf("status callback request: %v", err)
			return
		}
		req.Header.Set("User-Agent", "Vani/1.0")
		if token, err := a.accountAuthToken(rec.AccountSID); err == nil && token != "" {
			signURL, signParams := target, params
			if method == http.MethodGet {
				// Twilio signs GET callbacks against the final URL only.
				signURL, signParams = req.URL.String(), url.Values{}
			}
			req.Header.Set("X-Twilio-Signature", twilioSignature(token, signURL, signParams))
		}
		resp, err := a.httpClient.Do(req)
		if err != nil {
			a.logf("status callback to %s failed: %v", target, err)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			a.logf("status callback to %s returned HTTP %d", target, resp.StatusCode)
		}
	}()
}

func (a *App) accountAuthToken(accountSID string) (string, error) {
	account, err := a.store.AccountBySID(accountSID)
	if err != nil {
		return "", err
	}
	return a.store.AuthToken(account)
}

func twilioSignature(token, endpoint string, params url.Values) string {
	// Twilio's request validator concatenates the URL with sorted key+value
	// pairs, then HMAC-SHA1s the result with the account auth token.
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	sortStrings(keys)
	var b strings.Builder
	b.WriteString(endpoint)
	for _, key := range keys {
		for _, value := range params[key] {
			b.WriteString(key)
			b.WriteString(value)
		}
	}
	return signHMACSHA1(token, b.String())
}

func (a *App) ensureReadyForCall() (*media.Server, *jio.Credentials, *store.Account, error) {
	creds, ok, err := a.loadJio()
	if err != nil {
		return nil, nil, nil, err
	}
	if !ok {
		return nil, nil, nil, errors.New("Jio bridge is not configured")
	}
	localUser, localPass, err := a.ensureLocalCredentials()
	if err != nil {
		return nil, nil, nil, err
	}
	if err := a.ensureMedia(creds, localUser, localPass); err != nil {
		return nil, nil, nil, err
	}
	account, err := a.ensureAccount()
	if err != nil {
		return nil, nil, nil, err
	}
	srv := a.mediaServer()
	if srv == nil {
		return nil, nil, nil, errors.New("media server is not running")
	}
	return srv, creds, account, nil
}

// CreateCall is the Twilio-compatible call creation entry point.
func (a *App) CreateCall(ctx context.Context, account *store.Account, params map[string]string) (*store.Call, error) {
	to := strings.TrimSpace(params["To"])
	if to == "" {
		return nil, errors.New("To is required")
	}
	if !dialable(to) {
		return nil, errors.New("To must contain a phone number")
	}
	srv, creds, _, err := a.ensureReadyForCall()
	if err != nil {
		return nil, err
	}
	from := strings.TrimSpace(params["From"])
	if from == "" {
		from = creds.PublicID
	}
	record := parseBool(params["Record"])
	timeout := 60
	if v, err := strconv.Atoi(params["Timeout"]); err == nil && v > 0 && v <= 600 {
		timeout = v
	}
	method := strings.ToUpper(strings.TrimSpace(params["StatusCallbackMethod"]))
	if method != http.MethodGet {
		method = http.MethodPost
	}
	url := strings.TrimSpace(params["Url"])
	twiml := strings.TrimSpace(params["Twiml"])
	streamURL := strings.TrimSpace(params["StreamUrl"])
	explicit := url != "" || twiml != "" || streamURL != ""
	var route *store.Route
	if !explicit {
		route = a.selectRoute(routingOutbound, from, to)
		if route != nil {
			switch route.Action {
			case "reject":
				reason := route.RejectReason
				if reason == "" {
					reason = "rejected"
				}
				return nil, fmt.Errorf("call rejected by routing rule %q (%s)", route.Name, reason)
			case "stream":
				streamURL = route.StreamURL
			case "twiml_url":
				url = route.TwiMLURL
			case "inline_twiml":
				twiml = route.InlineTwiML
			}
		}
		if url == "" && twiml == "" && streamURL == "" {
			url = a.outboundURL()
			streamURL = a.outboundStreamURL()
		}
	}
	metadata := map[string]any{
		"send_digits": params["SendDigits"],
		"timeout":     timeout,
	}
	if route != nil {
		metadata["route_id"] = route.ID
		metadata["route_name"] = route.Name
		metadata["route_action"] = route.Action
	}
	now := time.Now()
	rec := &store.Call{
		SID:                  "CA" + secret.RandomHex(16),
		AccountSID:           account.SID,
		From:                 from,
		To:                   to,
		Direction:            "outbound-api",
		Status:               media.CallQueued,
		TwiML:                twiml,
		URL:                  url,
		StatusCallback:       strings.TrimSpace(params["StatusCallback"]),
		StatusCallbackMethod: method,
		StreamURL:            streamURL,
		Record:               record,
		Metadata:             metadata,
		CreatedAt:            now,
	}
	if err := a.store.CreateCall(rec); err != nil {
		return nil, err
	}
	a.store.AddEvent("call-created", rec.SID, map[string]any{"to": to, "from": from})
	a.logRoutingEvent(routingOutbound, rec.SID, route)
	a.sendStatusCallback(rec)

	go func() {
		mc, err := srv.Originate(context.Background(), media.OriginateRequest{
			SID:        rec.SID,
			AccountSID: rec.AccountSID,
			From:       rec.From,
			To:         rec.To,
		})
		if err != nil {
			rec.Status = media.CallFailed
			rec.Error = err.Error()
			rec.EndedAt = timePtr(time.Now())
			_ = a.store.UpdateCall(rec)
			a.store.AddEvent("call-failed", rec.SID, map[string]string{"error": err.Error()})
			a.sendStatusCallback(rec)
			return
		}
		timer := time.AfterFunc(time.Duration(timeout)*time.Second, func() {
			if !mc.Answered() {
				mc.Hangup(context.Background())
			}
		})
		a.timers.Store(rec.SID, timer)
	}()
	return rec, nil
}

func timePtr(t time.Time) *time.Time { return &t }

func parseBool(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func (a *App) ListCalls(account *store.Account, limit, offset int, filters map[string]string) ([]store.Call, error) {
	return a.store.ListCalls(account.SID, limit, offset, filters)
}

func (a *App) GetCall(account *store.Account, sid string) (*store.Call, error) {
	rec, err := a.store.GetCall(sid)
	if err != nil {
		return nil, err
	}
	if rec.AccountSID != account.SID {
		return nil, store.ErrNotFound
	}
	return rec, nil
}

func (a *App) UpdateCall(ctx context.Context, account *store.Account, sid string, params map[string]string) (*store.Call, error) {
	rec, err := a.GetCall(account, sid)
	if err != nil {
		return nil, err
	}
	if status := strings.ToLower(strings.TrimSpace(params["Status"])); status == media.CallCompleted || status == media.CallCanceled {
		if err := a.HangupCall(ctx, account, sid); err != nil {
			return nil, err
		}
		updated, err := a.GetCall(account, sid)
		if err == nil {
			return updated, nil
		}
		return rec, nil
	}
	if v := strings.TrimSpace(params["Twiml"]); v != "" {
		rec.TwiML = v
		rec.URL = ""
	}
	if v := strings.TrimSpace(params["Url"]); v != "" {
		rec.URL = v
		rec.TwiML = ""
	}
	if v := strings.TrimSpace(params["StatusCallback"]); v != "" {
		rec.StatusCallback = v
	}
	if err := a.store.UpdateCall(rec); err != nil {
		return nil, err
	}
	if srv := a.mediaServer(); srv != nil {
		if mc, ok := srv.Call(sid); ok {
			a.applyOutboundTwiML(mc, rec)
		}
	}
	return rec, nil
}

func (a *App) HangupCall(ctx context.Context, account *store.Account, sid string) error {
	rec, err := a.GetCall(account, sid)
	if err != nil {
		return err
	}
	if srv := a.mediaServer(); srv != nil {
		if mc, ok := srv.Call(sid); ok {
			mc.Hangup(ctx)
			return nil
		}
	}
	if !terminalStoreState(rec.Status) {
		now := time.Now()
		rec.Status = media.CallCompleted
		rec.EndedAt = &now
		if rec.AnsweredAt != nil {
			rec.Duration = int(now.Sub(*rec.AnsweredAt).Seconds())
		}
		_ = a.store.UpdateCall(rec)
		a.sendStatusCallback(rec)
	}
	return nil
}

func signHMACSHA1(token, payload string) string {
	mac := hmac.New(sha1.New, []byte(token))
	_, _ = mac.Write([]byte(payload))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func dialable(value string) bool {
	digits := 0
	for _, r := range value {
		if r >= '0' && r <= '9' {
			digits++
		}
	}
	return digits >= 3
}
