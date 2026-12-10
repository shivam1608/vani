package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/shivam1608/vani/backend/internal/secret"
	"github.com/shivam1608/vani/backend/internal/store"
)

func (a *App) handleOverview(w http.ResponseWriter, r *http.Request) {
	status := a.statusOrOffline(r.Context())
	creds, configured, _ := a.loadJio()
	accountSID := a.accountSID()
	jio := map[string]any{"configured": configured}
	if configured {
		jio["public_id"] = creds.PublicID
		jio["realm"] = creds.Realm
		jio["proxy_host"] = creds.ProxyHost
		jio["hostname"] = creds.Hostname
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":        Version,
		"uptime":         int(time.Since(a.started).Seconds()),
		"daemon":         status,
		"jio":            jio,
		"account_sid":    accountSID,
		"setup_complete": a.setupComplete(),
		"expose":         a.exposeEnabled(),
		"desired_up":     a.desiredUp(),
		"media":          a.mediaStatus(),
		"addresses":      a.networkList(r.Context()),
		"sip_port":       5061,
	})
}

func (a *App) handleSIPUp(w http.ResponseWriter, r *http.Request) {
	if !a.setupComplete() {
		writeError(w, http.StatusConflict, "Configure the Jio bridge before starting SIP")
		return
	}
	_ = a.setDesiredUp(true)
	go a.applyConfigNow(context.Background())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "pending": true, "status": a.statusOrOffline(r.Context())})
}

func (a *App) handleSIPDown(w http.ResponseWriter, r *http.Request) {
	_ = a.setDesiredUp(false)
	cctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	resp, err := a.sipd.Down(cctx)
	cancel()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": strings.TrimSpace(resp), "status": a.statusOrOffline(r.Context())})
}

func (a *App) handleSIPRestart(w http.ResponseWriter, r *http.Request) {
	if !a.setupComplete() {
		writeError(w, http.StatusConflict, "Configure the Jio bridge first")
		return
	}
	cctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	resp, err := a.sipd.Restart(cctx)
	cancel()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": strings.TrimSpace(resp), "status": a.statusOrOffline(r.Context())})
}

func (a *App) handleSIPReload(w http.ResponseWriter, r *http.Request) {
	a.configMu.Lock()
	a.lastEnvHash = ""
	a.configMu.Unlock()
	go a.applyConfigNow(context.Background())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "pending": true, "status": a.statusOrOffline(r.Context())})
}

func (a *App) handleSIPLogs(w http.ResponseWriter, r *http.Request) {
	lines := 200
	if v, err := strconv.Atoi(r.URL.Query().Get("lines")); err == nil && v > 0 && v <= 2000 {
		lines = v
	}
	cctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	raw, err := a.sipd.Logs(cctx, lines)
	cancel()
	out := map[string]any{
		"backend": a.logs.Snapshot(lines),
	}
	if err != nil {
		out["sipd"] = ""
		out["error"] = err.Error()
	} else {
		out["sipd"] = raw
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *App) handleLogStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "Streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ch, cancel := a.logs.Subscribe()
	defer cancel()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case entry, open := <-ch:
			if !open {
				return
			}
			payload, _ := json.Marshal(entry)
			fmt.Fprintf(w, "event: log\ndata: %s\n\n", payload)
			flusher.Flush()
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func (a *App) networkList(ctx context.Context) []map[string]any {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	nets, err := a.sipd.Networks(cctx)
	cancel()
	var out []map[string]any
	seen := map[string]bool{}
	if err == nil {
		for _, n := range nets {
			if n.Loopback && n.Family == "ipv4" {
				continue
			}
			key := n.Family + "|" + n.Address
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, map[string]any{
				"name": n.Name, "family": n.Family, "address": n.Address,
				"is_up": n.IsUp, "loopback": n.Loopback, "source": "sipd",
			})
		}
	}
	for _, addr := range a.localAddresses() {
		key := fmt.Sprintf("%v|%v", addr["family"], addr["address"])
		if seen[key] {
			continue
		}
		if loop, _ := addr["loopback"].(bool); loop {
			continue
		}
		seen[key] = true
		addr["source"] = "host"
		out = append(out, addr)
	}
	return out
}

func (a *App) handleNetwork(w http.ResponseWriter, r *http.Request) {
	user, pass, err := a.revealLocalCredentials()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not load local SIP credentials")
		return
	}
	expose := a.exposeEnabled()
	bind := "127.0.0.1"
	if expose {
		bind = "0.0.0.0"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"addresses":      a.networkList(r.Context()),
		"expose":         expose,
		"bind":           bind,
		"port":           5061,
		"local_user":     user,
		"local_password": pass,
		"local_realm":    "vani",
		"transport":      "UDP",
	})
}

