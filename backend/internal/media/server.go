package media

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/emiago/sipgo"
	"github.com/emiago/sipgo/sip"
)

type ServerConfig struct {
	Listen        string
	SIPAddr       string
	Advertise     string
	ContactUser   string
	LocalUser     string
	LocalPassword string
	LocalRealm    string
	RTPMin        int
	RTPMax        int
	RecordDir     string
	PiperBin      string
	PiperData     string
	TTSModelMan   string
	TTSModelWoman string
	TTSCacheDir   string
	Logger        *slog.Logger
}

type IncomingInfo struct {
	From       string
	To         string
	CallID     string
	RemoteAddr string
	Headers    map[string]string
}

type IncomingPlan struct {
	SID        string
	AccountSID string
	ParentSID  string
	Direction  string
	From       string
	To         string
	TwiML      *TwiML
	Record     bool
	Reject     bool
}

type Callbacks struct {
	OnIncoming  func(context.Context, IncomingInfo) (*IncomingPlan, error)
	OnAnswered  func(*Call)
	OnState     func(*Call, string, string)
	OnDTMF      func(*Call, string)
	OnRecording func(*Call, string, int)
}

type OriginateRequest struct {
	SID        string
	AccountSID string
	From       string
	To         string
}

type Server struct {
	cfg       ServerConfig
	callbacks Callbacks
	log       *slog.Logger

	ua        *sipgo.UserAgent
	client    *sipgo.Client
	srv       *sipgo.Server
	dialogCli *sipgo.DialogClientCache
	dialogSrv *sipgo.DialogServerCache
	contact   sip.ContactHeader
	http      *http.Client
	tts       *ttsEngine

	mu       sync.Mutex
	calls    map[string]*Call
	byCallID map[string]*Call
	started  bool
	runCtx   context.Context
	cancel   context.CancelFunc
}

func NewServer(cfg ServerConfig, callbacks Callbacks) (*Server, error) {
	if cfg.Listen == "" {
		cfg.Listen = "127.0.0.1:5070"
	}
	if cfg.Advertise == "" {
		cfg.Advertise = "127.0.0.1"
	}
	if cfg.ContactUser == "" {
		cfg.ContactUser = "vani"
	}
	if cfg.LocalRealm == "" {
		cfg.LocalRealm = "vani"
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if _, _, err := net.SplitHostPort(cfg.SIPAddr); err != nil {
		return nil, fmt.Errorf("invalid VANI_SIP_ADDR %q: %w", cfg.SIPAddr, err)
	}
	_, mediaPort, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return nil, fmt.Errorf("invalid media listen address %q: %w", cfg.Listen, err)
	}
	if mediaPort == "0" {
		cfg.Listen = cfg.Advertise + ":0"
	}

	ua, err := sipgo.NewUA(sipgo.WithUserAgent("Vani/1.0"))
	if err != nil {
		return nil, err
	}
	client, err := sipgo.NewClient(ua, sipgo.WithClientHostname(cfg.Advertise))
	if err != nil {
		ua.Close()
		return nil, err
	}
	server, err := sipgo.NewServer(ua)
	if err != nil {
		ua.Close()
		return nil, err
	}

	port := 0
	if _, p, err := net.SplitHostPort(cfg.Listen); err == nil {
		fmt.Sscanf(p, "%d", &port)
	}
	contact := sip.ContactHeader{Address: sip.Uri{
		Scheme: "sip", User: cfg.ContactUser, Host: cfg.Advertise, Port: port,
	}}
	s := &Server{
		cfg:       cfg,
		callbacks: callbacks,
		log:       cfg.Logger,
		ua:        ua,
		client:    client,
		srv:       server,
		dialogCli: sipgo.NewDialogClientCache(client, contact),
		dialogSrv: sipgo.NewDialogServerCache(client, contact),
		contact:   contact,
		http:      &http.Client{Timeout: 12 * time.Second},
		tts: newTTSEngine(ttsOptions{
			PiperBin:   cfg.PiperBin,
			PiperData:  cfg.PiperData,
			ModelMan:   cfg.TTSModelMan,
			ModelWoman: cfg.TTSModelWoman,
			CacheDir:   cfg.TTSCacheDir,
		}),
		calls:    make(map[string]*Call),
		byCallID: make(map[string]*Call),
	}
	s.registerHandlers()
	return s, nil
}

