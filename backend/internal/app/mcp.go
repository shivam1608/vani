package app

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/shivam1608/vani/backend/internal/media"
	"github.com/shivam1608/vani/backend/internal/secret"
	"github.com/shivam1608/vani/backend/internal/store"
)

type mcpToolMeta struct {
	Name        string
	Title       string
	Description string
	ReadOnly    bool
	ControlOnly bool
}

var mcpToolMetas = []mcpToolMeta{
	{
		Name:        "get_status",
		Title:       "Get Vani status",
		Description: "Get bridge registration, account, setup, SIP exposure, and active media status.",
		ReadOnly:    true,
	},
	{
		Name:        "list_calls",
		Title:       "List calls",
		Description: "List call history with optional status, direction, number, and free-text filters.",
		ReadOnly:    true,
	},
	{
		Name:        "get_call",
		Title:       "Get call",
		Description: "Get one call with its events, recordings, and live media information.",
		ReadOnly:    true,
	},
	{
		Name:        "list_active_calls",
		Title:       "List active calls",
		Description: "List calls currently connected to the Vani media server.",
		ReadOnly:    true,
	},
	{
		Name:        "wait_for_incoming_call",
		Title:       "Wait for incoming call",
		Description: "Long-poll for the next inbound call. Returns when a call starts ringing or after the timeout.",
		ReadOnly:    true,
	},
	{
		Name:        "send_dtmf",
		Title:       "Send DTMF",
		Description: "Send keypad digits to an active call, useful for navigating an IVR.",
		ControlOnly: true,
	},
	{
		Name:        "create_call",
		Title:       "Create outbound call",
		Description: "Place an outbound call through the Jio line using TwiML, a TwiML URL, or a media stream.",
		ControlOnly: true,
	},
	{
		Name:        "update_call",
		Title:       "Update live call",
		Description: "End a live call or redirect it with new TwiML or a TwiML URL.",
		ControlOnly: true,
	},
	{
		Name:        "hangup_call",
		Title:       "Hang up call",
		Description: "End a live call by Call SID.",
		ControlOnly: true,
	},
	{
		Name:        "list_recordings",
		Title:       "List call recordings",
		Description: "List recordings for a call, including duration and creation time.",
		ReadOnly:    true,
	},
	{
		Name:        "list_routes",
		Title:       "List routing rules",
		Description: "List inbound and outbound routing defaults, bypass state, and rules.",
		ReadOnly:    true,
	},
	{
		Name:        "test_route",
		Title:       "Test a route",
		Description: "Show which inbound or outbound rule would match a caller and dialed number.",
		ReadOnly:    true,
	},
	{
		Name:        "create_route",
		Title:       "Create routing rule",
		Description: "Create an inbound or outbound routing rule. Requires the control scope.",
		ControlOnly: true,
	},
	{
		Name:        "update_route",
		Title:       "Update routing rule",
		Description: "Update an existing routing rule. Requires the control scope.",
		ControlOnly: true,
	},
	{
		Name:        "delete_route",
		Title:       "Delete routing rule",
		Description: "Delete a routing rule. Requires the control scope.",
		ControlOnly: true,
	},
	{
		Name:        "set_route_default",
		Title:       "Set route fallback",
		Description: "Set the fallback action for inbound or outbound routing. Requires the control scope.",
		ControlOnly: true,
	},
	{
		Name:        "set_route_bypass",
		Title:       "Set routing bypass",
		Description: "Enable or bypass routing rules for a direction. Requires the control scope.",
		ControlOnly: true,
	},
	{
		Name:        "reorder_routes",
		Title:       "Reorder routing rules",
		Description: "Set the priority order of routing rule IDs. Requires the control scope.",
		ControlOnly: true,
	},
}

type mcpLayer struct {
	app           *App
	mu            sync.RWMutex
	readServer    *mcp.Server
	controlServer *mcp.Server
	handler       http.Handler
}

func newMCPLayer(a *App) *mcpLayer {
	layer := &mcpLayer{app: a}
	layer.rebuild()
	layer.handler = mcp.NewStreamableHTTPHandler(
		func(r *http.Request) *mcp.Server { return layer.serverFor(r.Context()) },
		&mcp.StreamableHTTPOptions{Stateless: true},
	)
	return layer
}