func (a *App) handleExpose(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if body.Enabled && !a.setupComplete() {
		writeError(w, http.StatusConflict, "Configure the Jio bridge before exposing SIP")
		return
	}
	if _, _, err := a.ensureLocalCredentials(); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not prepare local SIP credentials")
		return
	}
	if err := a.setExpose(body.Enabled); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not save exposure setting")
		return
	}
	a.configMu.Lock()
	a.lastEnvHash = ""
	a.desiredDirty = true
	a.configMu.Unlock()
	go a.applyConfigNow(context.Background())
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"expose":  body.Enabled,
		"pending": true,
		"status":  a.statusOrOffline(r.Context()),
	})
}

func (a *App) handleSIPCredentials(w http.ResponseWriter, r *http.Request) {
	user, pass, err := a.revealLocalCredentials()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not load local SIP credentials")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"username": user,
		"password": pass,
		"realm":    "vani",
		"port":     5061,
	})
}

func (a *App) handleRotateSIPCredentials(w http.ResponseWriter, r *http.Request) {
	user, pass, err := a.rotateLocalCredentials()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.restartMedia()
	a.configMu.Lock()
	a.lastEnvHash = ""
	a.desiredDirty = true
	a.configMu.Unlock()
	go a.applyConfigNow(context.Background())
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"username": user,
		"password": pass,
		"realm":    "vani",
		"pending":  true,
	})
}

