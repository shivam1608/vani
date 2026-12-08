package app

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shivam1608/vani/backend/internal/secret"
	"github.com/shivam1608/vani/backend/internal/store"
)

func testApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	box, err := secret.Load(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "vani.db"), box)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &App{store: st}
}

func TestMatchRouteValue(t *testing.T) {
	cases := []struct {
		mode    string
		pattern string
		value   string
		want    bool
	}{
		{"any", "", "+919876543210", true},
		{"exact", "+91 98765 43210", "+919876543210", true},
		{"prefix", "+9198", "+919876543210", true},
		{"prefix", "+9199", "+919876543210", false},
		{"regex", `^\+9198\d+$`, "+919876543210", true},
		{"regex", `^\+9199\d+$`, "+919876543210", false},
		{"exact", "sip:+919876543210@jio.test", "+919876543210", true},
	}
	for _, tc := range cases {
		if got := matchRouteValue(tc.mode, tc.pattern, tc.value); got != tc.want {
			t.Errorf("matchRouteValue(%q, %q, %q) = %v, want %v",
				tc.mode, tc.pattern, tc.value, got, tc.want)
		}
	}
}

func TestRoutingBypassDefaultsTrue(t *testing.T) {
	a := testApp(t)
	if !a.routingBypass(routingInbound) || !a.routingBypass(routingOutbound) {
		t.Fatal("routing should be bypassed by default")
	}
}

func TestSelectRouteFirstMatch(t *testing.T) {
	a := testApp(t)
	if err := a.setRoutingBypass(routingOutbound, false); err != nil {
		t.Fatal(err)
	}
	first := &store.Route{
		Direction: routingOutbound,
		Name:      "India",
		Enabled:   true,
		ToMode:    "prefix",
		MatchTo:   "+9198",
		Action:    "stream",
		StreamURL: "wss://example.test/a",
	}
	second := &store.Route{
		Direction: routingOutbound,
		Name:      "Fallback match",
		Enabled:   true,
		Action:    "fallback",
	}
	if err := a.store.CreateRoute(first); err != nil {
		t.Fatal(err)
	}
	if err := a.store.CreateRoute(second); err != nil {
		t.Fatal(err)
	}
	matched := a.selectRoute(routingOutbound, "", "+919876543210")
	if matched == nil || matched.Name != "India" {
		t.Fatalf("matched = %#v, want India", matched)
	}
	matched = a.selectRoute(routingOutbound, "", "+14155550100")
	if matched == nil || matched.Name != "Fallback match" {
		t.Fatalf("matched = %#v, want Fallback match", matched)
	}
}

func TestValidateRoute(t *testing.T) {
	valid := &store.Route{
		Name:      "Sales",
		FromMode:  "prefix",
		MatchFrom: "+9198",
		Action:    "stream",
		StreamURL: "wss://example.test/audio",
	}
	if err := validateRoute(valid); err != nil {
		t.Fatalf("valid route: %v", err)
	}

	badURL := &store.Route{Name: "Bad", Action: "stream", StreamURL: "https://example.test"}
	if err := validateRoute(badURL); err == nil {
		t.Fatal("expected invalid stream URL error")
	}

	badRegex := &store.Route{Name: "Regex", FromMode: "regex", MatchFrom: "([", Action: "fallback"}
	if err := validateRoute(badRegex); err == nil {
		t.Fatal("expected invalid regex error")
	}
}