func (l *mcpLayer) newServer(includeControl bool) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name:        "vani",
		Title:       "Vani",
		Description: "JioFiber call control for Vani.",
		Version:     Version,
	}, &mcp.ServerOptions{
		Instructions: "Use these tools to inspect and control Vani calls, routes, recordings, and bridge status.",
	})
	readTools := []string{
		"get_status", "list_calls", "get_call", "list_active_calls",
		"wait_for_incoming_call", "list_recordings", "list_routes", "test_route",
	}
	for _, name := range readTools {
		if !l.app.mcpToolEnabled(name) {
			continue
		}
		switch name {
		case "get_status":
			mcp.AddTool(server, mcpTool(name), l.app.mcpGetStatus)
		case "list_calls":
			mcp.AddTool(server, mcpTool(name), l.app.mcpListCalls)
		case "get_call":
			mcp.AddTool(server, mcpTool(name), l.app.mcpGetCall)
		case "list_active_calls":
			mcp.AddTool(server, mcpTool(name), l.app.mcpListActiveCalls)
		case "wait_for_incoming_call":
			mcp.AddTool(server, mcpTool(name), l.app.mcpWaitForIncomingCall)
		case "list_recordings":
			mcp.AddTool(server, mcpTool(name), l.app.mcpListRecordings)
		case "list_routes":
			mcp.AddTool(server, mcpTool(name), l.app.mcpListRoutes)
		case "test_route":
			mcp.AddTool(server, mcpTool(name), l.app.mcpTestRoute)
		}
	}
	if includeControl {
		if l.app.mcpToolEnabled("send_dtmf") {
			mcp.AddTool(server, mcpTool("send_dtmf"), l.app.mcpSendDTMF)
		}
		if l.app.mcpToolEnabled("create_call") {
			mcp.AddTool(server, mcpTool("create_call"), l.app.mcpCreateCall)
		}
		if l.app.mcpToolEnabled("update_call") {
			mcp.AddTool(server, mcpTool("update_call"), l.app.mcpUpdateCall)
		}
		if l.app.mcpToolEnabled("hangup_call") {
			mcp.AddTool(server, mcpTool("hangup_call"), l.app.mcpHangupCall)
		}
		if l.app.mcpToolEnabled("create_route") {
			mcp.AddTool(server, mcpTool("create_route"), l.app.mcpCreateRoute)
		}
		if l.app.mcpToolEnabled("update_route") {
			mcp.AddTool(server, mcpTool("update_route"), l.app.mcpUpdateRoute)
		}
		if l.app.mcpToolEnabled("delete_route") {
			mcp.AddTool(server, mcpTool("delete_route"), l.app.mcpDeleteRoute)
		}
		if l.app.mcpToolEnabled("set_route_default") {
			mcp.AddTool(server, mcpTool("set_route_default"), l.app.mcpSetRouteDefault)
		}
		if l.app.mcpToolEnabled("set_route_bypass") {
			mcp.AddTool(server, mcpTool("set_route_bypass"), l.app.mcpSetRouteBypass)
		}
		if l.app.mcpToolEnabled("reorder_routes") {
			mcp.AddTool(server, mcpTool("reorder_routes"), l.app.mcpReorderRoutes)
		}
	}
	return server
}

func (l *mcpLayer) rebuild() {
	readServer := l.newServer(false)
	controlServer := l.newServer(true)
	l.mu.Lock()
	l.readServer = readServer
	l.controlServer = controlServer
	l.mu.Unlock()
}

func (l *mcpLayer) serverFor(ctx context.Context) *mcp.Server {
	key := mcpKeyFromContext(ctx)
	l.mu.RLock()
	defer l.mu.RUnlock()
	if key != nil && key.HasScope("control") {
		return l.controlServer
	}
	return l.readServer
}

func mcpTool(name string) *mcp.Tool {
	meta := mcpToolMetaFor(name)
	openWorld := true
	annotations := &mcp.ToolAnnotations{
		Title:         meta.Title,
		ReadOnlyHint:  meta.ReadOnly,
		OpenWorldHint: &openWorld,
	}
	if !meta.ReadOnly {
		destructive := true
		annotations.DestructiveHint = &destructive
	}
	return &mcp.Tool{
		Name:        meta.Name,
		Title:       meta.Title,
		Description: meta.Description,
		Annotations: annotations,
	}
}

func mcpToolMetaFor(name string) mcpToolMeta {
	for _, meta := range mcpToolMetas {
		if meta.Name == name {
			return meta
		}
	}
	return mcpToolMeta{Name: name}
}

func mcpJSON(value any) (*mcp.CallToolResult, any, error) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: string(data)}},
	}, nil, nil
}

func (a *App) mcpEnabled() bool {
	value, ok, err := a.store.GetSetting(settingMCPEnabled)
	return err == nil && ok && value == "1"
}

func (a *App) mcpToolDefaults() map[string]bool {
	enabled := map[string]bool{}
	for _, meta := range mcpToolMetas {
		enabled[meta.Name] = meta.Name != "wait_for_incoming_call"
	}
	return enabled
}

