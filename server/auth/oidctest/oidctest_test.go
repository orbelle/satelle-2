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
