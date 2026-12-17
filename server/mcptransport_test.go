package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/mcp"
)

type mcpCall struct {
	method, token, origin, protocol string
	body                            any
	cookie                          *http.Cookie
}

func (e *env) mcp(c mcpCall) (*http.Response, map[string]any) {
	e.t.Helper()
	var body io.Reader
	if c.body != nil {
		b, _ := json.Marshal(c.body)
		body = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(cmpOr(c.method, "POST"), e.ts.URL+auth.MCPResourcePath, body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.origin != "" {
		req.Header.Set("Origin", c.origin)
	}
	if c.protocol != "" {
		req.Header.Set(mcp.ProtocolHeader, c.protocol)
	}
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	resp := e.do(req)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp, out
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func rpc(method string, params any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": 7, "method": method, "params": params}
}

func guideCall(factory string) map[string]any {
	args := map[string]any{}
	if factory != "" {
		args["factory"] = factory
	}
	return rpc("tools/call", map[string]any{"name": "get_guide", "arguments": args})
}

func resultText(t *testing.T, out map[string]any) (map[string]any, bool) {
	t.Helper()
	res, _ := out["result"].(map[string]any)
	content, _ := res["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("not a tool result: %v", out)
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	isError, _ := res["isError"].(bool)
	var v map[string]any
	if !isError {
		if err := json.Unmarshal([]byte(text), &v); err != nil {
			t.Fatalf("tool text is not JSON: %q", text)
		}
	} else {
		v = map[string]any{"error": text}
	}
	return v, isError
}

func (e *env) mcpChallenge() string {
	return `Bearer resource_metadata="` + e.ts.URL + `/.well-known/oauth-protected-resource/mcp", scope="satelle.read satelle.write"`
}

func TestMCPNoBearerAC1(t *testing.T) {
	e := newMCPEnv(t, nil)
	resp, _ := e.mcp(mcpCall{body: rpc("initialize", map[string]any{"protocolVersion": mcp.ProtocolLatest})})
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != e.mcpChallenge() {
		t.Errorf("AC1: %s %q", resp.Status, resp.Header.Get("WWW-Authenticate"))
	}
	resp, _ = e.mcp(mcpCall{token: "sdat_" + strings.Repeat("0", 64), body: rpc("ping", nil)})
	if h := resp.Header.Get("WWW-Authenticate"); resp.StatusCode != http.StatusUnauthorized || !strings.Contains(h, `error="invalid_token"`) ||
		!strings.Contains(h, `resource_metadata="`+e.ts.URL+auth.MCPProtectedResourcePath+`"`) {
		t.Errorf("AC1: an unknown token: %s %q", resp.Status, h)
	}
}

func TestMCPIgnoresCookiesAC2(t *testing.T) {
	e := newMCPEnv(t, nil)
	session := e.session(carol)
	resp, _ := e.mcp(mcpCall{cookie: session, origin: e.ts.URL, body: rpc("tools/list", nil)})
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != e.mcpChallenge() {
		t.Errorf("AC2: a browser session at /mcp: %s", resp.Status)
	}
	resp, _ = e.mcp(mcpCall{token: session.Value, body: rpc("tools/list", nil)})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("AC2: a session secret as bearer at /mcp: %s", resp.Status)
	}
}

func TestMCPTokenKindsAC3(t *testing.T) {
	e := newMCPEnv(t, nil)
	access, _ := e.mcpPair(carol, e.registered("Claude"))
	if code, _ := e.bearer("/v1/snapshot", access); code != http.StatusUnauthorized {
		t.Errorf("AC3: an MCP token at /v1: %d", code)
	}
	v1, _ := e.accessToken(carol)
	if code, _ := e.bearer("/v1/snapshot", v1); code != http.StatusOK {
		t.Fatalf("AC3: the /v1 token at /v1: %d", code)
	}
	if resp, _ := e.mcp(mcpCall{token: v1, body: rpc("tools/list", nil)}); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("AC3: a /v1 token at /mcp: %s", resp.Status)
	}
	if resp, _ := e.mcp(mcpCall{token: access, body: rpc("tools/list", nil)}); resp.StatusCode != http.StatusOK {
		t.Errorf("AC3: the MCP token at /mcp: %s", resp.Status)
	}
}

func TestMCPStreamableHTTPAC4(t *testing.T) {
	e := newMCPEnv(t, func(c *server.Config) { c.Version = "9.8.7" })
	access, _ := e.mcpPair(carol, e.registered("Claude"))
	resp, out := e.mcp(mcpCall{token: access, body: rpc("initialize", map[string]any{
		"protocolVersion": mcp.ProtocolLatest, "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "scripted", "version": "1"},
	})})
	res, _ := out["result"].(map[string]any)
	info, _ := res["serverInfo"].(map[string]any)
	caps, _ := res["capabilities"].(map[string]any)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") || out["id"] != float64(7) ||
		info["name"] != mcp.ServerName || info["version"] != "9.8.7" || caps["tools"] == nil || res["protocolVersion"] != mcp.ProtocolLatest ||
		!strings.Contains(res["instructions"].(string), "get_guide") {
		t.Fatalf("AC4: initialize: %s %v", resp.Status, out)
	}
	if resp.Header.Get("Mcp-Session-Id") != "" {
		t.Errorf("AC4: a stateless server named a session")
	}
	if resp, _ := e.mcp(mcpCall{token: access, protocol: mcp.ProtocolLatest, body: map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}}); resp.StatusCode != http.StatusAccepted {
		t.Errorf("AC4: notifications/initialized: %s", resp.Status)
	}
	resp, out = e.mcp(mcpCall{token: access, protocol: mcp.ProtocolLatest, body: rpc("tools/list", nil)})
	res, _ = out["result"].(map[string]any)
	tools, _ := res["tools"].([]any)
	var names []string
	for _, tl := range tools {
		m := tl.(map[string]any)
		names = append(names, m["name"].(string))
		if m["inputSchema"] == nil || m["description"] == "" {
			t.Errorf("AC4: tool %v", m)
		}
	}
	if resp.StatusCode != 200 || !slices.Contains(names, "get_guide") {
		t.Errorf("AC4: tools/list: %s %v", resp.Status, out)
	}
	resp, out = e.mcp(mcpCall{token: access, protocol: mcp.ProtocolLatest, body: guideCall("")})
	if v, isError := resultText(t, out); resp.StatusCode != 200 || isError || !strings.Contains(v["guide"].(string), "factory") || v["scope"] != "satelle.read satelle.write" {
		t.Errorf("AC4: get_guide: %s %v", resp.Status, out)
	}
	resp, out = e.mcp(mcpCall{token: access, body: guideCall(mcpFactory)})
	if v, isError := resultText(t, out); resp.StatusCode != 200 || isError || v["principal"] != "carol" || v["factory"] != mcpFactory ||
		!slices.Contains(v["roles"].([]any), any("reviewer")) {
		t.Errorf("AC4: get_guide for %s: %s %v", mcpFactory, resp.Status, out)
	}
	resp, _ = e.mcp(mcpCall{method: "GET", token: access})
	if resp.StatusCode != http.StatusMethodNotAllowed || resp.Header.Get("Allow") != "POST" {
		t.Errorf("AC4: GET /mcp: %s %q", resp.Status, resp.Header.Get("Allow"))
	}
	if resp, _ := e.mcp(mcpCall{token: access, protocol: "2024-01-01", body: rpc("tools/list", nil)}); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("AC4: an unsupported %s: %s", mcp.ProtocolHeader, resp.Status)
	}
}