func (a *App) mcpEnabledToolSet() map[string]bool {
	value, ok, err := a.store.GetSetting(settingMCPTools)
	if err != nil || !ok || strings.TrimSpace(value) == "" {
		return a.mcpToolDefaults()
	}
	enabled := map[string]bool{}
	if strings.TrimSpace(value) == "-" {
		return enabled
	}
	for _, name := range strings.Split(value, ",") {
		name = strings.TrimSpace(name)
		if name != "" {
			enabled[name] = true
		}
	}
	return enabled
}

func (a *App) mcpToolEnabled(name string) bool {
	return a.mcpEnabledToolSet()[name]
}

func (a *App) saveMCPEnabledTools(enabled map[string]bool) error {
	names := make([]string, 0, len(enabled))
	for _, meta := range mcpToolMetas {
		if enabled[meta.Name] {
			names = append(names, meta.Name)
		}
	}
	value := strings.Join(names, ",")
	if value == "" {
		value = "-"
	}
	return a.store.SetSetting(settingMCPTools, value)
}

type mcpKeyContextKey struct{}

func mcpKeyFromContext(ctx context.Context) *store.APIKey {
	key, _ := ctx.Value(mcpKeyContextKey{}).(*store.APIKey)
	return key
}

func verifyAPIKeySecret(key *store.APIKey, secretValue string) bool {
	if key == nil || key.RevokedAt != nil {
		return false
	}
	got := secret.HashSecret(secretValue)
	return subtle.ConstantTimeCompare([]byte(got), []byte(key.SecretHash)) == 1
}

func (a *App) authenticateMCPKey(r *http.Request) (*store.APIKey, bool) {
	var key *store.APIKey
	var err error

	if sid, secretValue, ok := r.BasicAuth(); ok {
		key, err = a.store.FindAPIKey(sid)
		if err != nil || !verifyAPIKeySecret(key, secretValue) {
			return nil, false
		}
	} else {
		token := strings.TrimSpace(r.Header.Get("X-API-Key"))
		if token == "" {
			auth := strings.TrimSpace(r.Header.Get("Authorization"))
			if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
				token = strings.TrimSpace(auth[7:])
			}
		}
		if token == "" {
			return nil, false
		}
		if strings.HasPrefix(token, "SK") && strings.Contains(token, ":") {
			sid, secretValue, ok := strings.Cut(token, ":")
			if !ok {
				return nil, false
			}
			key, err = a.store.FindAPIKey(strings.TrimSpace(sid))
			if err != nil || !verifyAPIKeySecret(key, secretValue) {
				return nil, false
			}
		} else {
			key, err = a.store.FindAPIKeyBySecretHash(secret.HashSecret(token))
			if err != nil {
				return nil, false
			}
		}
	}

	if key == nil || key.RevokedAt != nil || !key.HasScope("mcp") {
		return nil, false
	}
	a.store.TouchAPIKey(key.SID)
	return key, true
}

func (a *App) mcpHTTPHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.mcpEnabled() {
			http.NotFound(w, r)
			return
		}
		key, ok := a.authenticateMCPKey(r)
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="Vani"`)
			writeError(w, http.StatusUnauthorized, "Invalid API key or missing mcp scope")
			return
		}
		ctx := context.WithValue(r.Context(), mcpKeyContextKey{}, key)
		a.mcp.handler.ServeHTTP(w, r.WithContext(ctx))
	})
}

func mcpRecordings(recordings []store.Recording) []map[string]any {
	out := make([]map[string]any, 0, len(recordings))
	for _, recording := range recordings {
		out = append(out, map[string]any{
			"sid":          recording.SID,
			"call_sid":     recording.CallSID,
			"account_sid":  recording.AccountSID,
			"duration":     recording.Duration,
			"date_created": recording.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	return out
}

func (a *App) mcpStatePayload() map[string]any {
	tools := make([]map[string]any, 0, len(mcpToolMetas))
	for _, meta := range mcpToolMetas {
		tools = append(tools, map[string]any{
			"name":         meta.Name,
			"title":        meta.Title,
			"description":  meta.Description,
			"read_only":    meta.ReadOnly,
			"control_only": meta.ControlOnly,
			"enabled":      a.mcpToolEnabled(meta.Name),
		})
	}
	return map[string]any{
		"enabled":  a.mcpEnabled(),
		"endpoint": "/v1/mcp",
		"tools":    tools,
	}
}

func (a *App) handleMCPState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.mcpStatePayload())
}

func (a *App) handleMCPUpdate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled *bool           `json:"enabled"`
		Tools   map[string]bool `json:"tools"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if body.Enabled != nil {
		value := "0"
		if *body.Enabled {
			value = "1"
		}
		if err := a.store.SetSetting(settingMCPEnabled, value); err != nil {
			writeError(w, http.StatusInternalServerError, "Could not save MCP state")
			return
		}
	}
	if len(body.Tools) > 0 {
		known := map[string]bool{}
		for _, meta := range mcpToolMetas {
			known[meta.Name] = true
		}
		enabled := a.mcpEnabledToolSet()
		for name, value := range body.Tools {
			if !known[name] {
				writeError(w, http.StatusBadRequest, "Unknown MCP tool: "+name)
				return
			}
			if value {
				enabled[name] = true
			} else {
				delete(enabled, name)
			}
		}
		if err := a.saveMCPEnabledTools(enabled); err != nil {
			writeError(w, http.StatusInternalServerError, "Could not save MCP tools")
			return
		}
		a.mcp.rebuild()
	}
	writeJSON(w, http.StatusOK, a.mcpStatePayload())
}