func (a *App) handleSettings(w http.ResponseWriter, r *http.Request) {
	creds, configured, _ := a.loadJio()
	admin, _ := a.auth.CurrentAdmin(r)
	adminName := ""
	if admin != nil {
		adminName = admin.Username
	}
	out := map[string]any{
		"inbound_url":              a.inboundURL(),
		"inbound_stream_url":       a.inboundStreamURL(),
		"outbound_url":             a.outboundURL(),
		"outbound_stream_url":      a.outboundStreamURL(),
		"expose":                   a.exposeEnabled(),
		"desired_up":               a.desiredUp(),
		"setup_complete":           a.setupComplete(),
		"router_ip":                a.jioRouterSetting(),
		"hostname":                 a.jioHostnameSetting(),
		"configured":               configured,
		"public_base_url":          a.publicBaseURL(),
		"public_base_url_override": a.publicBaseURLOverride(),
		"public_base_url_env":      strings.TrimRight(strings.TrimSpace(a.cfg.PublicBaseURL), "/"),
		"admin_username":           adminName,
	}
	if configured {
		out["public_id"] = creds.PublicID
		out["realm"] = creds.Realm
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *App) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		InboundURL        *string `json:"inbound_url"`
		InboundStreamURL  *string `json:"inbound_stream_url"`
		OutboundURL       *string `json:"outbound_url"`
		OutboundStreamURL *string `json:"outbound_stream_url"`
		PublicBaseURL     *string `json:"public_base_url"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	publicBaseURL := ""
	publicBaseURLSet := body.PublicBaseURL != nil
	if publicBaseURLSet {
		publicBaseURL = strings.TrimRight(strings.TrimSpace(*body.PublicBaseURL), "/")
		if publicBaseURL != "" &&
			!strings.HasPrefix(publicBaseURL, "http://") &&
			!strings.HasPrefix(publicBaseURL, "https://") {
			writeError(w, http.StatusBadRequest, "Public base URL must start with http:// or https://")
			return
		}
	}
	inboundURL := a.inboundURL()
	inboundStream := a.inboundStreamURL()
	outboundURL := a.outboundURL()
	outboundStream := a.outboundStreamURL()
	if body.InboundURL != nil {
		inboundURL = strings.TrimSpace(*body.InboundURL)
	}
	if body.InboundStreamURL != nil {
		inboundStream = strings.TrimSpace(*body.InboundStreamURL)
	}
	if body.OutboundURL != nil {
		outboundURL = strings.TrimSpace(*body.OutboundURL)
	}
	if body.OutboundStreamURL != nil {
		outboundStream = strings.TrimSpace(*body.OutboundStreamURL)
	}
	if err := a.setBridgeSettings(inboundURL, inboundStream, outboundURL, outboundStream); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not save settings")
		return
	}
	if publicBaseURLSet {
		if err := a.setPublicBaseURL(publicBaseURL); err != nil {
			writeError(w, http.StatusInternalServerError, "Could not save the public base URL")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                       true,
		"inbound_url":              inboundURL,
		"inbound_stream_url":       inboundStream,
		"outbound_url":             outboundURL,
		"outbound_stream_url":      outboundStream,
		"public_base_url":          a.publicBaseURL(),
		"public_base_url_override": a.publicBaseURLOverride(),
		"public_base_url_env":      strings.TrimRight(strings.TrimSpace(a.cfg.PublicBaseURL), "/"),
	})
}

func (a *App) handleUpdateAccount(w http.ResponseWriter, r *http.Request) {
	admin, err := a.auth.CurrentAdmin(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "Not signed in")
		return
	}
	var body struct {
		Username        string `json:"username"`
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if body.CurrentPassword == "" {
		writeError(w, http.StatusBadRequest, "Current password is required")
		return
	}
	if !secret.VerifyPassword(admin.PasswordHash, body.CurrentPassword) {
		writeError(w, http.StatusForbidden, "Current password is incorrect")
		return
	}

	username := strings.TrimSpace(body.Username)
	if username == "" {
		username = admin.Username
	}
	if len(username) > 64 || strings.ContainsAny(username, " \t\r\n") {
		writeError(w, http.StatusBadRequest, "Username must be 1-64 characters without spaces")
		return
	}

	passwordChanged := body.NewPassword != ""
	if passwordChanged && len(body.NewPassword) < 8 {
		writeError(w, http.StatusBadRequest, "New password must be at least 8 characters")
		return
	}
	usernameChanged := username != admin.Username
	if !usernameChanged && !passwordChanged {
		writeError(w, http.StatusBadRequest, "No changes to save")
		return
	}

	if usernameChanged {
		if err := a.store.UpdateAdminUsername(admin.ID, username); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				writeError(w, http.StatusConflict, "That username is already in use")
				return
			}
			writeError(w, http.StatusInternalServerError, "Could not update the username")
			return
		}
	}
	if passwordChanged {
		hash, err := secret.HashPassword(body.NewPassword)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Could not hash the new password")
			return
		}
		if err := a.store.UpdateAdminPassword(admin.ID, hash); err != nil {
			writeError(w, http.StatusInternalServerError, "Could not update the password")
			return
		}
	}
	a.logf("admin credentials updated for %s", username)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"username":         username,
		"username_changed": usernameChanged,
		"password_changed": passwordChanged,
	})
}

func (a *App) handleAccount(w http.ResponseWriter, r *http.Request) {
	account, err := a.ensureAccount()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not load account")
		return
	}
	token, err := a.store.AuthToken(account)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not decrypt auth token")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sid":           account.SID,
		"friendly_name": account.FriendlyName,
		"auth_token":    token,
		"status":        "active",
		"type":          "Full",
		"date_created":  account.CreatedAt.UTC().Format(time.RFC3339),
		"api_base":      "/v1",
	})
}

func apiKeyPayload(key *store.APIKey) map[string]any {
	item := map[string]any{
		"sid":          key.SID,
		"label":        key.Label,
		"account_sid":  key.AccountSID,
		"scopes":       key.Scopes,
		"date_created": key.CreatedAt.UTC().Format(time.RFC3339),
		"revoked":      key.RevokedAt != nil,
	}
	if key.LastUsedAt != nil {
		item["last_used_at"] = key.LastUsedAt.UTC().Format(time.RFC3339)
	}
	if key.RevokedAt != nil {
		item["date_revoked"] = key.RevokedAt.UTC().Format(time.RFC3339)
	}
	return item
}

func (a *App) handleListKeys(w http.ResponseWriter, r *http.Request) {
	account, err := a.ensureAccount()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	keys, err := a.store.ListAPIKeys(account.SID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]map[string]any, 0, len(keys))
	for i := range keys {
		out = append(out, apiKeyPayload(&keys[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": out})
}

func (a *App) handleCreateKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Label  string   `json:"label"`
		Scopes []string `json:"scopes"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	label := strings.TrimSpace(body.Label)
	if label == "" {
		label = "API key"
	}
	account, err := a.ensureAccount()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	key, token, err := a.store.CreateAPIKey(account.SID, label, body.Scopes)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := apiKeyPayload(key)
	out["secret"] = token
	writeJSON(w, http.StatusCreated, out)
}

