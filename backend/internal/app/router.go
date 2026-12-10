package app

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/shivam1608/vani/backend/internal/twilio"
)

func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": Version})
	})
	mux.HandleFunc("POST /api/internal/route", a.handleInternalRoute)
	mux.HandleFunc("GET /api/setup/state", a.handleSetupState)
	mux.HandleFunc("POST /api/setup/admin", a.handleSetupAdmin)
	mux.HandleFunc("POST /api/setup/otp/request", a.requireSetupOrAdmin(a.handleSetupOTPRequest))
	mux.HandleFunc("POST /api/setup/otp/verify", a.requireSetupOrAdmin(a.handleSetupOTPVerify))

	mux.HandleFunc("POST /api/login", a.handleLogin)
	mux.HandleFunc("POST /api/logout", a.handleLogout)
	mux.HandleFunc("GET /api/session", a.handleSession)

	admin := a.auth.RequireAdmin
	mux.HandleFunc("GET /api/overview", admin(a.handleOverview))
	mux.HandleFunc("POST /api/sip/up", admin(a.handleSIPUp))
	mux.HandleFunc("POST /api/sip/down", admin(a.handleSIPDown))
	mux.HandleFunc("POST /api/sip/restart", admin(a.handleSIPRestart))
	mux.HandleFunc("POST /api/sip/reload", admin(a.handleSIPReload))
	mux.HandleFunc("GET /api/sip/logs", admin(a.handleSIPLogs))
	mux.HandleFunc("GET /api/logs/stream", admin(a.handleLogStream))
	mux.HandleFunc("GET /api/network", admin(a.handleNetwork))
	mux.HandleFunc("POST /api/sip/expose", admin(a.handleExpose))
	mux.HandleFunc("GET /api/sip/credentials", admin(a.handleSIPCredentials))
	mux.HandleFunc("POST /api/sip/credentials/rotate", admin(a.handleRotateSIPCredentials))
	mux.HandleFunc("GET /api/settings", admin(a.handleSettings))
	mux.HandleFunc("PUT /api/settings", admin(a.handleUpdateSettings))
	mux.HandleFunc("PUT /api/settings/account", admin(a.handleUpdateAccount))
	mux.HandleFunc("GET /api/routing", admin(a.handleRouting))
	mux.HandleFunc("PUT /api/routing/{direction}/default", admin(a.handleUpdateRoutingDefault))
	mux.HandleFunc("PUT /api/routing/{direction}/bypass", admin(a.handleUpdateRoutingBypass))
	mux.HandleFunc("POST /api/routing/{direction}/rules", admin(a.handleCreateRoutingRule))
	mux.HandleFunc("PUT /api/routing/{direction}/rules/{id}", admin(a.handleUpdateRoutingRule))
	mux.HandleFunc("DELETE /api/routing/{direction}/rules/{id}", admin(a.handleDeleteRoutingRule))
	mux.HandleFunc("POST /api/routing/{direction}/reorder", admin(a.handleReorderRoutingRules))
	mux.HandleFunc("POST /api/routing/test", admin(a.handleTestRouting))
	mux.HandleFunc("GET /api/account", admin(a.handleAccount))
	mux.HandleFunc("GET /api/keys", admin(a.handleListKeys))
	mux.HandleFunc("POST /api/keys", admin(a.handleCreateKey))
	mux.HandleFunc("PUT /api/keys/{sid}", admin(a.handleUpdateKey))
	mux.HandleFunc("DELETE /api/keys/{sid}", admin(a.handleRevokeKey))
	mux.HandleFunc("GET /api/mcp/settings", admin(a.handleMCPState))
	mux.HandleFunc("PUT /api/mcp/settings", admin(a.handleMCPUpdate))
	mux.HandleFunc("GET /api/calls", admin(a.handleListCalls))
	mux.HandleFunc("POST /api/calls", admin(a.handleCreateCall))
	mux.HandleFunc("GET /api/calls/{sid}", admin(a.handleGetCall))
	mux.HandleFunc("POST /api/calls/{sid}/hangup", admin(a.handleHangupCall))
	mux.HandleFunc("GET /api/calls/{sid}/recordings/{rid}", admin(a.handleRecordingFile))
	mux.HandleFunc("POST /api/jio/reauth/request", admin(a.handleSetupOTPRequest))
	mux.HandleFunc("POST /api/jio/reauth/verify", admin(a.handleSetupOTPVerify))
	mux.HandleFunc("POST /api/jio/reset", admin(a.handleResetJio))

	tw := twilio.New(a.auth, a, a.store)
	mux.Handle("/v1/", tw)
	mux.Handle("/2010-04-01/", tw) // backwards-compatible Twilio date path
	mux.Handle("/v1/mcp", a.mcpHTTPHandler())

	mux.Handle("/", a.staticHandler())
	return a.logRequests(mux)
}

func (a *App) staticHandler() http.Handler {
	dir := a.cfg.WebDir
	index := filepath.Join(dir, "index.html")
	if _, err := os.Stat(index); err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/v1/") || strings.HasPrefix(r.URL.Path, "/2010-04-01/") {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			fmt.Fprintln(w, "Vani backend is running. Build the dashboard with `make app` or run the Vite dev server.")
		})
	}
	fs := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/v1/") || strings.HasPrefix(r.URL.Path, "/2010-04-01/") {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/" || r.URL.Path == "" {
			http.ServeFile(w, r, index)
			return
		}
		path := filepath.Join(dir, filepath.Clean(r.URL.Path))
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			fs.ServeHTTP(w, r)
			return
		}
		http.ServeFile(w, r, index)
	})
}

func (a *App) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/v1/") || strings.HasPrefix(r.URL.Path, "/2010-04-01/") {
			defer func() {
				if rec := recover(); rec != nil {
					log.Printf("panic serving %s %s: %v", r.Method, r.URL.Path, rec)
				}
			}()
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{
		"error":   message,
		"message": message,
	})
}

func readJSON(r *http.Request, target any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	return decoder.Decode(target)
}
