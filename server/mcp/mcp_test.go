package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/mcp"
)

const base = "https://satelle.example"

type fixture struct {
	t     *testing.T
	store *auth.Store
	h     *mcp.Handler
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	store, err := auth.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	reach := func(factory, account string) (mcp.Place, error) {
		if account != auth.AccountKey("ns", "carol") {
			return mcp.Place{}, errors.New("your account is not bound to a person in factory " + factory)
		}
		return mcp.Place{Factory: factory, Principal: "carol", Roles: []string{"intake"}, Bound: func() error { return nil }}, nil
	}
	tools := append(mcp.Tools(), mcp.Tool{
		Name: "raise", Write: true,
		Run: func(_ context.Context, c mcp.Call) (any, error) {
			if _, err := c.Factory("lab"); err != nil {
				return nil, err
			}
			return map[string]string{"raised": "yes"}, nil
		},
	})
	return &fixture{t: t, store: store, h: &mcp.Handler{Base: base, Version: "1.2.3", Store: store, Reach: reach, Tools: tools}}
}

func (f *fixture) token(principal, scope string, factories ...string) string {
	f.t.Helper()
	acct := auth.AccountKey("ns", principal)
	if _, err := f.store.BindOwner(acct, principal); err != nil {
		f.t.Fatal(err)
	}
	pair, err := f.store.IssueMCPGrant(acct, "sdmc_test", "Test", factories, scope)
	if err != nil {
		f.t.Fatal(err)
	}
	return pair.AccessToken
}

func (f *fixture) call(token, method string, params any) (*http.Response, map[string]any) {
	f.t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req := httptest.NewRequest("POST", base+"/mcp", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	resp := rec.Result()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp, out
}

func toolText(t *testing.T, out map[string]any) (string, bool) {
	t.Helper()
	res, _ := out["result"].(map[string]any)
	content, _ := res["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("tool result %v", out)
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	isError, _ := res["isError"].(bool)
	return text, isError
}

func TestInsufficientScopeAC6(t *testing.T) {
	f := newFixture(t)
	read := f.token("carol", auth.ScopeRead, "lab")
	resp, out := f.call(read, "tools/call", map[string]any{"name": "raise"})
	want := `Bearer error="insufficient_scope", scope="satelle.read satelle.write", resource_metadata="` + base + `/.well-known/oauth-protected-resource/mcp"`
	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("WWW-Authenticate") != want {
		t.Fatalf("AC6: %s %q %v", resp.Status, resp.Header.Get("WWW-Authenticate"), out)
	}
	if resp, out := f.call(read, "tools/call", map[string]any{"name": "get_guide"}); resp.StatusCode != 200 {
		t.Errorf("AC6: a read tool with a read token: %s %v", resp.Status, out)
	}

	write := f.token("carol", auth.ScopeRead+" "+auth.ScopeWrite, "lab")
	resp, out = f.call(write, "tools/call", map[string]any{"name": "raise"})
	if text, isError := toolText(t, out); resp.StatusCode != 200 || isError || !strings.Contains(text, "raised") {
		t.Errorf("AC6: a write tool with a write token: %s %v", resp.Status, out)
	}
}

func TestRoleRefusalIsToolErrorAC6(t *testing.T) {
	f := newFixture(t)
	dave := f.token("dave", auth.ScopeRead+" "+auth.ScopeWrite, "lab")
	for _, tool := range []string{"raise", "get_guide"} {
		resp, out := f.call(dave, "tools/call", map[string]any{"name": tool, "arguments": map[string]any{"factory": "lab"}})
		text, isError := toolText(t, out)
		if resp.StatusCode != 200 || !isError || !strings.Contains(text, "not bound") || resp.Header.Get("WWW-Authenticate") != "" {
			t.Errorf("AC6: %s refused by role: %s %v", tool, resp.Status, out)
		}
	}
}

func TestFactoryNotReachedIsToolErrorAC7(t *testing.T) {
	f := newFixture(t)
	other := f.token("carol", auth.ScopeRead, "other")
	resp, out := f.call(other, "tools/call", map[string]any{"name": "get_guide", "arguments": map[string]any{"factory": "lab"}})
	if text, isError := toolText(t, out); resp.StatusCode != 200 || !isError || !strings.Contains(text, `does not reach factory "lab"`) {
		t.Errorf("AC7: %s %v", resp.Status, out)
	}
}

func TestProtocolAC4(t *testing.T) {
	f := newFixture(t)
	token := f.token("carol", auth.ScopeRead, "lab")
	resp, out := f.call(token, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})
	res, _ := out["result"].(map[string]any)
	info, _ := res["serverInfo"].(map[string]any)
	if resp.StatusCode != 200 || res["protocolVersion"] != "2025-06-18" || info["name"] != mcp.ServerName || info["version"] != "1.2.3" {
		t.Errorf("AC4: initialize %s %v", resp.Status, out)
	}
	resp, out = f.call(token, "initialize", map[string]any{"protocolVersion": "1999-01-01"})
	if res, _ := out["result"].(map[string]any); resp.StatusCode != 200 || res["protocolVersion"] != mcp.ProtocolLatest {
		t.Errorf("AC4: an unknown asked version is answered with the latest: %v", out)
	}
	if resp, out := f.call(token, "resources/list", nil); resp.StatusCode != 200 || out["error"] == nil {
		t.Errorf("AC4: an unknown method: %s %v", resp.Status, out)
	}
	if resp, out := f.call(token, "tools/call", map[string]any{"name": "nope"}); out["error"] == nil {
		t.Errorf("AC4: an unknown tool: %s %v", resp.Status, out)
	}
	for name, body := range map[string]string{
		"batch":         `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`,
		"not json":      `{`,
		"wrong jsonrpc": `{"jsonrpc":"1.0","id":1,"method":"ping"}`,
	} {
		req := httptest.NewRequest("POST", base+"/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("AC4: %s: %d", name, rec.Code)
		}
	}
	req := httptest.NewRequest("POST", base+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted || rec.Body.Len() != 0 {
		t.Errorf("AC4: a notification: %d %q", rec.Code, rec.Body.String())
	}
}