func TestRoutingDefaultMigration(t *testing.T) {
	a := testApp(t)
	if got := a.routingDefault(routingInbound); got.Action != "pass" {
		t.Fatalf("default action = %q, want pass", got.Action)
	}
	if err := a.store.SetSetting(settingInboundURL, "https://example.test/twiml"); err != nil {
		t.Fatal(err)
	}
	if err := a.store.SetSetting(settingInboundStream, "wss://example.test/audio"); err != nil {
		t.Fatal(err)
	}
	if got := a.routingDefault(routingInbound); got.Action != "twiml_url" || got.URL == "" {
		t.Fatalf("default = %#v, want twiml_url", got)
	}
	if err := a.setRoutingDefault(routingInbound, "stream", "", "wss://example.test/stream"); err != nil {
		t.Fatal(err)
	}
	got := a.routingDefault(routingInbound)
	if got.Action != "stream" || got.Stream != "wss://example.test/stream" || got.URL != "" {
		t.Fatalf("default = %#v, want stream only", got)
	}
	if err := a.setRoutingDefault(routingInbound, "softphone", "", ""); err != nil {
		t.Fatalf("set softphone fallback: %v", err)
	}
	if got := a.routingDefault(routingInbound); got.Action != "softphone" {
		t.Fatalf("default = %#v, want softphone", got)
	}
	if err := a.setRoutingDefault(routingOutbound, "softphone", "", ""); err == nil {
		t.Fatal("expected outbound softphone fallback to be rejected")
	}
}

func TestForwardRuleValidation(t *testing.T) {
	valid := &store.Route{
		Direction: routingInbound,
		Name:      "Forward to PBX",
		Action:    "forward",
		SIPURI:    "sip:1001@192.168.29.20:5060",
	}
	if err := validateRoute(valid); err != nil {
		t.Fatalf("valid forward rule: %v", err)
	}

	outbound := &store.Route{
		Direction: routingOutbound,
		Name:      "Outbound forward",
		Action:    "forward",
		SIPURI:    "sip:1001@192.168.29.20",
	}
	if err := validateRoute(outbound); err == nil {
		t.Fatal("expected outbound forward to be rejected")
	}

	bad := &store.Route{
		Direction: routingInbound,
		Name:      "Bad forward",
		Action:    "forward",
		SIPURI:    "https://example.test",
	}
	if err := validateRoute(bad); err == nil {
		t.Fatal("expected invalid SIP URI to be rejected")
	}
}

func TestInboundSoftphoneDirect(t *testing.T) {
	a := testApp(t)
	if a.inboundSoftphoneDirect() {
		t.Fatal("softphone direct routing should be off by default")
	}
	if err := a.setRoutingDefault(routingInbound, "softphone", "", ""); err != nil {
		t.Fatal(err)
	}
	if a.inboundSoftphoneDirect() {
		t.Fatal("softphone direct routing should require routing to be enabled")
	}
	if err := a.setRoutingBypass(routingInbound, false); err != nil {
		t.Fatal(err)
	}
	if !a.inboundSoftphoneDirect() {
		t.Fatal("softphone direct routing should be on with the softphone fallback")
	}
	rule := &store.Route{
		Direction: routingInbound,
		Name:      "Rule",
		Enabled:   true,
		Action:    "reject",
	}
	if err := a.store.CreateRoute(rule); err != nil {
		t.Fatal(err)
	}
	if a.inboundSoftphoneDirect() {
		t.Fatal("softphone direct routing should be off when rules exist")
	}
	if err := a.store.DeleteRoute(routingInbound, rule.ID); err != nil {
		t.Fatal(err)
	}
	if !a.inboundSoftphoneDirect() {
		t.Fatal("softphone direct routing should return when the last rule is deleted")
	}
}