type mcpStatusParams struct{}

func (a *App) mcpGetStatus(ctx context.Context, _ *mcp.CallToolRequest, _ mcpStatusParams) (*mcp.CallToolResult, any, error) {
	creds, configured, _ := a.loadJio()
	status := a.statusOrOffline(ctx)
	jio := map[string]any{"configured": configured}
	if configured {
		jio["public_id"] = creds.PublicID
		jio["realm"] = creds.Realm
		jio["proxy_host"] = creds.ProxyHost
	}
	return mcpJSON(map[string]any{
		"online":         status.Online,
		"registration":   status.Registration,
		"engine":         status.Engine,
		"daemon":         status.Daemon,
		"setup_complete": a.setupComplete(),
		"account_sid":    a.accountSID(),
		"expose":         a.exposeEnabled(),
		"desired_up":     a.desiredUp(),
		"jio":            jio,
		"media":          a.mediaStatus(),
	})
}

type mcpListCallsParams struct {
	Limit     int    `json:"limit,omitempty" jsonschema:"Maximum calls to return, up to 100."`
	Offset    int    `json:"offset,omitempty" jsonschema:"Zero-based offset for pagination."`
	Status    string `json:"status,omitempty" jsonschema:"Filter by call status."`
	Direction string `json:"direction,omitempty" jsonschema:"Filter by inbound or outbound direction."`
	To        string `json:"to,omitempty" jsonschema:"Filter by destination number."`
	From      string `json:"from,omitempty" jsonschema:"Filter by caller number."`
	Query     string `json:"q,omitempty" jsonschema:"Search calls by number, SID, or metadata."`
}

func (a *App) mcpListCalls(_ context.Context, _ *mcp.CallToolRequest, params mcpListCallsParams) (*mcp.CallToolResult, any, error) {
	account, err := a.ensureAccount()
	if err != nil {
		return nil, nil, err
	}
	limit := params.Limit
	if limit <= 0 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}
	offset := params.Offset
	if offset < 0 {
		offset = 0
	}
	filters := map[string]string{}
	for key, value := range map[string]string{
		"status": params.Status, "direction": params.Direction,
		"to": params.To, "from": params.From, "q": params.Query,
	} {
		if value = strings.TrimSpace(value); value != "" {
			filters[key] = value
		}
	}
	calls, err := a.ListCalls(account, limit, offset, filters)
	if err != nil {
		return nil, nil, err
	}
	total, err := a.store.CountCalls(account.SID, filters)
	if err != nil {
		return nil, nil, err
	}
	out := make([]map[string]any, 0, len(calls))
	for i := range calls {
		out = append(out, dashboardCall(&calls[i]))
	}
	return mcpJSON(map[string]any{"calls": out, "limit": limit, "offset": offset, "total": total})
}