func (s *Server) registerHandlers() {
	s.srv.OnInvite(s.handleInvite)
	s.srv.OnAck(s.handleAck)
	s.srv.OnBye(s.handleBye)
	s.srv.OnOptions(func(req *sip.Request, tx sip.ServerTransaction) {
		tx.Respond(sip.NewResponseFromRequest(req, 200, "OK", nil))
	})
	s.srv.OnNotify(func(req *sip.Request, tx sip.ServerTransaction) {
		tx.Respond(sip.NewResponseFromRequest(req, 200, "OK", nil))
	})
	s.srv.OnInfo(func(req *sip.Request, tx sip.ServerTransaction) {
		tx.Respond(sip.NewResponseFromRequest(req, 200, "OK", nil))
	})
}

func (s *Server) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return nil
	}
	s.started = true
	runCtx, cancel := context.WithCancel(ctx)
	s.runCtx = runCtx
	s.cancel = cancel
	s.mu.Unlock()

	ready := make(chan struct{}, 1)
	listenCtx := context.WithValue(runCtx, sipgo.ListenReadyCtxKey, sipgo.ListenReadyCtxValue(ready))
	go func() {
		err := s.srv.ListenAndServe(listenCtx, "udp", s.cfg.Listen)
		if err != nil && !errors.Is(err, net.ErrClosed) && runCtx.Err() == nil {
			s.logf("media SIP listener stopped: %v", err)
		}
	}()

	select {
	case <-ready:
		s.logf("media SIP listening on %s", s.cfg.Listen)
	case <-time.After(3 * time.Second):
		s.logf("media SIP listener did not confirm readiness; continuing")
	case <-runCtx.Done():
		return runCtx.Err()
	}

	go s.registerLoop(runCtx)
	return nil
}

func (s *Server) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	calls := make([]*Call, 0, len(s.calls))
	for _, call := range s.calls {
		calls = append(calls, call)
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	_ = s.srv.Close()
	_ = s.ua.Close()
	for _, call := range calls {
		call.finish(CallCanceled, "server stopped")
	}
}

func (s *Server) logf(format string, args ...any) {
	if s.log != nil {
		s.log.Info(fmt.Sprintf(format, args...))
	}
}

