package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/shivam1608/vani/backend/internal/secret"
	"github.com/shivam1608/vani/backend/internal/store"
)

const (
	sessionCookie = "vani_session"
	sessionTTL    = 7 * 24 * time.Hour
)

type Manager struct {
	Store         *store.Store
	SecureCookies bool
}

func New(st *store.Store, secureCookies bool) *Manager {
	return &Manager{Store: st, SecureCookies: secureCookies}
}

func (m *Manager) CreateSession(admin *store.Admin) (string, time.Time, error) {
	token := secret.RandomToken(32)
	expires := time.Now().Add(sessionTTL)
	if err := m.Store.CreateSession(token, admin.ID, expires); err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

func (m *Manager) SetSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   m.SecureCookies,
		SameSite: http.SameSiteLaxMode,
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
	})
}

func (m *Manager) ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   m.SecureCookies,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func (m *Manager) CurrentAdmin(r *http.Request) (*store.Admin, error) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || cookie.Value == "" {
		return nil, errors.New("not signed in")
	}
	return m.Store.GetSession(cookie.Value)
}

func (m *Manager) Logout(r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil && cookie.Value != "" {
		_ = m.Store.DeleteSession(cookie.Value)
	}
}

type ctxKey int

const accountKey ctxKey = iota

// AuthenticateAPI implements Twilio-style Basic auth. The username is either
// the account SID (AC...) with its auth token, or an API key SID (SK...) with
// its secret.
func (m *Manager) AuthenticateAPI(r *http.Request) (*store.Account, error) {
	username, password, ok := r.BasicAuth()
	if !ok {
		return nil, errors.New("missing basic auth")
	}
	username = strings.TrimSpace(username)

	switch {
	case strings.HasPrefix(username, "AC"):
		account, err := m.Store.AccountBySID(username)
		if err != nil {
			return nil, errors.New("invalid credentials")
		}
		if !constantTimeEqual(account.AuthTokenHash, secret.HashSecret(password)) {
			return nil, errors.New("invalid credentials")
		}
		return account, nil

	case strings.HasPrefix(username, "SK"):
		key, err := m.Store.FindAPIKey(username)
		if err != nil || key.RevokedAt != nil {
			return nil, errors.New("invalid credentials")
		}
		if !key.HasScope("api") {
			return nil, errors.New("key has no api scope")
		}
		if !constantTimeEqual(key.SecretHash, secret.HashSecret(password)) {
			return nil, errors.New("invalid credentials")
		}
		account, err := m.Store.AccountBySID(key.AccountSID)
		if err != nil {
			return nil, errors.New("invalid credentials")
		}
		m.Store.TouchAPIKey(key.SID)
		return account, nil
	}
	return nil, errors.New("invalid credentials")
}

func constantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := 0; i < len(a); i++ {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

func WithAccount(ctx context.Context, account *store.Account) context.Context {
	return context.WithValue(ctx, accountKey, account)
}

func AccountFrom(ctx context.Context) (*store.Account, bool) {
	account, ok := ctx.Value(accountKey).(*store.Account)
	return account, ok
}

func (m *Manager) RequireAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account, err := m.AuthenticateAPI(r)
		if err != nil {
			w.Header().Set("WWW-Authenticate", `Basic realm="Vani"`)
			writeJSONError(w, http.StatusUnauthorized, 20003, "Authenticate")
			return
		}
		next.ServeHTTP(w, r.WithContext(WithAccount(r.Context(), account)))
	})
}

func (m *Manager) RequireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		admin, err := m.CurrentAdmin(r)
		if err != nil {
			writeJSONError(w, http.StatusUnauthorized, 20003, "Not signed in")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !sameOrigin(r) {
				writeJSONError(w, http.StatusForbidden, 20004, "Cross-origin request rejected")
				return
			}
		}
		_ = admin
		next(w, r)
	}
}

func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true // non-browser clients
	}
	host := r.Host
	if host == "" {
		return false
	}
	trimmed := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(origin, "https://"), "http://"), "/")
	return strings.EqualFold(trimmed, host)
}

func writeJSONError(w http.ResponseWriter, status, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`{"code":` + itoa(code) + `,"message":"` + jsonEscape(message) + `"}`))
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

func jsonEscape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}