type mcpWaitForIncomingParams struct {
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"How long to wait, up to 60 seconds. Defaults to 25."`
	After          string `json:"after,omitempty" jsonschema:"RFC3339 timestamp to search after. Defaults to 30 seconds ago."`
}

func (a *App) mcpWaitForIncomingCall(ctx context.Context, _ *mcp.CallToolRequest, params mcpWaitForIncomingParams) (*mcp.CallToolResult, any, error) {
	account, err := a.ensureAccount()
	if err != nil {
		return nil, nil, err
	}
	timeout := params.TimeoutSeconds
	if timeout <= 0 {
		timeout = 25
	}
	if timeout > 60 {
		timeout = 60
	}
	since := time.Now().Add(-30 * time.Second)
	if strings.TrimSpace(params.After) != "" {
		parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(params.After))
		if err != nil {
			return nil, nil, fmt.Errorf("after must be RFC3339: %w", err)
		}
		since = parsed
	}
	deadline := time.Now().Add(time.Duration(timeout) * time.Second)
	for {
		calls, err := a.store.ListCalls(account.SID, 20, 0, map[string]string{"direction": "inbound"})
		if err != nil {
			return nil, nil, err
		}
		for i := range calls {
			call := &calls[i]
			if call.CreatedAt.Before(since) {
				continue
			}
			if call.Status == "ringing" || call.Status == "in-progress" {
				return mcpJSON(map[string]any{
					"call":  dashboardCall(call),
					"after": time.Now().UTC().Format(time.RFC3339),
				})
			}
		}
		if time.Now().After(deadline) {
			return mcpJSON(map[string]any{
				"call":      nil,
				"timed_out": true,
				"after":     time.Now().UTC().Format(time.RFC3339),
			})
		}
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

type mcpCallParams struct {
	SID string `json:"sid" jsonschema:"Call SID, for example CA..."`
}

func (a *App) mcpGetCall(_ context.Context, _ *mcp.CallToolRequest, params mcpCallParams) (*mcp.CallToolResult, any, error) {
	account, err := a.ensureAccount()
	if err != nil {
		return nil, nil, err
	}
	sid := strings.TrimSpace(params.SID)
	if sid == "" {
		return nil, nil, fmt.Errorf("sid is required")
	}
	rec, err := a.GetCall(account, sid)
	if err != nil {
		return nil, nil, err
	}
	events, _ := a.store.ListEvents(300)
	var callEvents []store.Event
	for _, event := range events {
		if event.CallSID == sid {
			callEvents = append(callEvents, event)
		}
	}
	recordings, _ := a.store.ListRecordings(sid)
	return mcpJSON(map[string]any{
		"call":       dashboardCall(rec),
		"events":     callEvents,
		"recordings": mcpRecordings(recordings),
		"media":      a.mediaInfoFor(sid),
	})
}

type mcpSendDTMFParams struct {
	SID    string `json:"sid" jsonschema:"Call SID, for example CA..."`
	Digits string `json:"digits" jsonschema:"DTMF digits to send."`
}

func (a *App) mcpListActiveCalls(_ context.Context, _ *mcp.CallToolRequest, _ mcpStatusParams) (*mcp.CallToolResult, any, error) {
	srv := a.mediaServer()
	if srv == nil {
		return mcpJSON(map[string]any{"calls": []any{}, "running": false})
	}
	calls := srv.Calls()
	out := make([]media.CallSnapshot, 0, len(calls))
	for _, call := range calls {
		out = append(out, call.Snapshot())
	}
	return mcpJSON(map[string]any{"calls": out, "running": true})
}

func (a *App) mcpSendDTMF(_ context.Context, _ *mcp.CallToolRequest, params mcpSendDTMFParams) (*mcp.CallToolResult, any, error) {
	sid := strings.TrimSpace(params.SID)
	digits := strings.TrimSpace(params.Digits)
	if sid == "" {
		return nil, nil, fmt.Errorf("sid is required")
	}
	if digits == "" {
		return nil, nil, fmt.Errorf("digits is required")
	}
	srv := a.mediaServer()
	if srv == nil {
		return nil, nil, fmt.Errorf("media server is not running")
	}
	for _, call := range srv.Calls() {
		if call.SID == sid {
			call.SendDigits(digits)
			return mcpJSON(map[string]any{"ok": true, "sid": sid, "digits": digits})
		}
	}
	return nil, nil, fmt.Errorf("active call not found: %s", sid)
}

type mcpCreateCallParams struct {
	To                   string `json:"to" jsonschema:"Destination phone number."`
	From                 string `json:"from,omitempty" jsonschema:"Caller ID stored for compatibility."`
	URL                  string `json:"url,omitempty" jsonschema:"TwiML URL fetched after the call answers."`
	TwiML                string `json:"twiml,omitempty" jsonschema:"Inline TwiML executed after answer."`
	StreamURL            string `json:"stream_url,omitempty" jsonschema:"WebSocket media stream URL."`
	StatusCallback       string `json:"status_callback,omitempty" jsonschema:"Status callback URL."`
	StatusCallbackMethod string `json:"status_callback_method,omitempty" jsonschema:"Status callback HTTP method."`
	Record               bool   `json:"record,omitempty" jsonschema:"Record the caller side of the call."`
	SendDigits           string `json:"send_digits,omitempty" jsonschema:"DTMF digits to send after answer."`
	Timeout              int    `json:"timeout,omitempty" jsonschema:"Ring timeout in seconds."`
}

func (a *App) mcpCreateCall(ctx context.Context, _ *mcp.CallToolRequest, params mcpCreateCallParams) (*mcp.CallToolResult, any, error) {
	account, err := a.ensureAccount()
	if err != nil {
		return nil, nil, err
	}
	values := map[string]string{
		"To":                   params.To,
		"From":                 params.From,
		"Url":                  params.URL,
		"Twiml":                params.TwiML,
		"StreamUrl":            params.StreamURL,
		"StatusCallback":       params.StatusCallback,
		"StatusCallbackMethod": params.StatusCallbackMethod,
		"SendDigits":           params.SendDigits,
	}
	if params.Record {
		values["Record"] = "true"
	}
	if params.Timeout > 0 {
		values["Timeout"] = fmt.Sprintf("%d", params.Timeout)
	}
	rec, err := a.CreateCall(ctx, account, values)
	if err != nil {
		return nil, nil, err
	}
	return mcpJSON(dashboardCall(rec))
}

type mcpUpdateCallParams struct {
	SID            string `json:"sid" jsonschema:"Call SID, for example CA..."`
	Status         string `json:"status,omitempty" jsonschema:"completed or canceled."`
	TwiML          string `json:"twiml,omitempty" jsonschema:"Inline TwiML to replace the current instructions."`
	URL            string `json:"url,omitempty" jsonschema:"TwiML URL to replace the current instructions."`
	StatusCallback string `json:"status_callback,omitempty" jsonschema:"Updated status callback URL."`
}

func (a *App) mcpUpdateCall(ctx context.Context, _ *mcp.CallToolRequest, params mcpUpdateCallParams) (*mcp.CallToolResult, any, error) {
	account, err := a.ensureAccount()
	if err != nil {
		return nil, nil, err
	}
	sid := strings.TrimSpace(params.SID)
	if sid == "" {
		return nil, nil, fmt.Errorf("sid is required")
	}
	values := map[string]string{
		"Status":         params.Status,
		"Twiml":          params.TwiML,
		"Url":            params.URL,
		"StatusCallback": params.StatusCallback,
	}
	rec, err := a.UpdateCall(ctx, account, sid, values)
	if err != nil {
		return nil, nil, err
	}
	return mcpJSON(dashboardCall(rec))
}

func (a *App) mcpHangupCall(ctx context.Context, _ *mcp.CallToolRequest, params mcpCallParams) (*mcp.CallToolResult, any, error) {
	account, err := a.ensureAccount()
	if err != nil {
		return nil, nil, err
	}
	sid := strings.TrimSpace(params.SID)
	if sid == "" {
		return nil, nil, fmt.Errorf("sid is required")
	}
	if err := a.HangupCall(ctx, account, sid); err != nil {
		return nil, nil, err
	}
	return mcpJSON(map[string]any{"ok": true, "sid": sid})
}

type mcpListRecordingsParams struct {
	SID string `json:"sid" jsonschema:"Call SID, for example CA..."`
}

func (a *App) mcpListRecordings(_ context.Context, _ *mcp.CallToolRequest, params mcpListRecordingsParams) (*mcp.CallToolResult, any, error) {
	account, err := a.ensureAccount()
	if err != nil {
		return nil, nil, err
	}
	sid := strings.TrimSpace(params.SID)
	if sid == "" {
		return nil, nil, fmt.Errorf("sid is required")
	}
	if _, err := a.GetCall(account, sid); err != nil {
		return nil, nil, err
	}
	recordings, err := a.store.ListRecordings(sid)
	if err != nil {
		return nil, nil, err
	}
	return mcpJSON(map[string]any{"recordings": mcpRecordings(recordings)})
}

type mcpListRoutesParams struct {
	Direction string `json:"direction,omitempty" jsonschema:"inbound, outbound, or both."`
}

func (a *App) mcpListRoutes(_ context.Context, _ *mcp.CallToolRequest, params mcpListRoutesParams) (*mcp.CallToolResult, any, error) {
	direction := strings.ToLower(strings.TrimSpace(params.Direction))
	if direction == "" || direction == "both" {
		return mcpJSON(map[string]any{
			"inbound":  a.routingConfig(routingInbound),
			"outbound": a.routingConfig(routingOutbound),
		})
	}
	if direction != routingInbound && direction != routingOutbound {
		return nil, nil, fmt.Errorf("direction must be inbound, outbound, or both")
	}
	return mcpJSON(map[string]any{direction: a.routingConfig(direction)})
}

type mcpTestRouteParams struct {
	Direction string `json:"direction,omitempty" jsonschema:"inbound or outbound; defaults to inbound."`
	From      string `json:"from,omitempty" jsonschema:"Caller number."`
	To        string `json:"to,omitempty" jsonschema:"Dialed number."`
}

func (a *App) mcpTestRoute(_ context.Context, _ *mcp.CallToolRequest, params mcpTestRouteParams) (*mcp.CallToolResult, any, error) {
	direction := strings.ToLower(strings.TrimSpace(params.Direction))
	if direction == "" {
		direction = routingInbound
	}
	if direction != routingInbound && direction != routingOutbound {
		return nil, nil, fmt.Errorf("direction must be inbound or outbound")
	}
	return mcpJSON(map[string]any{
		"bypass":  a.routingBypass(direction),
		"matched": a.matchRoute(direction, params.From, params.To),
		"default": a.routingDefault(direction),
	})
}

type mcpRouteParams struct {
	ID           int64  `json:"id,omitempty" jsonschema:"Rule ID for update/delete."`
	Direction    string `json:"direction" jsonschema:"inbound or outbound."`
	Name         string `json:"name,omitempty" jsonschema:"Rule name."`
	Enabled      *bool  `json:"enabled,omitempty" jsonschema:"Whether the rule is enabled."`
	FromMode     string `json:"from_mode,omitempty" jsonschema:"any, exact, prefix, or regex."`
	MatchFrom    string `json:"match_from,omitempty" jsonschema:"Caller match value."`
	ToMode       string `json:"to_mode,omitempty" jsonschema:"any, exact, prefix, or regex."`
	MatchTo      string `json:"match_to,omitempty" jsonschema:"Dialed number match value."`
	Action       string `json:"action,omitempty" jsonschema:"fallback, stream, twiml_url, inline_twiml, forward, softphone, or reject."`
	StreamURL    string `json:"stream_url,omitempty" jsonschema:"Media stream URL for the stream action."`
	TwiMLURL     string `json:"twiml_url,omitempty" jsonschema:"TwiML URL for the twiml_url action."`
	InlineTwiML  string `json:"inline_twiml,omitempty" jsonschema:"Inline TwiML for the inline_twiml action."`
	RejectReason string `json:"reject_reason,omitempty" jsonschema:"Reason for the reject action."`
	SIPURI       string `json:"sip_uri,omitempty" jsonschema:"SIP URI for the forward action."`
}

func mcpRouteDirection(value string) (string, error) {
	direction := strings.ToLower(strings.TrimSpace(value))
	if direction != routingInbound && direction != routingOutbound {
		return "", fmt.Errorf("direction must be inbound or outbound")
	}
	return direction, nil
}

func (a *App) findRoute(direction string, id int64) (*store.Route, error) {
	routes, err := a.store.ListRoutes(direction)
	if err != nil {
		return nil, err
	}
	for i := range routes {
		if routes[i].ID == id {
			return &routes[i], nil
		}
	}
	return nil, store.ErrNotFound
}

func (a *App) routeFromParams(params mcpRouteParams, existing *store.Route) (*store.Route, error) {
	direction, err := mcpRouteDirection(params.Direction)
	if err != nil {
		return nil, err
	}
	route := &store.Route{Direction: direction, Enabled: true, FromMode: "any", ToMode: "any"}
	if existing != nil {
		*route = *existing
		route.Direction = direction
	}
	if strings.TrimSpace(params.Name) != "" {
		route.Name = strings.TrimSpace(params.Name)
	}
	if params.Enabled != nil {
		route.Enabled = *params.Enabled
	}
	if strings.TrimSpace(params.FromMode) != "" {
		route.FromMode = strings.TrimSpace(params.FromMode)
	}
	if strings.TrimSpace(params.MatchFrom) != "" {
		route.MatchFrom = strings.TrimSpace(params.MatchFrom)
	}
	if strings.TrimSpace(params.ToMode) != "" {
		route.ToMode = strings.TrimSpace(params.ToMode)
	}
	if strings.TrimSpace(params.MatchTo) != "" {
		route.MatchTo = strings.TrimSpace(params.MatchTo)
	}
	if strings.TrimSpace(params.Action) != "" {
		route.Action = strings.TrimSpace(params.Action)
	}
	if strings.TrimSpace(params.StreamURL) != "" {
		route.StreamURL = strings.TrimSpace(params.StreamURL)
	}
	if strings.TrimSpace(params.TwiMLURL) != "" {
		route.TwiMLURL = strings.TrimSpace(params.TwiMLURL)
	}
	if strings.TrimSpace(params.InlineTwiML) != "" {
		route.InlineTwiML = strings.TrimSpace(params.InlineTwiML)
	}
	if strings.TrimSpace(params.RejectReason) != "" {
		route.RejectReason = strings.TrimSpace(params.RejectReason)
	}
	if strings.TrimSpace(params.SIPURI) != "" {
		route.SIPURI = strings.TrimSpace(params.SIPURI)
	}
	if err := validateRoute(route); err != nil {
		return nil, err
	}
	return route, nil
}

func (a *App) mcpCreateRoute(_ context.Context, _ *mcp.CallToolRequest, params mcpRouteParams) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(params.Name) == "" {
		return nil, nil, fmt.Errorf("name is required")
	}
	if strings.TrimSpace(params.Action) == "" {
		return nil, nil, fmt.Errorf("action is required")
	}
	route, err := a.routeFromParams(params, nil)
	if err != nil {
		return nil, nil, err
	}
	count, _ := a.store.CountRoutes(route.Direction)
	wasDirect := route.Direction == routingInbound && a.inboundSoftphoneDirect()
	if err := a.store.CreateRoute(route); err != nil {
		return nil, nil, err
	}
	if count == 0 {
		_ = a.setRoutingBypass(route.Direction, false)
	}
	if route.Direction == routingInbound && wasDirect != a.inboundSoftphoneDirect() {
		a.refreshInboundRouting()
	}
	return mcpJSON(route)
}

func (a *App) mcpUpdateRoute(_ context.Context, _ *mcp.CallToolRequest, params mcpRouteParams) (*mcp.CallToolResult, any, error) {
	direction, err := mcpRouteDirection(params.Direction)
	if err != nil {
		return nil, nil, err
	}
	if params.ID <= 0 {
		return nil, nil, fmt.Errorf("id is required")
	}
	existing, err := a.findRoute(direction, params.ID)
	if err != nil {
		return nil, nil, err
	}
	route, err := a.routeFromParams(params, existing)
	if err != nil {
		return nil, nil, err
	}
	if err := a.store.UpdateRoute(route); err != nil {
		return nil, nil, err
	}
	return mcpJSON(route)
}

func (a *App) mcpDeleteRoute(_ context.Context, _ *mcp.CallToolRequest, params mcpRouteParams) (*mcp.CallToolResult, any, error) {
	direction, err := mcpRouteDirection(params.Direction)
	if err != nil {
		return nil, nil, err
	}
	if params.ID <= 0 {
		return nil, nil, fmt.Errorf("id is required")
	}
	wasDirect := direction == routingInbound && a.inboundSoftphoneDirect()
	if err := a.store.DeleteRoute(direction, params.ID); err != nil {
		return nil, nil, err
	}
	count, _ := a.store.CountRoutes(direction)
	if count == 0 {
		_ = a.setRoutingBypass(direction, true)
	}
	if direction == routingInbound && wasDirect != a.inboundSoftphoneDirect() {
		a.refreshInboundRouting()
	}
	return mcpJSON(map[string]any{"ok": true, "id": params.ID, "direction": direction})
}

type mcpRouteDefaultParams struct {
	Direction string `json:"direction" jsonschema:"inbound or outbound."`
	Action    string `json:"action" jsonschema:"pass, stream, twiml_url, or softphone."`
	URL       string `json:"url,omitempty" jsonschema:"TwiML URL for twiml_url."`
	Stream    string `json:"stream,omitempty" jsonschema:"Media stream URL for stream."`
}

func (a *App) mcpSetRouteDefault(_ context.Context, _ *mcp.CallToolRequest, params mcpRouteDefaultParams) (*mcp.CallToolResult, any, error) {
	direction, err := mcpRouteDirection(params.Direction)
	if err != nil {
		return nil, nil, err
	}
	wasDirect := direction == routingInbound && a.inboundSoftphoneDirect()
	if err := a.setRoutingDefault(direction, params.Action, params.URL, params.Stream); err != nil {
		return nil, nil, err
	}
	if direction == routingInbound && wasDirect != a.inboundSoftphoneDirect() {
		a.refreshInboundRouting()
	}
	return mcpJSON(a.routingDefault(direction))
}

type mcpRouteBypassParams struct {
	Direction string `json:"direction" jsonschema:"inbound or outbound."`
	Bypass    bool   `json:"bypass" jsonschema:"True to skip rules."`
}

func (a *App) mcpSetRouteBypass(_ context.Context, _ *mcp.CallToolRequest, params mcpRouteBypassParams) (*mcp.CallToolResult, any, error) {
	direction, err := mcpRouteDirection(params.Direction)
	if err != nil {
		return nil, nil, err
	}
	wasDirect := direction == routingInbound && a.inboundSoftphoneDirect()
	if err := a.setRoutingBypass(direction, params.Bypass); err != nil {
		return nil, nil, err
	}
	if direction == routingInbound && wasDirect != a.inboundSoftphoneDirect() {
		a.refreshInboundRouting()
	}
	return mcpJSON(map[string]any{"ok": true, "direction": direction, "bypass": params.Bypass})
}

type mcpReorderRoutesParams struct {
	Direction string  `json:"direction" jsonschema:"inbound or outbound."`
	IDs       []int64 `json:"ids" jsonschema:"Route IDs in desired priority order."`
}

func (a *App) mcpReorderRoutes(_ context.Context, _ *mcp.CallToolRequest, params mcpReorderRoutesParams) (*mcp.CallToolResult, any, error) {
	direction, err := mcpRouteDirection(params.Direction)
	if err != nil {
		return nil, nil, err
	}
	if len(params.IDs) == 0 {
		return nil, nil, fmt.Errorf("ids is required")
	}
	if err := a.store.ReorderRoutes(direction, params.IDs); err != nil {
		return nil, nil, err
	}
	return mcpJSON(map[string]any{"ok": true, "direction": direction, "rules": a.routingConfig(direction)["rules"]})
}