func (s *Server) registerLoop(ctx context.Context) {
	for {
		err := s.registerOnce(ctx)
		wait := 60 * time.Second
		if err != nil {
			s.logf("SIP registration failed: %v", err)
			wait = 10 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (s *Server) registerOnce(ctx context.Context) error {
	host, portStr, err := net.SplitHostPort(s.cfg.SIPAddr)
	if err != nil {
		return err
	}
	var port int
	fmt.Sscanf(portStr, "%d", &port)
	if host == "" {
		host = "127.0.0.1"
	}

	contactURI := s.contact.Address
	from := &sip.FromHeader{DisplayName: "Vani", Address: contactURI}
	from.Params.Add("tag", sip.GenerateTagN(16))
	to := &sip.ToHeader{Address: contactURI}
	contact := &sip.ContactHeader{Address: contactURI}
	expires := sip.ExpiresHeader(120)

	req := sip.NewRequest(sip.REGISTER, sip.Uri{Scheme: "sip", Host: host, Port: port})
	req.AppendHeader(from)
	req.AppendHeader(to)
	req.AppendHeader(contact)
	req.AppendHeader(&expires)

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := s.client.Do(reqCtx, req, sipgo.ClientRequestRegisterBuild)
	if err != nil {
		return err
	}
	if res.StatusCode == sip.StatusUnauthorized || res.StatusCode == sip.StatusProxyAuthRequired {
		if s.cfg.LocalUser == "" || s.cfg.LocalPassword == "" {
			return errors.New("SIP REGISTER challenged but no local credentials are configured")
		}
		res, err = s.client.DoDigestAuth(reqCtx, req, res, sipgo.DigestAuth{
			Username: s.cfg.LocalUser,
			Password: s.cfg.LocalPassword,
		})
		if err != nil {
			return err
		}
	}
	if res.StatusCode != 200 {
		return fmt.Errorf("REGISTER returned %s", res.StartLine())
	}
	s.logf("registered media endpoint %s with %s", contactURI.String(), s.cfg.SIPAddr)
	return nil
}

// ensureRegistered refreshes the local REGISTER before originating a call.
// The daemon keeps registered source addresses in memory, so an engine restart
// would otherwise leave a window where API calls are rejected. REGISTER is a
// small local UDP round trip, so doing it per call is cheap and deterministic.
func (s *Server) ensureRegistered(ctx context.Context) {
	regCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := s.registerOnce(regCtx); err != nil {
		s.logf("pre-call SIP registration failed: %v", err)
	}
}

func (s *Server) handleInvite(req *sip.Request, tx sip.ServerTransaction) {
	if existing, err := s.dialogSrv.MatchDialogRequest(req); err == nil {
		// Re-INVITE: keep the call up with the same media.
		if call := s.callFor(req); call != nil {
			call.mu.RLock()
			answer := call.answerSDP
			call.mu.RUnlock()
			if len(answer) > 0 {
				_ = existing.RespondSDP(answer)
				return
			}
		}
		_ = existing.Respond(200, "OK", nil)
		return
	}

	if !s.trustedMediaSource(req.Source()) {
		tx.Respond(sip.NewResponseFromRequest(req, 403, "Forbidden", nil))
		return
	}

	dlg, err := s.dialogSrv.ReadInvite(req, tx)
	if err != nil {
		tx.Respond(sip.NewResponseFromRequest(req, 400, "Bad Request", nil))
		return
	}
	_ = dlg.Respond(100, "Trying", nil)

	info := IncomingInfo{
		From:       sipUser(req.From().Address.String()),
		To:         sipUser(req.To().Address.String()),
		CallID:     req.CallID().Value(),
		RemoteAddr: req.Source(),
		Headers:    map[string]string{},
	}
	if h := req.GetHeader("X-Jio-Caller-ID"); h != nil && strings.TrimSpace(h.Value()) != "" {
		info.From = strings.TrimSpace(h.Value())
	} else if h := req.GetHeader("P-Asserted-Identity"); h != nil {
		if user := sipUser(h.Value()); user != "" {
			info.From = user
		}
	}
	for _, name := range []string{"X-Jio-Caller-ID", "P-Asserted-Identity", "Remote-Party-ID", "User-Agent", "X-Vani-Softphone-Contact"} {
		if h := req.GetHeader(name); h != nil {
			info.Headers[name] = h.Value()
		}
	}

	// Keep the caller informed while the application resolves its TwiML.
	_ = dlg.Respond(180, "Ringing", nil)

	plan, err := s.incomingPlan(dlg.Context(), info)
	if err != nil || plan == nil || plan.Reject {
		if err != nil && !errors.Is(err, context.Canceled) {
			s.logf("incoming call rejected: %v", err)
		}
		_ = dlg.Respond(486, "Busy Here", nil)
		return
	}
	if plan.TwiML != nil && plan.TwiML.Reject != "" {
		code, reason := 486, "Busy Here"
		if strings.EqualFold(plan.TwiML.Reject, "rejected") {
			code, reason = 603, "Decline"
		}
		_ = dlg.Respond(code, reason, nil)
		return
	}

	offer := req.Body()
	rtp, err := NewRTP(s.cfg.RTPMin, s.cfg.RTPMax)
	if err != nil {
		_ = dlg.Respond(500, "Server Internal Error", nil)
		return
	}
	answer, sdpInfo, err := buildAnswer(s.cfg.Advertise, rtp.LocalPort(), offer)
	if err != nil {
		rtp.Close()
		_ = dlg.Respond(488, "Not Acceptable Here", nil)
		return
	}

	if plan.SID == "" {
		plan.SID = "CA" + randomHex(16)
	}
	call := s.newCall(plan.SID, plan.AccountSID, "inbound", info.From, info.To)
	if plan.From != "" {
		call.From = plan.From
	}
	if plan.To != "" {
		call.To = plan.To
	}
	call.ParentSID = plan.ParentSID
	call.inbound = dlg
	call.rtp = rtp
	call.answerSDP = answer
	call.Headers = info.Headers
	rtp.SetCallbacks(call.audioFromRTP, call.handleDTMF)
	if err := rtp.SetRemote(sdpInfo.RemoteIP, sdpInfo.RemotePort, sdpInfo.PayloadType, sdpInfo.DTMFType); err != nil {
		rtp.Close()
		_ = dlg.Respond(500, "Server Internal Error", nil)
		return
	}

	if err := dlg.RespondSDP(answer); err != nil {
		rtp.Close()
		return
	}
	rtp.Start()
	s.registerCall(call, info.CallID)
	call.setState(CallInProgress, "")
	go call.waitInbound()
	if plan.Record {
		call.SetRecording(true)
		call.startRecording()
	}
	call.ApplyTwiML(plan.TwiML)
}

func (s *Server) incomingPlan(ctx context.Context, info IncomingInfo) (*IncomingPlan, error) {
	if s.callbacks.OnIncoming == nil {
		return &IncomingPlan{Reject: true}, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	return s.callbacks.OnIncoming(cctx, info)
}

func (s *Server) handleAck(req *sip.Request, tx sip.ServerTransaction) {
	if _, err := s.dialogSrv.MatchDialogRequest(req); err == nil {
		_ = s.dialogSrv.ReadAck(req, tx)
	}
}

func (s *Server) handleBye(req *sip.Request, tx sip.ServerTransaction) {
	if _, err := s.dialogSrv.MatchDialogRequest(req); err == nil {
		_ = s.dialogSrv.ReadBye(req, tx)
		if call := s.callFor(req); call != nil {
			call.finish(CallCompleted, "")
		}
		return
	}
	if _, err := s.dialogCli.MatchRequestDialog(req); err == nil {
		_ = s.dialogCli.ReadBye(req, tx)
		if call := s.callFor(req); call != nil {
			if call.forwarding() {
				go call.Hangup(context.Background())
			} else {
				call.finish(CallCompleted, "")
			}
		}
		return
	}
	tx.Respond(sip.NewResponseFromRequest(req, 481, "Call/Transaction Does Not Exist", nil))
}

func (s *Server) callFor(req *sip.Request) *Call {
	if req == nil || req.CallID() == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byCallID[req.CallID().Value()]
}

func (s *Server) newCall(sid, accountSID, direction, from, to string) *Call {
	ctx, cancel := context.WithCancel(context.Background())
	return &Call{
		SID: sid, AccountSID: accountSID, Direction: direction,
		From: from, To: to, Headers: map[string]string{},
		state: CallQueued, created: time.Now(),
		mediaCtx: ctx, mediaStop: cancel, server: s,
		dtmfCh: make(chan string, 64),
	}
}

func (s *Server) registerCall(call *Call, sipCallID string) {
	s.mu.Lock()
	s.calls[call.SID] = call
	if sipCallID != "" {
		s.byCallID[sipCallID] = call
	}
	s.mu.Unlock()
}

func (s *Server) unregister(call *Call) {
	s.mu.Lock()
	delete(s.calls, call.SID)
	for id, existing := range s.byCallID {
		if existing == call {
			delete(s.byCallID, id)
		}
	}
	s.mu.Unlock()
}

func (s *Server) Call(sid string) (*Call, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	call, ok := s.calls[sid]
	return call, ok
}

func (s *Server) Calls() []*Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Call, 0, len(s.calls))
	for _, call := range s.calls {
		out = append(out, call)
	}
	return out
}

func (s *Server) Originate(ctx context.Context, req OriginateRequest) (*Call, error) {
	if strings.TrimSpace(req.To) == "" {
		return nil, errors.New("destination is required")
	}
	host, portStr, err := net.SplitHostPort(s.cfg.SIPAddr)
	if err != nil {
		return nil, err
	}
	var port int
	fmt.Sscanf(portStr, "%d", &port)

	rtp, err := NewRTP(s.cfg.RTPMin, s.cfg.RTPMax)
	if err != nil {
		return nil, err
	}
	offer := buildOffer(s.cfg.Advertise, rtp.LocalPort())

	contactURI := s.contact.Address
	from := &sip.FromHeader{DisplayName: "Vani", Address: contactURI}
	from.Params.Add("tag", sip.GenerateTagN(16))
	recipient := sip.Uri{Scheme: "sip", User: normalizeDial(req.To), Host: host, Port: port}

	s.ensureRegistered(ctx)

	invite := sip.NewRequest(sip.INVITE, recipient)
	invite.AppendHeader(from)
	contentType := sip.ContentTypeHeader("application/sdp")
	invite.AppendHeader(&contentType)
	invite.SetBody(offer)

	sess, err := s.dialogCli.WriteInvite(ctx, invite)
	if err != nil {
		rtp.Close()
		return nil, err
	}

	call := s.newCall(req.SID, req.AccountSID, "outbound", req.From, req.To)
	if call.SID == "" {
		call.SID = "CA" + randomHex(16)
	}
	call.rtp = rtp
	call.dialog = sess
	rtp.SetCallbacks(call.audioFromRTP, call.handleDTMF)
	callCtx, cancelErr := context.WithCancelCause(context.Background())
	call.cancelErr = cancelErr
	call.cancel = func() { cancelErr(context.Canceled) }
	call.setState(CallInitiated, "")
	s.registerCall(call, sess.InviteRequest.CallID().Value())
	go call.runOutbound(callCtx, sess)
	return call, nil
}

func (s *Server) recordingPath(sid string) string {
	clean := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, sid)
	return filepath.Join(s.cfg.RecordDir, clean+".wav")
}

// FetchTwiML is exposed so the call manager can resolve webhooks using the
// same HTTP policy as the media server.
func (s *Server) FetchTwiML(ctx context.Context, endpoint, method string, params map[string][]string) (*TwiML, error) {
	values := make(map[string][]string, len(params))
	for k, v := range params {
		values[k] = v
	}
	tw, _, err := FetchTwiML(ctx, s.http, endpoint, method, values)
	return tw, err
}

func normalizeDial(raw string) string {
	value := strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(value), "sip:") || strings.HasPrefix(strings.ToLower(value), "sips:") {
		value = value[strings.Index(value, ":")+1:]
		if i := strings.Index(value, "@"); i >= 0 {
			value = value[:i]
		}
	}
	var b strings.Builder
	for _, r := range value {
		if (r >= '0' && r <= '9') || r == '+' || r == '*' || r == '#' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *Server) trustedMediaSource(source string) bool {
	host, _, err := net.SplitHostPort(source)
	if err != nil {
		host = source
	}
	host = strings.Trim(host, "[]")
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	advertise := strings.Trim(strings.TrimSpace(s.cfg.Advertise), "[]")
	return advertise != "" && host == advertise
}