func TestMCPOriginAC5(t *testing.T) {
	e := newMCPEnv(t, func(c *server.Config) { c.MCPOrigins = []string{"https://claude.example/"} })
	access, _ := e.mcpPair(carol, e.registered("Claude"))
	for origin, want := range map[string]int{
		"":                       http.StatusOK,
		e.ts.URL:                 http.StatusOK,
		"https://claude.example": http.StatusOK,
		"https://evil.example":   http.StatusForbidden,
		"null":                   http.StatusForbidden,
		"http://127.0.0.1:1":     http.StatusForbidden,
	} {
		if resp, _ := e.mcp(mcpCall{token: access, origin: origin, body: rpc("ping", nil)}); resp.StatusCode != want {
			t.Errorf("AC5: Origin %q: %s, want %d", origin, resp.Status, want)
		}
	}
	if resp, _ := e.mcp(mcpCall{origin: "https://evil.example", body: rpc("ping", nil)}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("AC5: a foreign Origin without a token: %s", resp.Status)
	}
	if _, err := e.start(func(c *server.Config) { c.MCPOrigins = []string{"https://ok.example/path"} }); err == nil || !strings.Contains(err.Error(), server.MCPOriginsSetting) {
		t.Errorf("AC5: a SATELLE_SERVER_MCP_ORIGINS entry that is not an origin started: %v", err)
	}
	cfg := server.FromEnv(func(k string) string {
		if k == server.MCPOriginsSetting {
			return "https://a.example, https://b.example"
		}
		return ""
	})
	if !slices.Equal(cfg.MCPOrigins, []string{"https://a.example", "https://b.example"}) {
		t.Errorf("AC5: %s read as %v", server.MCPOriginsSetting, cfg.MCPOrigins)
	}
}

func TestMCPRoleRefusalAC6(t *testing.T) {
	e := newMCPEnv(t, nil)
	client := e.registered("Claude")
	pair, err := e.srv.Store.IssueMCPGrant(auth.AccountKey(namespace, dave.Subject), client, "Claude", []string{mcpFactory}, "satelle.read")
	if err != nil {
		t.Fatal(err)
	}
	resp, out := e.mcp(mcpCall{token: pair.AccessToken, body: guideCall(mcpFactory)})
	if v, isError := resultText(t, out); resp.StatusCode != 200 || !isError || !strings.Contains(v["error"].(string), "not bound") || resp.Header.Get("WWW-Authenticate") != "" {
		t.Errorf("AC6: a refusal by role: %s %v", resp.Status, out)
	}
}