func TestInternalRouteDecision(t *testing.T) {
	a := testApp(t)
	if err := a.setRoutingBypass(routingInbound, false); err != nil {
		t.Fatal(err)
	}
	if err := a.setRoutingDefault(routingInbound, "softphone", "", ""); err != nil {
		t.Fatal(err)
	}
	call := func() string {
		req := httptest.NewRequest("POST", "/api/internal/route",
			strings.NewReader(`{"from":"+919876543210","to":"+915223569008"}`))
		req.RemoteAddr = "127.0.0.1:12345"
		rec := httptest.NewRecorder()
		a.handleInternalRoute(rec, req)
		return rec.Body.String()
	}
	if body := call(); !strings.Contains(body, `"action":"softphone"`) {
		t.Fatalf("fallback route = %s, want softphone", body)
	}

	rule := &store.Route{
		Direction: routingInbound,
		Name:      "Reject first",
		Enabled:   true,
		Action:    "reject",
	}
	if err := a.store.CreateRoute(rule); err != nil {
		t.Fatal(err)
	}
	if body := call(); !strings.Contains(body, `"action":"media"`) {
		t.Fatalf("reject rule route = %s, want media", body)
	}
	if err := a.store.DeleteRoute(routingInbound, rule.ID); err != nil {
		t.Fatal(err)
	}

	softphoneRule := &store.Route{
		Direction: routingInbound,
		Name:      "Ring softphone",
		Enabled:   true,
		Action:    "softphone",
	}
	if err := a.store.CreateRoute(softphoneRule); err != nil {
		t.Fatal(err)
	}
	if body := call(); !strings.Contains(body, `"action":"softphone"`) {
		t.Fatalf("softphone rule route = %s, want softphone", body)
	}

	remote := httptest.NewRequest("POST", "/api/internal/route", strings.NewReader(`{}`))
	remote.RemoteAddr = "192.0.2.10:12345"
	rec := httptest.NewRecorder()
	a.handleInternalRoute(rec, remote)
	if rec.Code != 403 {
		t.Fatalf("non-loopback status = %d, want 403", rec.Code)
	}
}

func TestSoftphoneRuleValidation(t *testing.T) {
	valid := &store.Route{
		Direction: routingInbound,
		Name:      "Ring desk phone",
		Action:    "softphone",
	}
	if err := validateRoute(valid); err != nil {
		t.Fatalf("valid softphone rule: %v", err)
	}

	outbound := &store.Route{
		Direction: routingOutbound,
		Name:      "Outbound softphone",
		Action:    "softphone",
	}
	if err := validateRoute(outbound); err == nil {
		t.Fatal("expected outbound softphone rule to be rejected")
	}
}

func TestSoftphoneRouteUsesRegisteredContact(t *testing.T) {
	a := testApp(t)
	if err := a.setRoutingBypass(routingInbound, false); err != nil {
		t.Fatal(err)
	}
	route := &store.Route{
		Direction: routingInbound,
		Name:      "Ring desk phone",
		Enabled:   true,
		Action:    "softphone",
	}
	if err := a.store.CreateRoute(route); err != nil {
		t.Fatal(err)
	}

	const contact = "sip:1001@100.72.204.113:57992;transport=UDP"
	rec := &store.Call{
		SID:      "CA00000000000000000000000000000001",
		From:     "+919876543210",
		To:       "+919876543211",
		Metadata: map[string]any{"headers": map[string]string{"X-Vani-Softphone-Contact": contact}},
	}
	tw := a.resolveInboundRoute(context.Background(), rec)
	if tw == nil || tw.Forward == nil {
		t.Fatalf("softphone route returned %#v, want forward", tw)
	}
	if tw.Forward.URI != "sip:softphone@127.0.0.1:5061" {
		t.Fatalf("forward URI = %q, want engine softphone bridge", tw.Forward.URI)
	}
}

func TestValidSIPURI(t *testing.T) {
	valid := []string{
		"sip:1001@192.168.29.20:5060",
		"sip:+919876543210@pbx.example.test",
		"sip:192.168.29.20",
	}
	for _, value := range valid {
		if !validSIPURI(value) {
			t.Errorf("validSIPURI(%q) = false", value)
		}
	}
	invalid := []string{
		"https://example.test",
		"sip:",
		"sip:@host",
		"sip:user@",
		"sip:user@host:notaport",
	}
	for _, value := range invalid {
		if validSIPURI(value) {
			t.Errorf("validSIPURI(%q) = true", value)
		}
	}
}
