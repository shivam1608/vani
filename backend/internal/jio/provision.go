package jio

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultHostname = "JioVani"
	defaultNWKIntf  = "wifi"
	sessionTTL      = 10 * time.Minute
	maxBody         = 2 << 20
)

var (
	hostPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)
	hostnamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	intfPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,31}$`)
)

type Credentials struct {
	PublicID   string `json:"public_id"`
	AuthUser   string `json:"auth_user"`
	Password   string `json:"password"`
	Realm      string `json:"realm"`
	ProxyHost  string `json:"proxy_host"`
	ProxyPort  string `json:"proxy_port"`
	DNSServers string `json:"dns_servers"`
	Hostname   string `json:"hostname"`
	UUID       string `json:"uuid"`
	NWKIntf    string `json:"nwk_intf"`
}

type session struct {
	ID       string
	RouterIP string
	Hostname string
	NWKIntf  string
	MAC      string
	Created  time.Time
	client   *routerClient
}

type Provisioner struct {
	mu       sync.Mutex
	sessions map[string]*session
}

func New() *Provisioner {
	return &Provisioner{sessions: make(map[string]*session)}
}

func NormalizeRouter(raw string) (string, error) {
	host := strings.TrimSpace(raw)
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimPrefix(host, "http://")
	host = strings.TrimSuffix(host, "/")
	if i := strings.IndexAny(host, "/?#"); i >= 0 {
		host = host[:i]
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = strings.Trim(h, "[]")
	}
	if host == "" {
		return "", errors.New("router address is required")
	}
	if net.ParseIP(host) == nil && !hostPattern.MatchString(host) {
		return "", errors.New("invalid router address")
	}
	return host, nil
}

func normalizeHostname(raw string) (string, error) {
	host := strings.TrimSpace(raw)
	if host == "" {
		host = defaultHostname
	}
	if !hostnamePattern.MatchString(host) {
		return "", errors.New("hostname must be 1-64 characters: letters, numbers, dot, dash, underscore")
	}
	return host, nil
}

func normalizeIntf(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		value = defaultNWKIntf
	}
	if !intfPattern.MatchString(value) {
		return "", errors.New("invalid network interface name")
	}
	return value, nil
}

func macFromHostname(hostname string) string {
	var hval uint32
	for _, b := range []byte(hostname) {
		hval = hval*33 + uint32(b)
	}
	hex := fmt.Sprintf("%08X", hval)
	rev := strings.ToLower(string(hex[6]) + string(hex[7]) + string(hex[4]) + string(hex[5]) +
		string(hex[2]) + string(hex[3]) + string(hex[0]) + string(hex[1]))
	return "00:00:" + rev[0:2] + ":" + rev[2:4] + ":" + rev[4:6] + ":" + rev[6:8]
}

func uuidFromMAC(mac string) string {
	clean := strings.ToUpper(strings.ReplaceAll(mac, ":", ""))
	return "00000000-0000-1000-8000-" + clean
}

// routerClient is a deliberately small HTTP/1.1 client. The Jio ONT emits a
// malformed X-Amn header (a bare CR in the header block), which net/http
// rejects outright. The original C++ provisioner read this endpoint with raw
// OpenSSL, so we do the same: only the status line, Set-Cookie and body are
// meaningful, and every other header line is allowed to be malformed.
type routerClient struct {
	host    string
	cookies map[string]string
}

func newRouterClient(host string) *routerClient {
	return &routerClient{host: host, cookies: make(map[string]string)}
}

func (c *routerClient) get(ctx context.Context, query string) ([]byte, int, error) {
	deadline := time.Now().Add(25 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}

	dialer := &net.Dialer{Timeout: 10 * time.Second}
	rawConn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(c.host, "8443"))
	if err != nil {
		return nil, 0, err
	}
	defer rawConn.Close()

	conn := tls.Client(rawConn, &tls.Config{InsecureSkipVerify: true}) // Jio ONT uses a self-signed cert
	defer conn.Close()
	_ = conn.SetDeadline(deadline)
	if err := conn.HandshakeContext(ctx); err != nil {
		return nil, 0, err
	}

	var req strings.Builder
	req.WriteString("GET /")
	if query != "" {
		req.WriteString("?")
		req.WriteString(query)
	}
	req.WriteString(" HTTP/1.1\r\nHost: ")
	req.WriteString(c.host)
	req.WriteString("\r\nUser-Agent: JSEAndrd-1.0\r\nAccept: */*\r\nConnection: close\r\n")
	if len(c.cookies) > 0 {
		pairs := make([]string, 0, len(c.cookies))
		for name, value := range c.cookies {
			pairs = append(pairs, name+"="+value)
		}
		sort.Strings(pairs)
		req.WriteString("Cookie: ")
		req.WriteString(strings.Join(pairs, "; "))
		req.WriteString("\r\n")
	}
	req.WriteString("\r\n")
	if _, err := io.WriteString(conn, req.String()); err != nil {
		return nil, 0, err
	}

	var raw []byte
	buf := make([]byte, 4096)
	headerEnd := -1
	contentLength := -1
	for {
		n, readErr := conn.Read(buf)
		if n > 0 {
			raw = append(raw, buf[:n]...)
			raw = trimResponsePrefix(raw)
			if len(raw) > maxBody+64*1024 {
				return nil, 0, errors.New("Jio router response too large")
			}
			if headerEnd < 0 {
				if idx := findHeaderEnd(raw); idx >= 0 {
					headerEnd = idx
					contentLength = parseContentLength(raw[:idx])
				}
			}
			if headerEnd >= 0 && contentLength >= 0 && len(raw) >= headerEnd+contentLength {
				raw = raw[:headerEnd+contentLength]
				break
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			if ne, ok := readErr.(net.Error); ok && ne.Timeout() && len(raw) > 0 {
				break
			}
			if len(raw) == 0 {
				return nil, 0, readErr
			}
			break
		}
	}
	if len(raw) == 0 {
		return nil, 0, errors.New("empty response from Jio router")
	}
	if headerEnd < 0 {
		headerEnd = findHeaderEnd(raw)
	}
	if headerEnd < 0 || headerEnd > len(raw) {
		return nil, 0, errors.New("malformed HTTP response from Jio router")
	}

	header := raw[:headerEnd]
	status := parseStatus(header)
	// Capture cookies even if the status line is malformed; some Jio firmware
	// responses are malformed but still carry a valid session cookie.
	c.parseCookies(header)

	body := raw[headerEnd:]
	if len(body) > maxBody {
		body = body[:maxBody]
	}
	return body, status, nil
}

// trimResponsePrefix removes leading CR/LF noise and, if needed, junk before
// the HTTP status line. Some Jio firmware responses start with a stray CRLF
// before "HTTP/1.1".
func trimResponsePrefix(raw []byte) []byte {
	trimmed := bytes.TrimLeft(raw, "\r\n \t")
	if bytes.HasPrefix(trimmed, []byte("HTTP/")) {
		return trimmed
	}
	if idx := bytes.Index(trimmed, []byte("HTTP/")); idx > 0 && idx <= 32 {
		return trimmed[idx:]
	}
	return trimmed
}

// findHeaderEnd returns the offset just past the end of the HTTP header
// block. The Jio ONT is not always RFC-strict about line endings.
func findHeaderEnd(raw []byte) int {
	if idx := bytes.Index(raw, []byte("\r\n\r\n")); idx >= 0 {
		return idx + 4
	}
	if idx := bytes.Index(raw, []byte("\n\n")); idx >= 0 {
		return idx + 2
	}
	if idx := bytes.Index(raw, []byte("\r\r")); idx >= 0 {
		return idx + 2
	}
	return -1
}

func parseStatus(header []byte) int {
	line := header
	if idx := bytes.IndexAny(line, "\r\n"); idx >= 0 {
		line = line[:idx]
	}
	fields := strings.Fields(string(line))
	if len(fields) < 2 || !strings.HasPrefix(fields[0], "HTTP/") {
		return 0
	}
	code, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0
	}
	return code
}

func headerLines(header []byte) []string {
	text := strings.ReplaceAll(string(header), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.Split(text, "\n")
}

func parseContentLength(header []byte) int {
	for _, line := range headerLines(header) {
		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		if !strings.HasPrefix(lower, "content-length:") {
			continue
		}
		value := strings.TrimSpace(trimmed[len("content-length:"):])
		if n, err := strconv.Atoi(value); err == nil && n >= 0 {
			return n
		}
	}
	return -1
}

func (c *routerClient) parseCookies(header []byte) {
	for _, line := range headerLines(header) {
		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		if !strings.HasPrefix(lower, "set-cookie:") {
			continue
		}
		value := strings.TrimSpace(trimmed[len("set-cookie:"):])
		if idx := strings.Index(value, ";"); idx >= 0 {
			value = value[:idx]
		}
		name, val, ok := strings.Cut(value, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		val = strings.TrimSpace(val)
		if name != "" {
			c.cookies[name] = val
		}
	}
}

// RequestOTP asks the Jio router to send an OTP to the registered mobile.
// The returned session ID is used for VerifyOTP.
func (p *Provisioner) RequestOTP(ctx context.Context, routerIP, hostname, nwkIntf string) (string, error) {
	router, err := NormalizeRouter(routerIP)
	if err != nil {
		return "", err
	}
	host, err := normalizeHostname(hostname)
	if err != nil {
		return "", err
	}
	intf, err := normalizeIntf(nwkIntf)
	if err != nil {
		return "", err
	}

	client := newRouterClient(router)

	mac := macFromHostname(host)
	query := addQuery(host, mac, intf, true)
	body, status, err := client.get(ctx, query)
	if err != nil {
		return "", fmt.Errorf("could not reach Jio router at %s:8443: %w", router, err)
	}
	if status != 200 {
		return "", fmt.Errorf("Jio router returned HTTP %d while requesting the OTP", status)
	}
	_ = body // the add response has no useful payload

	id := fmt.Sprintf("%d-%d", time.Now().UnixNano(), len(p.sessions))
	sess := &session{
		ID:       id,
		RouterIP: router,
		Hostname: host,
		NWKIntf:  intf,
		MAC:      mac,
		Created:  time.Now(),
		client:   client,
	}

	p.mu.Lock()
	p.cleanupLocked()
	p.sessions[id] = sess
	p.mu.Unlock()
	return id, nil
}

// VerifyOTP submits the OTP, fetches the SIP credentials and deletes the session.
func (p *Provisioner) VerifyOTP(ctx context.Context, sessionID, otp string) (*Credentials, error) {
	otp = strings.TrimSpace(otp)
	if otp == "" {
		return nil, errors.New("OTP is required")
	}
	if len(otp) > 16 {
		return nil, errors.New("OTP is too long")
	}

	p.mu.Lock()
	sess, ok := p.sessions[sessionID]
	if ok && time.Since(sess.Created) > sessionTTL {
		delete(p.sessions, sessionID)
		ok = false
	}
	p.mu.Unlock()
	if !ok {
		return nil, errors.New("OTP session expired; request a new OTP")
	}

	// Some Jio firmware returns a malformed status line on the successful OTP
	// response. Do not trust the OTP status alone: fetch the configuration and
	// decide from that result. A verified session may also still expose the
	// configuration after a duplicate OTP submission returns 403.
	_, otpStatus, err := sess.client.get(ctx, "OTP="+url.QueryEscape(otp))
	if err != nil {
		return nil, fmt.Errorf("OTP verification failed: %w", err)
	}

	body, status, err := sess.client.get(ctx, addQuery(sess.Hostname, sess.MAC, sess.NWKIntf, false))
	if err != nil {
		return nil, fmt.Errorf("could not fetch SIP configuration: %w", err)
	}

	// The configuration XML is the source of truth. Some firmware responses
	// have a malformed/odd status line even when the payload is valid, so parse
	// the body before rejecting based on status.
	parms := parseParms(body)
	publicID := parms["public_user_identity"]
	username := parms["username"]
	password := parms["userpwd"]
	realm := parms["realm"]
	if password == "" || publicID == "" {
		if otpStatus != 200 || status != 200 {
			return nil, fmt.Errorf("Jio router rejected the OTP (OTP HTTP %d, config HTTP %d)", otpStatus, status)
		}
		return nil, errors.New("could not parse SIP credentials from the Jio response")
	}
	if username == "" {
		username = publicID
	}
	if realm == "" {
		realm = "br.wln.ims.jio.com"
	}

	p.mu.Lock()
	delete(p.sessions, sessionID)
	p.mu.Unlock()

	return &Credentials{
		PublicID:   publicID,
		AuthUser:   username,
		Password:   password,
		Realm:      realm,
		ProxyHost:  sess.RouterIP,
		ProxyPort:  "5068",
		DNSServers: sess.RouterIP,
		Hostname:   sess.Hostname,
		UUID:       uuidFromMAC(sess.MAC),
		NWKIntf:    sess.NWKIntf,
	}, nil
}

func (p *Provisioner) cleanupLocked() {
	for id, sess := range p.sessions {
		if time.Since(sess.Created) > sessionTTL {
			delete(p.sessions, id)
		}
	}
}

func addQuery(hostname, mac, nwkIntf string, withOp bool) string {
	type kv struct{ k, v string }
	values := []kv{
		{"terminal_sw_version", "RCSAndrd"},
		{"terminal_vendor", hostname},
		{"terminal_model", hostname},
		{"SMS_port", "0"},
		{"act_type", "volatile"},
		{"IMSI", ""},
		{"msisdn", ""},
		{"IMEI", ""},
		{"vers", "0"},
		{"token", ""},
		{"rcs_state", "0"},
		{"rcs_version", "5.1B"},
		{"rcs_profile", "joyn_blackbird"},
		{"client_vendor", "JUIC"},
		{"default_sms_app", "2"},
		{"default_vvm_app", "0"},
		{"device_type", "vvm"},
		{"client_version", "JSEAndrd-1.0"},
		{"mac_address", mac},
		{"alias", hostname},
		{"nwk_intf", nwkIntf},
	}
	if withOp {
		values = append(values, kv{"op_type", "add"})
	}

	var b strings.Builder
	for i, item := range values {
		if i > 0 {
			b.WriteByte('&')
		}
		value := url.QueryEscape(item.v)
		if item.k == "mac_address" {
			// Match the Jio Android client's raw colon form exactly.
			value = strings.ReplaceAll(value, "%3A", ":")
		}
		b.WriteString(url.QueryEscape(item.k))
		b.WriteByte('=')
		b.WriteString(value)
	}
	return b.String()
}

// parseParms extracts Jio's <parm name="..." value="..."/> payload. It uses a
// tokenizer first and falls back to a string scan for malformed responses.
func parseParms(body []byte) map[string]string {
	out := make(map[string]string)

	decoder := xml.NewDecoder(strings.NewReader(string(body)))
	for {
		tok, err := decoder.Token()
		if err != nil {
			break
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		var name, value string
		for _, attr := range start.Attr {
			switch strings.ToLower(attr.Name.Local) {
			case "name":
				name = attr.Value
			case "value":
				value = attr.Value
			}
		}
		if name != "" {
			out[name] = value
		}
	}

	for _, key := range []string{"realm", "username", "userpwd", "public_user_identity"} {
		if out[key] != "" {
			continue
		}
		if value := findValue(string(body), key); value != "" {
			out[key] = value
		}
	}
	return out
}

func findValue(body, key string) string {
	for _, quote := range []string{`"`, `'`} {
		needle := "name=" + quote + key + quote
		pos := strings.Index(body, needle)
		if pos < 0 {
			continue
		}
		rest := body[pos+len(needle):]
		for _, vq := range []string{`"`, `'`} {
			vpos := strings.Index(rest, "value="+vq)
			if vpos < 0 {
				continue
			}
			start := vpos + len("value=") + 1
			end := strings.IndexByte(rest[start:], vq[0])
			if end < 0 {
				continue
			}
			return rest[start : start+end]
		}
	}
	return ""
}
