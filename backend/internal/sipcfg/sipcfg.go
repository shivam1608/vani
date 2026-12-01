package sipcfg

import (
	"errors"
	"strconv"

	"github.com/shivam1608/vani/backend/internal/jio"
)

// Settings controls how the local SIP listener is exposed.
type Settings struct {
	Expose        bool
	BindAddr      string
	LocalPort     int
	LocalUser     string
	LocalPassword string
	LocalRealm    string
	MediaURI      string
}

func (s Settings) Bind() string {
	if !s.Expose {
		return "127.0.0.1"
	}
	if s.BindAddr == "" {
		return "0.0.0.0"
	}
	return s.BindAddr
}

const defaultContactParams = `;+g.3gpp.icsi-ref="urn%3Aurn-7%3A3gpp-service.ims.icsi.mmtel";+g.3gpp.iari-ref="urn%3Aurn-7%3A3gpp-application.ims.iari.rcs.jio.eucr";+g.gsma.rcs.telephony="none";video;+u.jio.jfv;q=0.5`

// BuildEnv renders the exact environment jio-sipd passes to the engine.
func BuildEnv(creds jio.Credentials, s Settings) (map[string]string, error) {
	if creds.PublicID == "" || creds.Password == "" {
		return nil, errors.New("Jio credentials are incomplete")
	}
	if s.Expose && (s.LocalUser == "" || s.LocalPassword == "") {
		return nil, errors.New("local SIP auth is required when exposing SIP")
	}
	if s.LocalPort == 0 {
		s.LocalPort = 5061
	}
	if s.MediaURI == "" {
		return nil, errors.New("media URI is required")
	}

	env := map[string]string{
		"HOSTNAME_OVERRIDE":         creds.Hostname,
		"UUID":                      creds.UUID,
		"USER_AGENT":                "JUICEJFV-1.3.32",
		"LOCAL_PORT":                strconv.Itoa(s.LocalPort),
		"LOCAL_BIND":                s.Bind(),
		"LOCAL_USER":                s.LocalUser,
		"LOCAL_PASSWORD":            s.LocalPassword,
		"LOCAL_REALM":               s.LocalRealm,
		"PUBLIC_ID":                 creds.PublicID,
		"SIP_AUTH_USER":             creds.AuthUser,
		"SIP_PASSWORD":              creds.Password,
		"SIP_REALM":                 creds.Realm,
		"PROXY_HOST":                creds.ProxyHost,
		"PROXY_PORT":                creds.ProxyPort,
		"DNS_SERVERS":               creds.DNSServers,
		"LOG_LEVEL":                 "4",
		"KEEPALIVE":                 "15",
		"UP_REG_EXPIRES":            "86400",
		"UP_REG_CONTACT_URI_PARAMS": defaultContactParams,
		"DEST_TO_UPSTREAM_TMPL":     "sip:{user}@" + creds.Realm + ";transport=tls",
		"DEST_TO_LOCAL":             s.MediaURI,
	}
	if env["LOCAL_REALM"] == "" {
		env["LOCAL_REALM"] = "vani"
	}
	if creds.ProxyPort == "" {
		env["PROXY_PORT"] = "5068"
	}
	if creds.ProxyHost == "" {
		env["PROXY_HOST"] = "192.168.29.1"
	}
	if creds.DNSServers == "" {
		env["DNS_SERVERS"] = env["PROXY_HOST"]
	}
	return env, nil
}
