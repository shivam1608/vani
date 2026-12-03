package app

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/shivam1608/vani/backend/internal/secret"
	"github.com/shivam1608/vani/backend/internal/sipd"
	"github.com/shivam1608/vani/backend/internal/store"
)

const Version = "0.1.0"

func (a *App) adminExists() bool {
	n, err := a.store.AdminCount()
	return err == nil && n > 0
}

func (a *App) handleSetupState(w http.ResponseWriter, r *http.Request) {
	initialized := a.adminExists()
	configured := a.setupComplete()
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	status, err := a.sipd.Status(ctx)
	cancel()
	online := err == nil
	registration := status.Registration
	if !online {
		registration = "offline"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"initialized":    initialized,
		"setup_complete": configured,
		"jio_configured": configured,
		"expose":         a.exposeEnabled(),
		"expose_ready":   configured,
		"registration":   registration,
		"daemon_online":  online,
		"engine":         status.Engine,
	})
}

func (a *App) setupTokenOK(r *http.Request) bool {
	if a.cfg.SetupToken == "" {
		return true
	}
	return r.Header.Get("X-Setup-Token") == a.cfg.SetupToken
}

func (a *App) requireSetupOrAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := a.auth.CurrentAdmin(r); err == nil {
			next(w, r)
			return
		}
		// No session: only permit a token-authenticated request during first-run
		// setup, before an admin account exists.
		if !a.adminExists() && a.setupTokenOK(r) && a.cfg.SetupToken != "" {
			next(w, r)
			return
		}
		writeError(w, http.StatusUnauthorized, "Sign in to continue setup")
	}
}

func (a *App) handleSetupAdmin(w http.ResponseWriter, r *http.Request) {
	if a.adminExists() {
		writeError(w, http.StatusConflict, "This Vani instance already has an admin account")
		return
	}
	if !a.setupTokenOK(r) {
		writeError(w, http.StatusForbidden, "Invalid setup token")
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	username := strings.TrimSpace(body.Username)
	if username == "" {
		username = "admin"
	}
	if len(body.Password) < 8 {
		writeError(w, http.StatusBadRequest, "Password must be at least 8 characters")
		return
	}
	hash, err := secret.HashPassword(body.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not hash password")
		return
	}
	admin, err := a.store.CreateAdmin(username, hash)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not create admin")
		return
	}
	token, expires, err := a.auth.CreateSession(admin)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not create session")
		return
	}
	a.auth.SetSessionCookie(w, token, expires)

	account, accountToken, err := a.ensureAccountWithToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not create the Twilio account")
		return
	}
	if _, _, err := a.ensureLocalCredentials(); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not generate local SIP credentials")
		return
	}
	_ = a.store.SetSetting(settingDesiredUp, "1")
	a.logf("admin account created: %s", username)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"username":     username,
		"account_sid":  account.SID,
		"auth_token":   accountToken,
		"friendly_name": account.FriendlyName,
	})
}

func (a *App) ensureAccountWithToken() (*store.Account, string, error) {
	// The token is decrypted so first-run setup can show the credentials.
	account, err := a.ensureAccount()
	if err != nil {
		return nil, "", err
	}
	token, err := a.store.AuthToken(account)
	if err != nil {
		return nil, "", err
	}
	return account, token, nil
}

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	admin, err := a.store.GetAdminByUsername(strings.TrimSpace(body.Username))
	if err != nil || !secret.VerifyPassword(admin.PasswordHash, body.Password) {
		time.Sleep(300 * time.Millisecond)
		writeError(w, http.StatusUnauthorized, "Invalid username or password")
		return
	}
	token, expires, err := a.auth.CreateSession(admin)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not create session")
		return
	}
	a.auth.SetSessionCookie(w, token, expires)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": admin.Username})
}

func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	a.auth.Logout(r)
	a.auth.ClearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleSession(w http.ResponseWriter, r *http.Request) {
	admin, err := a.auth.CurrentAdmin(r)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": false,
			"initialized":   a.adminExists(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated":  true,
		"username":       admin.Username,
		"initialized":    true,
		"setup_complete": a.setupComplete(),
	})
}

func (a *App) handleSetupOTPRequest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RouterIP string `json:"router_ip"`
		Hostname string `json:"hostname"`
		NWKIntf  string `json:"nwk_intf"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	router := strings.TrimSpace(body.RouterIP)
	if router == "" {
		router = a.jioRouterSetting()
	}
	if router == "" {
		router = "192.168.29.1"
	}
	hostname := strings.TrimSpace(body.Hostname)
	if hostname == "" {
		hostname = a.jioHostnameSetting()
	}
	intf := strings.TrimSpace(body.NWKIntf)
	if intf == "" {
		intf = a.jioNWKIntfSetting()
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	sessionID, err := a.prov.RequestOTP(ctx, router, hostname, intf)
	if err != nil {
		a.logf("Jio OTP request failed for router=%s hostname=%s: %v", router, hostname, err)
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	a.logf("Jio OTP requested for router=%s hostname=%s", router, hostname)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"session_id": sessionID,
		"router_ip":  router,
		"hostname":   hostname,
		"message":    "OTP sent to the Jio mobile number registered with the router",
	})
}

func (a *App) handleSetupOTPVerify(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionID string `json:"session_id"`
		OTP       string `json:"otp"`
	}
	if err := readJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	creds, err := a.prov.VerifyOTP(ctx, body.SessionID, body.OTP)
	if err != nil {
		a.logf("Jio OTP verification failed: %v", err)
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if err := a.saveJio(creds); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not store Jio credentials")
		return
	}
	if _, _, err := a.ensureLocalCredentials(); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not prepare local SIP credentials")
		return
	}
	_ = a.store.SetSetting(settingDesiredUp, "1")
	a.logf("Jio credentials provisioned for %s (router %s)", creds.PublicID, creds.ProxyHost)

	// Start media and push config asynchronously. A failure here is
	// non-fatal: the credentials are stored and the supervisor retries.
	go a.reconcile(context.Background())

	status := a.statusOrOffline(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"public_id":    creds.PublicID,
		"realm":        creds.Realm,
		"proxy_host":   creds.ProxyHost,
		"hostname":     creds.Hostname,
		"registration": status.Registration,
		"engine":       status.Engine,
	})
}

func (a *App) statusOrOffline(ctx context.Context) sipd.Status {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	status, err := a.sipd.Status(cctx)
	if err != nil {
		return sipd.Status{Online: false, Registration: "offline"}
	}
	return status
}

func (a *App) handleResetJio(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Confirm string `json:"confirm"`
	}
	if err := readJSON(r, &body); err != nil || body.Confirm != "RESET" {
		writeError(w, http.StatusBadRequest, "Send {\"confirm\":\"RESET\"} to confirm")
		return
	}
	_ = a.store.DeleteSetting(settingJioCredentials)
	_ = a.store.DeleteSetting(settingSetupComplete)
	_ = a.store.SetSetting(settingDesiredUp, "0")
	_ = a.setExpose(false)
	a.stopMedia()
	cctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	_ = a.sipd.ClearConfig(cctx)
	cancel()
	a.configMu.Lock()
	a.lastEnvHash = ""
	a.configMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