func TestMCPRevokedOrNarrowedAC7(t *testing.T) {
	e := newMCPEnv(t, nil)
	client := e.registered("Claude")
	access, _ := e.mcpPair(carol, client)
	bobToken, _ := e.accessToken(bob)
	ctx := context.Background()
	if resp, _ := e.mcp(mcpCall{token: access, body: guideCall(mcpFactory)}); resp.StatusCode != 200 {
		t.Fatalf("AC7: before: %s", resp.Status)
	}
	g, _, err := e.srv.Store.MCPAccess(access)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.client(bobToken).RevokeGrant(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	if resp, _ := e.mcp(mcpCall{token: access, body: guideCall(mcpFactory)}); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("AC7: a revoked grant's next call: %s", resp.Status)
	}

	shared, err := e.srv.Store.IssueMCPGrant(auth.AccountKey(namespace, carol.Subject), client, "Claude", []string{mcpFactory, "other"}, "satelle.read")
	if err != nil {
		t.Fatal(err)
	}
	if _, isError := resultText(t, second(e.mcp(mcpCall{token: shared.AccessToken, body: guideCall(mcpFactory)}))); isError {
		t.Fatal("AC7: the shared grant does not reach lab before the removal")
	}
	if _, err := e.client(bobToken).RevokeGrant(ctx, shared.Grant.ID); err != nil {
		t.Fatal(err)
	}
	resp, out := e.mcp(mcpCall{token: shared.AccessToken, body: guideCall(mcpFactory)})
	if v, isError := resultText(t, out); resp.StatusCode != 200 || !isError || !strings.Contains(v["error"].(string), `does not reach factory "lab"`) {
		t.Errorf("AC7: a narrowed grant calling the factory removed: %s %v", resp.Status, out)
	}
	if v, isError := resultText(t, second(e.mcp(mcpCall{token: shared.AccessToken, body: guideCall("")}))); isError || !slices.Equal(v["factories"].([]any), []any{"other"}) {
		t.Errorf("AC7: the narrowed grant: %v", v)
	}
}

func second[A, B any](_ A, b B) B { return b }

func TestMCPWholeFlowAC8(t *testing.T) {
	e := newMCPEnv(t, nil)
	client := e.registered("Scripted")
	q := e.mcpQuery(client)
	resp, _ := e.get(auth.AuthorizePath+"?"+q.Encode(), nil)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("AC8: authorize: %s", resp.Status)
	}
	code := e.consentCode(carol, q, mcpFactory)
	status, tok := e.redeem(e.mcpTokenForm(client, code))
	access, _ := tok["access_token"].(string)
	refresh, _ := tok["refresh_token"].(string)
	if status != 200 || access == "" || refresh == "" || tok["scope"] != "satelle.read satelle.write" {
		t.Fatalf("AC8: token: %d %v", status, tok)
	}
	resp, out := e.mcp(mcpCall{token: access, body: rpc("initialize", map[string]any{"protocolVersion": mcp.ProtocolLatest})})
	if res, _ := out["result"].(map[string]any); resp.StatusCode != 200 || res["serverInfo"] == nil {
		t.Fatalf("AC8: initialize: %s %v", resp.Status, out)
	}
	resp, out = e.mcp(mcpCall{token: access, protocol: mcp.ProtocolLatest, body: rpc("tools/list", nil)})
	if res, _ := out["result"].(map[string]any); resp.StatusCode != 200 || len(res["tools"].([]any)) == 0 {
		t.Fatalf("AC8: tools/list: %s %v", resp.Status, out)
	}
	status, tok = e.redeem(e.mcpRefreshForm(client, refresh))
	fresh, _ := tok["access_token"].(string)
	if status != 200 || fresh == "" {
		t.Fatalf("AC8: refresh: %d %v", status, tok)
	}
	if v, isError := resultText(t, second(e.mcp(mcpCall{token: fresh, protocol: mcp.ProtocolLatest, body: guideCall(mcpFactory)}))); isError || v["principal"] != "carol" {
		t.Fatalf("AC8: get_guide with the refreshed token: %v", v)
	}
	r, err := http.PostForm(e.ts.URL+auth.RevokePath, url.Values{"token": {fresh}})
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("AC8: revoke: %v %v", r, err)
	}
	r.Body.Close()
	if resp, _ := e.mcp(mcpCall{token: fresh, body: rpc("tools/list", nil)}); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("AC8: the revoked token: %s", resp.Status)
	}
	if status, _ := e.redeem(e.mcpRefreshForm(client, tok["refresh_token"].(string))); status == 200 {
		t.Errorf("AC8: the revoked grant refreshed")
	}
}
