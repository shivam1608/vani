package app

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/shivam1608/vani/backend/internal/jio"
	"github.com/shivam1608/vani/backend/internal/secret"
	"github.com/shivam1608/vani/backend/internal/store"
)

const (
	settingJioCredentials    = "jio.credentials"
	settingJioRouter         = "jio.router_ip"
	settingJioHostname       = "jio.hostname"
	settingJioNWKIntf        = "jio.nwk_intf"
	settingDesiredUp         = "sip.desired_up"
	settingExpose            = "sip.expose"
	settingLocalUser         = "sip.local_user"
	settingLocalPassword     = "sip.local_password"
	settingInboundURL        = "inbound.twiml_url"
	settingInboundStream     = "inbound.stream_url"
	settingInboundSoftphone  = "routing.inbound.softphone"
	settingOutboundURL       = "outbound.twiml_url"
	settingOutboundStreamURL = "outbound.stream_url"
	settingPublicBaseURL     = "runtime.public_base_url"
	settingSetupComplete     = "system.setup_complete"
	settingAccountSID        = "twilio.account_sid"
	settingSIPConfigHash     = "system.sip_config_hash"
	settingMCPEnabled        = "mcp.enabled"
	settingMCPTools          = "mcp.enabled_tools"
)

func (a *App) loadJio() (*jio.Credentials, bool, error) {
	raw, ok, err := a.store.GetSecretSetting(settingJioCredentials)
	if err != nil || !ok {
		return nil, false, err
	}
	var creds jio.Credentials
	if err := json.Unmarshal([]byte(raw), &creds); err != nil {
		return nil, false, err
	}
	if creds.PublicID == "" || creds.Password == "" {
		return nil, false, nil
	}
	return &creds, true, nil
}

func (a *App) saveJio(creds *jio.Credentials) error {
	raw, err := json.Marshal(creds)
	if err != nil {
		return err
	}
	if err := a.store.SetSecretSetting(settingJioCredentials, string(raw)); err != nil {
		return err
	}
	for key, value := range map[string]string{
		settingJioRouter:   creds.ProxyHost,
		settingJioHostname: creds.Hostname,
		settingJioNWKIntf:  creds.NWKIntf,
	} {
		if value != "" {
			if err := a.store.SetSetting(key, value); err != nil {
				return err
			}
		}
	}
	return a.store.SetSetting(settingSetupComplete, "1")
}

func (a *App) jioRouterSetting() string {
	v, _, _ := a.store.GetSetting(settingJioRouter)
	return v
}

func (a *App) jioHostnameSetting() string {
	v, _, _ := a.store.GetSetting(settingJioHostname)
	if v == "" {
		return "JioVani"
	}
	return v
}

func (a *App) jioNWKIntfSetting() string {
	v, _, _ := a.store.GetSetting(settingJioNWKIntf)
	if v == "" {
		return "wifi"
	}
	return v
}

func (a *App) ensureLocalCredentials() (string, string, error) {
	user, ok, err := a.store.GetSetting(settingLocalUser)
	if err != nil {
		return "", "", err
	}
	if !ok || user == "" {
		user = "vani"
		if err := a.store.SetSetting(settingLocalUser, user); err != nil {
			return "", "", err
		}
	}
	pass, ok, err := a.store.GetSecretSetting(settingLocalPassword)
	if err != nil {
		return "", "", err
	}
	if !ok || pass == "" {
		pass = secret.RandomHex(24)
		if err := a.store.SetSecretSetting(settingLocalPassword, pass); err != nil {
			return "", "", err
		}
	}
	return user, pass, nil
}

func (a *App) revealLocalCredentials() (user, pass string, err error) {
	return a.ensureLocalCredentials()
}

func (a *App) rotateLocalCredentials() (string, string, error) {
	user, _, err := a.ensureLocalCredentials()
	if err != nil {
		return "", "", err
	}
	pass := secret.RandomHex(24)
	if err := a.store.SetSecretSetting(settingLocalPassword, pass); err != nil {
		return "", "", err
	}
	return user, pass, nil
}

func (a *App) exposeEnabled() bool {
	v, ok, err := a.store.GetSetting(settingExpose)
	return err == nil && ok && v == "1"
}

func (a *App) setExpose(enabled bool) error {
	v := "0"
	if enabled {
		v = "1"
	}
	return a.store.SetSetting(settingExpose, v)
}

func (a *App) desiredUp() bool {
	v, ok, err := a.store.GetSetting(settingDesiredUp)
	if err != nil || !ok {
		return true
	}
	return v != "0"
}

func (a *App) setDesiredUp(up bool) error {
	v := "0"
	if up {
		v = "1"
	}
	return a.store.SetSetting(settingDesiredUp, v)
}

func (a *App) setupComplete() bool {
	v, ok, err := a.store.GetSetting(settingSetupComplete)
	return err == nil && ok && v == "1"
}

func (a *App) inboundURL() string {
	v, _, _ := a.store.GetSetting(settingInboundURL)
	return strings.TrimSpace(v)
}

func (a *App) inboundStreamURL() string {
	v, _, _ := a.store.GetSetting(settingInboundStream)
	return strings.TrimSpace(v)
}

func (a *App) outboundURL() string {
	v, _, _ := a.store.GetSetting(settingOutboundURL)
	return strings.TrimSpace(v)
}

func (a *App) outboundStreamURL() string {
	v, _, _ := a.store.GetSetting(settingOutboundStreamURL)
	return strings.TrimSpace(v)
}

func (a *App) publicBaseURLOverride() string {
	v, _, _ := a.store.GetSetting(settingPublicBaseURL)
	return strings.TrimRight(strings.TrimSpace(v), "/")
}

func (a *App) publicBaseURL() string {
	if v := a.publicBaseURLOverride(); v != "" {
		return v
	}
	return strings.TrimRight(strings.TrimSpace(a.cfg.PublicBaseURL), "/")
}

func (a *App) setPublicBaseURL(value string) error {
	return a.store.SetSetting(settingPublicBaseURL, strings.TrimRight(strings.TrimSpace(value), "/"))
}

func (a *App) setBridgeSettings(inboundURL, inboundStream, outboundURL, outboundStream string) error {
	for key, value := range map[string]string{
		settingInboundURL:        strings.TrimSpace(inboundURL),
		settingInboundStream:     strings.TrimSpace(inboundStream),
		settingInboundSoftphone:  "",
		settingOutboundURL:       strings.TrimSpace(outboundURL),
		settingOutboundStreamURL: strings.TrimSpace(outboundStream),
	} {
		if err := a.store.SetSetting(key, value); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) ensureAccount() (*store.Account, error) {
	account, err := a.store.FirstAccount()
	if err == nil {
		return account, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	account, _, err = a.store.CreateAccount("Vani")
	if err != nil {
		return nil, err
	}
	_ = a.store.SetSetting(settingAccountSID, account.SID)
	return account, nil
}

func (a *App) accountSID() string {
	if v, ok, _ := a.store.GetSetting(settingAccountSID); ok && v != "" {
		return v
	}
	if account, err := a.store.FirstAccount(); err == nil {
		return account.SID
	}
	return ""
}
