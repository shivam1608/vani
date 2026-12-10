package app

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/shivam1608/vani/backend/internal/store"
)

func TestMCPAPIKeyAuth(t *testing.T) {
	a := testApp(t)
	account, err := a.ensureAccount()
	if err != nil {
		t.Fatal(err)
	}
	key, token, err := a.store.CreateAPIKey(account.SID, "agent", []string{"mcp", "control"})
	if err != nil {
		t.Fatal(err)
	}
	if !key.HasScope("mcp") || !key.HasScope("control") {
		t.Fatalf("scopes = %#v, want mcp and control", key.Scopes)
	}
	if verifyAPIKeySecret(key, token) != true {
		t.Fatal("valid key secret was rejected")
	}
	if verifyAPIKeySecret(key, "wrong") {
		t.Fatal("invalid key secret was accepted")
	}

	req := httptest.NewRequest("POST", "/v1/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	got, ok := a.authenticateMCPKey(req)
	if !ok || got.SID != key.SID {
		t.Fatalf("bearer auth = %#v, %v", got, ok)
	}

	req = httptest.NewRequest("POST", "/v1/mcp", nil)
	req.SetBasicAuth(key.SID, token)
	got, ok = a.authenticateMCPKey(req)
	if !ok || got.SID != key.SID {
		t.Fatalf("basic auth = %#v, %v", got, ok)
	}
}

func TestMCPRequiresMCPOrControlScope(t *testing.T) {
	a := testApp(t)
	account, err := a.ensureAccount()
	if err != nil {
		t.Fatal(err)
	}
	key, token, err := a.store.CreateAPIKey(account.SID, "twilio only", []string{"api"})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/v1/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	if _, ok := a.authenticateMCPKey(req); ok {
		t.Fatal("api-only key was accepted for MCP")
	}
	if !key.HasScope("api") {
		t.Fatal("api scope missing")
	}
}

func TestMCPDisabledAndUnauthorized(t *testing.T) {
	a := testApp(t)
	a.mcp = newMCPLayer(a)
	handler := a.mcpHTTPHandler()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/mcp", nil))
	if rec.Code != 404 {
		t.Fatalf("disabled status = %d, want 404", rec.Code)
	}

	if err := a.store.SetSetting(settingMCPEnabled, "1"); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/mcp", nil))
	if rec.Code != 401 {
		t.Fatalf("unauthorized status = %d, want 401", rec.Code)
	}
}

func TestMCPToolToggle(t *testing.T) {
	a := testApp(t)
	a.mcp = newMCPLayer(a)
	req := httptest.NewRequest("PUT", "/api/mcp", strings.NewReader(`{"tools":{"wait_for_incoming_call":true}}`))
	rec := httptest.NewRecorder()
	a.handleMCPUpdate(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !a.mcpToolEnabled("wait_for_incoming_call") {
		t.Fatal("incoming tool was not enabled")
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"name":"wait_for_incoming_call"`) || !strings.Contains(body, `"enabled":true`) {
		t.Fatalf("response = %s, want wait tool enabled", body)
	}
	req = httptest.NewRequest("PUT", "/api/mcp", strings.NewReader(`{"tools":{"list_calls":false}}`))
	rec = httptest.NewRecorder()
	a.handleMCPUpdate(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if a.mcpToolEnabled("list_calls") {
		t.Fatal("list_calls was not disabled")
	}
}

func TestMCPWaitForIncomingCall(t *testing.T) {
	a := testApp(t)
	account, err := a.ensureAccount()
	if err != nil {
		t.Fatal(err)
	}
	call := &store.Call{
		SID:        "CA00000000000000000000000000000099",
		AccountSID: account.SID,
		From:       "+919876543210",
		To:         "+915223569008",
		Direction:  "inbound",
		Status:     "ringing",
		CreatedAt:  time.Now(),
	}
	if err := a.store.CreateCall(call); err != nil {
		t.Fatal(err)
	}
	result, _, err := a.mcpWaitForIncomingCall(context.Background(), nil, mcpWaitForIncomingParams{TimeoutSeconds: 1})
	if err != nil {
		t.Fatal(err)
	}
	if result == nil || len(result.Content) == 0 {
		t.Fatal("wait tool returned no content")
	}
	text := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, call.SID) {
		t.Fatalf("wait result = %s, want %s", text, call.SID)
	}
}
