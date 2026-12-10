package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/shivam1608/vani/backend/internal/auth"
	"github.com/shivam1608/vani/backend/internal/config"
	"github.com/shivam1608/vani/backend/internal/jio"
	"github.com/shivam1608/vani/backend/internal/logbuf"
	"github.com/shivam1608/vani/backend/internal/media"
	"github.com/shivam1608/vani/backend/internal/secret"
	"github.com/shivam1608/vani/backend/internal/sipcfg"
	"github.com/shivam1608/vani/backend/internal/sipd"
	"github.com/shivam1608/vani/backend/internal/store"
)

type App struct {
	cfg config.Config
	log *slog.Logger

	store *store.Store
	box   *secret.Box
	auth  *auth.Manager
	sipd  *sipd.Client
	prov  *jio.Provisioner
	logs  *logbuf.Buffer
	mcp   *mcpLayer

	httpClient *http.Client
	started    time.Time

	mediaMu     sync.Mutex
	media       *media.Server
	mediaCancel context.CancelFunc

	configMu     sync.Mutex
	reconcileMu  sync.Mutex
	lastEnvHash  string
	desiredDirty bool
	timers       sync.Map
}

func New(cfg config.Config) (*App, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(cfg.DataDir, 0o700)
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	box, err := secret.Load(cfg.DataDir, cfg.MasterKey)
	if err != nil {
		return nil, fmt.Errorf("load secrets: %w", err)
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "vani.db"), box)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	lastHash, _, _ := st.GetSetting(settingSIPConfigHash)
	buf := logbuf.New(800)
	a := &App{
		cfg:         cfg,
		log:         logger,
		store:       st,
		box:         box,
		auth:        auth.New(st, cfg.SecureCookies),
		sipd:        sipd.New(cfg.SocketPath),
		prov:        jio.New(),
		logs:        buf,
		httpClient:  &http.Client{Timeout: 15 * time.Second},
		started:     time.Now(),
		lastEnvHash: lastHash,
	}
	a.mcp = newMCPLayer(a)
	a.logf("Vani starting; data=%s socket=%s", cfg.DataDir, cfg.SocketPath)
	return a, nil
}

func (a *App) Store() *store.Store           { return a.store }
func (a *App) Auth() *auth.Manager           { return a.auth }
func (a *App) Logs() *logbuf.Buffer          { return a.logs }
func (a *App) Config() config.Config         { return a.cfg }
func (a *App) Provisioner() *jio.Provisioner { return a.prov }
func (a *App) Sipd() *sipd.Client            { return a.sipd }

func (a *App) logf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	a.log.Info(msg)
	if a.logs != nil {
		a.logs.Add("vani", "info", msg)
	}
}

func (a *App) Start(ctx context.Context) error {
	a.auth.Store.CleanupSessions()

	// Reconcile must wait for the SIP daemon socket to appear on first boot.
	go a.supervise(ctx)
	return nil
}

func (a *App) Close() {
	a.stopMedia()
	if a.store != nil {
		_ = a.store.Close()
	}
}

func (a *App) supervise(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		a.reconcile(ctx)
		select {
		case <-ctx.Done():
			a.stopMedia()
			return
		case <-ticker.C:
		}
	}
}

func (a *App) reconcile(ctx context.Context) {
	// The supervisor and dashboard actions can both trigger reconciliation.
	// Serialize it so CONFIG/UP are not sent twice and the engine does not
	// restart underneath a simultaneous request.
	a.reconcileMu.Lock()
	defer a.reconcileMu.Unlock()

	creds, ok, err := a.loadJio()
	if err != nil {
		a.logf("could not load Jio credentials: %v", err)
		return
	}
	if !ok {
		return
	}
	localUser, localPass, err := a.ensureLocalCredentials()
	if err != nil {
		a.logf("could not prepare local SIP credentials: %v", err)
		return
	}
	if err := a.ensureMedia(creds, localUser, localPass); err != nil {
		a.logf("media server: %v", err)
	}

	expose := a.exposeEnabled()
	env, err := sipcfg.BuildEnv(*creds, sipcfg.Settings{
		Expose:        expose,
		LocalPort:     5061,
		LocalUser:     localUser,
		LocalPassword: localPass,
		LocalRealm:    "vani",
		MediaURI:      a.mediaURI(),
	})
	if err != nil {
		a.logf("build SIP config: %v", err)
		return
	}
	env["DEST_TO_MEDIA"] = a.mediaURI()
	env["VANI_ROUTE_URL"] = a.routeURL()
	if a.inboundSoftphoneDirect() {
		env["DEST_TO_LOCAL"] = "softphone"
	}
	hash := envHash(env)

	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	status, statusErr := a.sipd.Status(cctx)
	cancel()
	if statusErr != nil {
		// The daemon is not up yet. Do not spam logs every tick.
		return
	}

	a.configMu.Lock()
	needPush := a.lastEnvHash != hash || !strings.EqualFold(status.Configured, "yes") || a.desiredDirty
	a.configMu.Unlock()

	if needPush {
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := a.sipd.Configure(cctx, env)
		cancel()
		if err != nil {
			a.logf("push SIP config failed: %v", err)
			return
		}
		a.configMu.Lock()
		a.lastEnvHash = hash
		a.desiredDirty = false
		a.configMu.Unlock()
		_ = a.store.SetSetting(settingSIPConfigHash, hash)
		a.logf("pushed SIP configuration to jio-sipd")
	}

	desiredUp := a.desiredUp()
	cctx, cancel = context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if desiredUp {
		if strings.TrimSpace(status.Engine) == "stopped" || status.Engine == "" || status.Desired != "up" {
			resp, err := a.sipd.Up(cctx)
			if err != nil {
				a.logf("SIP UP failed: %v", err)
			} else if !strings.HasPrefix(resp, "already") {
				a.logf("SIP engine start requested: %s", strings.TrimSpace(resp))
			}
		}
	} else if status.Desired != "down" {
		_, _ = a.sipd.Down(cctx)
	}
}

