package server_test

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
)

const jwtBearer = "urn:ietf:params:oauth:grant-type:jwt-bearer"

func claudeShapedDoc(grants ...string) func(id string) any {
	return func(id string) any {
		return map[string]any{
			"client_id": id, "client_name": "Claude", "redirect_uris": []string{mcpRedirect},
			"grant_types": grants, "token_endpoint_auth_method": "none",
		}
	}
}

func TestMCPClaudeShapedMetadataDocumentCompletesFlowAC1AC5(t *testing.T) {
	fetcher, docURL := metadataHost(t, map[string]func(string) any{
		"/oauth/mcp-oauth-client-metadata": claudeShapedDoc("authorization_code", "refresh_token", jwtBearer),
	})
	e := newMCPEnv(t, func(c *server.Config) { c.Clients = fetcher })
	client := docURL("/oauth/mcp-oauth-client-metadata")
	resp, body := e.get(auth.AuthorizePath+"?"+e.mcpQuery(client).Encode(), nil)
	if resp.StatusCode != http.StatusFound || flowCookieOf(resp) == nil {
		t.Fatalf("AC1: authorize refused a client listing jwt-bearer: %s %s\n%s", resp.Status, body, e.logs.String())
	}
	page, session := e.toConsent(carol, e.mcpQuery(client))
	form, page2 := e.consentForm(page, session, "allow", mcpFactory)
	if !strings.Contains(page2, "Claude") {
		t.Errorf("AC5: consent does not name the client")
	}
	resp, _ = e.submit(session, page, auth.ConsentPath, form)
	back, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusSeeOther || back.Query().Get("code") == "" {
		t.Fatalf("AC5: consent: %s\n%s", resp.Status, e.logs.String())
	}
	status, out := e.redeem(e.mcpTokenForm(client, back.Query().Get("code")))
	refresh, _ := out["refresh_token"].(string)
	if status != 200 || refresh == "" {
		t.Fatalf("AC5: token: %d %v", status, out)
	}
	status, out = e.redeem(e.mcpRefreshForm(client, refresh))
	access, _ := out["access_token"].(string)
	if status != 200 || access == "" {
		t.Fatalf("AC5: refresh: %d %v", status, out)
	}
	g, account, err := e.srv.Store.MCPAccess(access)
	if err != nil || account != auth.AccountKey(namespace, carol.Subject) || g.ClientID != client || !slices.Equal(g.Factories, []string{mcpFactory}) {
		t.Errorf("AC5: grant %+v %q %v", g, account, err)
	}
	if strings.Contains(e.logs.String(), "authorization request refused") {
		t.Errorf("AC1: an authorization request was refused:\n%s", e.logs.String())
	}
}

func TestMCPMetadataDocumentWithoutAuthorizationCodeRefusedAC2(t *testing.T) {
	fetcher, docURL := metadataHost(t, map[string]func(string) any{
		"/refresh-jwt.json": claudeShapedDoc("refresh_token", jwtBearer),
		"/jwt.json":         claudeShapedDoc(jwtBearer),
	})
	e := newMCPEnv(t, func(c *server.Config) { c.Clients = fetcher })
	for _, path := range []string{"/refresh-jwt.json", "/jwt.json"} {
		resp, _ := e.get(auth.AuthorizePath+"?"+e.mcpQuery(docURL(path)).Encode(), nil)
		if resp.StatusCode != http.StatusBadRequest || resp.Header.Get("Location") != "" || flowCookieOf(resp) != nil {
			t.Errorf("AC2: %s answered %s", path, resp.Status)
		}
	}
	if !strings.Contains(e.logs.String(), "grant_types must include authorization_code") {
		t.Errorf("AC2: refusal not logged:\n%s", e.logs.String())
	}
}

func TestMCPTokenAnswersUnsupportedGrantTypeAC3(t *testing.T) {
	fetcher, docURL := metadataHost(t, map[string]func(string) any{
		"/oauth/mcp-oauth-client-metadata": claudeShapedDoc("authorization_code", "refresh_token", jwtBearer),
	})
	e := newMCPEnv(t, func(c *server.Config) { c.Clients = fetcher })
	clients := map[string]string{
		"metadata document": docURL("/oauth/mcp-oauth-client-metadata"),
		"registered":        e.registered("Claude"),
		"satelle-cli":       auth.CLIClientID,
		"no client":         "",
	}
	for name, client := range clients {
		for _, grant := range []string{jwtBearer, "client_credentials", "password", "implicit", "urn:ietf:params:oauth:grant-type:saml2-bearer"} {
			form := url.Values{"grant_type": {grant}, "assertion": {"x.y.z"}, "resource": {e.mcpResource()}}
			if client != "" {
				form.Set("client_id", client)
			}
			if status, out := e.redeem(form); status != http.StatusBadRequest || out["error"] != "unsupported_grant_type" {
				t.Errorf("AC3: %s with %s: %d %v", name, grant, status, out)
			}
		}
	}
}

func TestMCPRegistrationKeepsServedGrantTypesAC4(t *testing.T) {
	e := newMCPEnv(t, nil)
	for i, grants := range [][]string{
		{"authorization_code", "refresh_token", jwtBearer},
		{jwtBearer, "client_credentials", "refresh_token", "authorization_code", "implicit"},
	} {
		status, out := e.register("192.0.2."+string(rune('1'+i)), map[string]any{
			"client_name": "Claude", "redirect_uris": []string{mcpRedirect}, "grant_types": grants, "token_endpoint_auth_method": "none",
		})
		id, _ := out["client_id"].(string)
		gt, _ := out["grant_types"].([]any)
		if status != http.StatusCreated || id == "" || len(gt) != 2 || gt[0] != "authorization_code" || gt[1] != "refresh_token" {
			t.Fatalf("AC4: registration with %v: %d %v", grants, status, out)
		}
		c, err := e.srv.Store.Client(id)
		if err != nil || !slices.Equal(c.GrantTypes, []string{"authorization_code", "refresh_token"}) {
			t.Errorf("AC4: recorded client %+v %v", c, err)
		}
		e.mcpPair(carol, id)
	}
}
