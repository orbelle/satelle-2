package oidctest

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func noFollow() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func getJSON(t *testing.T, u string) map[string]any {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var v map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestDiscoveryAndKeys(t *testing.T) {
	iss := New(t, "cid", "sec")
	d := getJSON(t, iss.URL+"/.well-known/openid-configuration")
	if d["issuer"] != iss.URL || d["token_endpoint"] != iss.URL+"/token" || d["jwks_uri"] != iss.URL+"/jwks" {
		t.Fatalf("%v", d)
	}
	keys := getJSON(t, iss.URL+"/jwks")["keys"].([]any)
	kinds := map[string]bool{}
	for _, k := range keys {
		kinds[k.(map[string]any)["kty"].(string)] = true
	}
	if len(keys) != 2 || !kinds["RSA"] || !kinds["EC"] {
		t.Fatalf("jwks: %v", keys)
	}
}

func authorize(t *testing.T, iss *Issuer, q url.Values) *http.Response {
	t.Helper()
	resp, err := noFollow().Get(iss.URL + "/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func TestAuthorizeRefusesBadRequests(t *testing.T) {
	iss := New(t, "cid", "sec")
	good := url.Values{"client_id": {"cid"}, "response_type": {"code"}, "code_challenge_method": {"S256"}, "code_challenge": {"c"}, "redirect_uri": {"https://x/cb"}, "state": {"s"}}
	if got := iss.LastAuthorize(); got != nil {
		t.Fatalf("authorize query before any request: %v", got)
	}
	for name, mutate := range map[string]func(url.Values){
		"wrong client":    func(q url.Values) { q.Set("client_id", "other") },
		"wrong type":      func(q url.Values) { q.Set("response_type", "token") },
		"no PKCE":         func(q url.Values) { q.Del("code_challenge") },
		"plain challenge": func(q url.Values) { q.Set("code_challenge_method", "plain") },
	} {
		q := url.Values{}
		for k, v := range good {
			q[k] = v
		}
		mutate(q)
		if resp := authorize(t, iss, q); resp.StatusCode != 400 {
			t.Errorf("%s: status %d", name, resp.StatusCode)
		}
	}
	resp := authorize(t, iss, good)
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusFound || loc.Host != "x" || loc.Query().Get("state") != "s" || loc.Query().Get("code") == "" {
		t.Fatalf("%d %v", resp.StatusCode, loc)
	}
	if iss.LastAuthorize().Get("state") != "s" {
		t.Fatal("last authorize query not recorded")
	}
}

func TestTokenExchange(t *testing.T) {
	iss := New(t, "cid", "sec")
	iss.SignIn(Identity{Subject: "u1", Email: "u@x", EmailVerified: true})
	verifier := "verifier"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	newCode := func() string {
		resp := authorize(t, iss, url.Values{"client_id": {"cid"}, "response_type": {"code"}, "code_challenge_method": {"S256"}, "code_challenge": {challenge}, "redirect_uri": {"https://x/cb"}, "nonce": {"n1"}})
		loc, _ := url.Parse(resp.Header.Get("Location"))
		return loc.Query().Get("code")
	}
	post := func(user, pass string, form url.Values) (int, map[string]any) {
		req, _ := http.NewRequest("POST", iss.URL+"/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if user != "" {
			req.SetBasicAuth(user, pass)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var v map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&v)
		return resp.StatusCode, v
	}
	form := func(code, ver string) url.Values {
		return url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {ver}, "redirect_uri": {"https://x/cb"}}
	}
	if st, _ := post("", "", form(newCode(), verifier)); st != 401 {
		t.Errorf("no client credentials: %d", st)
	}
	if st, _ := post("cid", "bad", form(newCode(), verifier)); st != 401 {
		t.Errorf("wrong secret: %d", st)
	}
	if st, body := post("cid", "sec", url.Values{"grant_type": {"password"}}); st != 400 || body["error"] != "unsupported_grant_type" {
		t.Errorf("wrong grant: %d %v", st, body)
	}
	if st, body := post("cid", "sec", form(newCode(), "wrong")); st != 400 || body["error"] != "invalid_grant" {
		t.Errorf("wrong verifier: %d %v", st, body)
	}
	code := newCode()
	st, body := post("cid", "sec", form(code, verifier))
	tok, _ := body["id_token"].(string)
	if st != 200 || strings.Count(tok, ".") != 2 {
		t.Fatalf("%d %v", st, body)
	}
	claimsJSON, _ := base64.RawURLEncoding.DecodeString(strings.Split(tok, ".")[1])
	var claims map[string]any
	_ = json.Unmarshal(claimsJSON, &claims)
	if claims["sub"] != "u1" || claims["nonce"] != "n1" || claims["aud"] != "cid" || claims["iss"] != iss.URL || claims["auth_time"] == nil {
		t.Fatalf("%v", claims)
	}
	if st, _ := post("cid", "sec", form(code, verifier)); st != 400 {
		t.Errorf("a code was redeemed twice: %d", st)
	}
	if iss.TokenCalls() != 6 {
		t.Errorf("token calls %d, want 6", iss.TokenCalls())
	}
}

func TestTamperChangesAlgorithmAndClaims(t *testing.T) {
	iss := New(t, "cid", "sec")
	iss.Tamper("ES256", func(c map[string]any) { c["sub"] = "edited" }, false)
	tok := iss.sign(map[string]any{"sub": "x"})
	parts := strings.Split(tok, ".")
	hdr, _ := base64.RawURLEncoding.DecodeString(parts[0])
	var h map[string]string
	_ = json.Unmarshal(hdr, &h)
	if h["alg"] != "ES256" || h["kid"] != "ec" {
		t.Fatalf("%v", h)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if len(sig) != 64 {
		t.Fatalf("ES256 signature is %d bytes, want 64", len(sig))
	}
}

// Story 01c: Clerk mode behaves as Clerk documents.
func TestClerkMode(t *testing.T) {
	iss := NewClerk(t, "cid", "sec")
	d := getJSON(t, iss.URL+"/.well-known/openid-configuration")
	if d["issuer"] != iss.URL || strings.HasSuffix(iss.URL, "/") {
		t.Fatalf("issuer %v", d["issuer"])
	}
	list := func(k string) string {
		b, _ := json.Marshal(d[k])
		return string(b)
	}
	for k, want := range map[string]string{
		"id_token_signing_alg_values_supported":          `["RS256"]`,
		"claims_supported":                               `["aud","email","email_verified","exp","family_name","given_name","iat","iss","name","picture","preferred_username","sub"]`,
		"code_challenge_methods_supported":               `["S256"]`,
		"token_endpoint_auth_methods_supported":          `["client_secret_basic","none","client_secret_post"]`,
		"authorization_response_iss_parameter_supported": `true`,
	} {
		if got := list(k); got != want {
			t.Errorf("%s = %s, want %s", k, got, want)
		}
	}
	if d["userinfo_endpoint"] == nil {
		t.Error("no userinfo_endpoint")
	}

	keys := getJSON(t, d["jwks_uri"].(string))["keys"].([]any)
	bits := map[string]int{}
	for _, k := range keys {
		m := k.(map[string]any)
		n, _ := base64.RawURLEncoding.DecodeString(m["n"].(string))
		if m["kty"] != "RSA" || m["use"] != "sig" || m["alg"] != "RS256" {
			t.Errorf("key %v", m)
		}
		bits[m["kid"].(string)] = len(n) * 8
	}
	if len(keys) != 2 || bits[ClerkKid] != 2048 || bits[ClerkColonKid] != 3072 || !strings.Contains(ClerkColonKid, ":") {
		t.Fatalf("jwks kids and sizes: %v", bits)
	}

	verifier := "verifier"
	sum := sha256.Sum256([]byte(verifier))
	resp, err := noFollow().Get(d["authorization_endpoint"].(string) + "?" + url.Values{
		"client_id": {"cid"}, "response_type": {"code"}, "code_challenge_method": {"S256"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "redirect_uri": {"https://x/cb"},
		"state": {"s"}, "nonce": {"n1"}, "max_age": {"0"}, "prompt": {"login"},
	}.Encode())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	loc, _ := url.Parse(resp.Header.Get("Location"))
	back := loc.Query()
	if back.Get("code") == "" || back.Get("state") != "s" || back.Get("iss") != iss.URL {
		t.Fatalf("authorize redirected to %v", loc)
	}
	if iss.LastAuthorize().Get("prompt") != "login" {
		t.Error("authorize request not recorded")
	}

	form := url.Values{"grant_type": {"authorization_code"}, "code": {back.Get("code")}, "code_verifier": {verifier}, "redirect_uri": {"https://x/cb"}}
	req, _ := http.NewRequest("POST", d["token_endpoint"].(string), strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth("cid", "sec")
	tresp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer tresp.Body.Close()
	var body map[string]any
	_ = json.NewDecoder(tresp.Body).Decode(&body)
	access, refresh := iss.LastTokens()
	if body["access_token"] != access || body["refresh_token"] != refresh || access == "" || refresh == "" || body["token_type"] == nil || body["expires_in"] != float64(86400) {
		t.Fatalf("token response %v", body)
	}
	if tr := iss.LastTokenRequest(); !tr.Basic || tr.Form.Get("code_verifier") != verifier {
		t.Errorf("token request %+v", tr)
	}
	parts := strings.Split(body["id_token"].(string), ".")
	var hdr, claims map[string]any
	h, _ := base64.RawURLEncoding.DecodeString(parts[0])
	c, _ := base64.RawURLEncoding.DecodeString(parts[1])
	_ = json.Unmarshal(h, &hdr)
	_ = json.Unmarshal(c, &claims)
	if hdr["alg"] != "RS256" || hdr["kid"] != ClerkColonKid {
		t.Errorf("header %v", hdr)
	}
	for _, k := range []string{"iss", "sub", "aud", "iat", "exp", "jti", "nonce", "email_verified", "name"} {
		if _, ok := claims[k]; !ok {
			t.Errorf("no %s claim", k)
		}
	}
	for _, k := range []string{"auth_time", "azp", "email"} {
		if _, ok := claims[k]; ok {
			t.Errorf("claim %s present: %v", k, claims) // no identity set: no email
		}
	}
	if _, ok := claims["aud"].(string); !ok || claims["exp"].(float64)-claims["iat"].(float64) != 86400 || claims["nonce"] != "n1" {
		t.Errorf("claims %v", claims)
	}
	if _, ok := claims["email_verified"].(bool); !ok {
		t.Errorf("email_verified %T", claims["email_verified"])
	}
}

func TestEditDiscoveryAndTamperKid(t *testing.T) {
	iss := New(t, "cid", "sec")
	iss.EditDiscovery(func(d map[string]any) { d["claims_supported"] = []string{} })
	if d := getJSON(t, iss.URL+"/.well-known/openid-configuration"); d["claims_supported"] == nil {
		t.Fatalf("%v", d)
	}
	iss.TamperKid("other")
	hdr, _ := base64.RawURLEncoding.DecodeString(strings.Split(iss.sign(map[string]any{}), ".")[0])
	if !strings.Contains(string(hdr), `"kid":"other"`) {
		t.Fatalf("%s", hdr)
	}
}