func (a *App) applyConfigNow(ctx context.Context) error {
	a.configMu.Lock()
	a.lastEnvHash = ""
	a.desiredDirty = true
	a.configMu.Unlock()
	a.reconcile(ctx)
	return nil
}

func (a *App) ensureMedia(creds *jio.Credentials, localUser, localPass string) error {
	a.mediaMu.Lock()
	defer a.mediaMu.Unlock()
	if a.media != nil {
		return nil
	}
	mediaCtx, cancel := context.WithCancel(context.Background())
	ttsCacheDir := a.cfg.TTSCacheDir
	if ttsCacheDir == "" {
		ttsCacheDir = filepath.Join(a.cfg.DataDir, "tts-cache")
	}
	srv, err := media.NewServer(media.ServerConfig{
		Listen:        a.cfg.MediaListen,
		SIPAddr:       a.cfg.SIPAddr,
		Advertise:     a.cfg.MediaAdvertise,
		ContactUser:   a.cfg.ContactUser,
		LocalUser:     localUser,
		LocalPassword: localPass,
		LocalRealm:    "vani",
		RTPMin:        a.cfg.RTPMin,
		RTPMax:        a.cfg.RTPMax,
		RecordDir:     filepath.Join(a.cfg.DataDir, "recordings"),
		PiperBin:      a.cfg.PiperBin,
		PiperData:     a.cfg.PiperData,
		TTSModelMan:   a.cfg.TTSModelMan,
		TTSModelWoman: a.cfg.TTSModelWoman,
		TTSCacheDir:   ttsCacheDir,
		Logger:        a.log.With("component", "media"),
	}, a.mediaCallbacks())
	if err != nil {
		cancel()
		return err
	}
	if err := srv.Start(mediaCtx); err != nil {
		cancel()
		return err
	}
	a.media = srv
	a.mediaCancel = cancel
	a.logf("media server started on %s (SIP daemon %s)", a.cfg.MediaListen, a.cfg.SIPAddr)
	return nil
}

func (a *App) stopMedia() {
	a.mediaMu.Lock()
	defer a.mediaMu.Unlock()
	if a.media != nil {
		a.media.Stop()
		a.media = nil
	}
	if a.mediaCancel != nil {
		a.mediaCancel()
		a.mediaCancel = nil
	}
}

func (a *App) restartMedia() {
	a.stopMedia()
	creds, ok, err := a.loadJio()
	if err != nil || !ok {
		return
	}
	localUser, localPass, err := a.ensureLocalCredentials()
	if err != nil {
		return
	}
	time.Sleep(200 * time.Millisecond)
	if err := a.ensureMedia(creds, localUser, localPass); err != nil {
		a.logf("restart media failed: %v", err)
	}
}

func (a *App) mediaURI() string {
	port := "5070"
	if _, p, err := net.SplitHostPort(a.cfg.MediaListen); err == nil && p != "" {
		port = p
	}
	return "sip:" + a.cfg.ContactUser + "@" + a.cfg.MediaAdvertise + ":" + port
}

func (a *App) routeURL() string {
	port := "8080"
	if _, p, err := net.SplitHostPort(a.cfg.Addr); err == nil && p != "" {
		port = p
	}
	return "http://127.0.0.1:" + port + "/api/internal/route"
}

func (a *App) mediaStatus() map[string]any {
	a.mediaMu.Lock()
	defer a.mediaMu.Unlock()
	out := map[string]any{
		"running": a.media != nil,
		"listen":  a.cfg.MediaListen,
	}
	if a.media != nil {
		calls := a.media.Calls()
		active := make([]media.CallSnapshot, 0, len(calls))
		for _, call := range calls {
			active = append(active, call.Snapshot())
		}
		out["active_calls"] = active
	}
	return out
}

func envHash(env map[string]string) string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sortStrings(keys)
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte("="))
		h.Write([]byte(env[k]))
		h.Write([]byte("\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}

func (a *App) localAddresses() []map[string]any {
	var out []map[string]any
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsUnspecified() {
				continue
			}
			family := "ipv4"
			if ip.To4() == nil {
				family = "ipv6"
			}
			out = append(out, map[string]any{
				"name":     iface.Name,
				"family":   family,
				"address":  ip.String(),
				"is_up":    iface.Flags&net.FlagUp != 0,
				"loopback": iface.Flags&net.FlagLoopback != 0,
			})
		}
	}
	return out
}