func (a *App) handleUpdateKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Label  string   `json:"label"`
		Scopes []string `json:"scopes"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	account, err := a.ensureAccount()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	label := strings.TrimSpace(body.Label)
	if label == "" {
		label = "API key"
	}
	key, err := a.store.UpdateAPIKey(account.SID, r.PathValue("sid"), label, body.Scopes)
	if err != nil {
		writeError(w, http.StatusNotFound, "API key not found")
		return
	}
	writeJSON(w, http.StatusOK, apiKeyPayload(key))
}

func (a *App) handleRevokeKey(w http.ResponseWriter, r *http.Request) {
	account, err := a.ensureAccount()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := a.store.RevokeAPIKey(account.SID, r.PathValue("sid")); err != nil {
		writeError(w, http.StatusNotFound, "API key not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleListCalls(w http.ResponseWriter, r *http.Request) {
	account, err := a.ensureAccount()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 50
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	filters := map[string]string{}
	for _, key := range []string{"status", "to", "from", "direction", "q"} {
		if v := r.URL.Query().Get(key); v != "" {
			filters[key] = v
		}
	}
	calls, err := a.store.ListCalls(account.SID, limit, offset, filters)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	total, err := a.store.CountCalls(account.SID, filters)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]map[string]any, 0, len(calls))
	for i := range calls {
		out = append(out, dashboardCall(&calls[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"calls": out, "limit": limit, "offset": offset, "total": total})
}

func (a *App) handleCreateCall(w http.ResponseWriter, r *http.Request) {
	var body struct {
		To             string `json:"to"`
		From           string `json:"from"`
		URL            string `json:"url"`
		TwiML          string `json:"twiml"`
		StreamURL      string `json:"stream_url"`
		StatusCallback string `json:"status_callback"`
		StatusMethod   string `json:"status_callback_method"`
		Record         bool   `json:"record"`
		SendDigits     string `json:"send_digits"`
		Timeout        int    `json:"timeout"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	account, err := a.ensureAccount()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	params := map[string]string{
		"To":                   body.To,
		"From":                 body.From,
		"Url":                  body.URL,
		"Twiml":                body.TwiML,
		"StreamUrl":            body.StreamURL,
		"StatusCallback":       body.StatusCallback,
		"StatusCallbackMethod": body.StatusMethod,
		"SendDigits":           body.SendDigits,
	}
	if body.Record {
		params["Record"] = "true"
	}
	if body.Timeout > 0 {
		params["Timeout"] = strconv.Itoa(body.Timeout)
	}
	rec, err := a.CreateCall(r.Context(), account, params)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, dashboardCall(rec))
}

func (a *App) handleGetCall(w http.ResponseWriter, r *http.Request) {
	account, err := a.ensureAccount()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	rec, err := a.GetCall(account, r.PathValue("sid"))
	if err != nil {
		writeError(w, http.StatusNotFound, "Call not found")
		return
	}
	events, _ := a.store.ListEvents(300)
	var callEvents []store.Event
	for _, event := range events {
		if event.CallSID == rec.SID {
			callEvents = append(callEvents, event)
		}
	}
	recordings, _ := a.store.ListRecordings(rec.SID)
	writeJSON(w, http.StatusOK, map[string]any{
		"call":       dashboardCall(rec),
		"events":     callEvents,
		"recordings": recordings,
		"media":      a.mediaInfoFor(rec.SID),
	})
}

func (a *App) handleHangupCall(w http.ResponseWriter, r *http.Request) {
	account, err := a.ensureAccount()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := a.HangupCall(r.Context(), account, r.PathValue("sid")); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleRecordingFile(w http.ResponseWriter, r *http.Request) {
	account, err := a.ensureAccount()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	callSID := r.PathValue("sid")
	if _, err := a.GetCall(account, callSID); err != nil {
		http.NotFound(w, r)
		return
	}
	recordings, err := a.store.ListRecordings(callSID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	want := r.PathValue("rid")
	for _, recording := range recordings {
		if recording.SID == want {
			w.Header().Set("Content-Type", "audio/wav")
			w.Header().Set("Content-Disposition", "inline; filename=\""+filepath.Base(recording.Path)+"\"")
			http.ServeFile(w, r, recording.Path)
			return
		}
	}
	http.NotFound(w, r)
}

func (a *App) mediaInfoFor(sid string) map[string]any {
	srv := a.mediaServer()
	if srv == nil {
		return map[string]any{"active": false}
	}
	call, ok := srv.Call(sid)
	if !ok {
		return map[string]any{"active": false}
	}
	return map[string]any{"active": true, "info": call.MediaInfo()}
}

func dashboardCall(rec *store.Call) map[string]any {
	out := map[string]any{
		"sid":             rec.SID,
		"account_sid":     rec.AccountSID,
		"from":            rec.From,
		"to":              rec.To,
		"direction":       rec.Direction,
		"status":          rec.Status,
		"error":           rec.Error,
		"created_at":      rec.CreatedAt.UTC().Format(time.RFC3339),
		"updated_at":      rec.UpdatedAt.UTC().Format(time.RFC3339),
		"duration":        rec.Duration,
		"record":          rec.Record,
		"url":             rec.URL,
		"twiml":           rec.TwiML,
		"stream_url":      rec.StreamURL,
		"status_callback": rec.StatusCallback,
		"metadata":        rec.Metadata,
	}
	if rec.StartedAt != nil {
		out["started_at"] = rec.StartedAt.UTC().Format(time.RFC3339)
	}
	if rec.AnsweredAt != nil {
		out["answered_at"] = rec.AnsweredAt.UTC().Format(time.RFC3339)
	}
	if rec.EndedAt != nil {
		out["ended_at"] = rec.EndedAt.UTC().Format(time.RFC3339)
	}
	return out
}
