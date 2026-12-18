package auth

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

const (
	clientID = "cid"
	secret   = "csecret"
	base     = "https://hub.test"
)

type rig struct {
	iss   *oidctest.Issuer
	rp    *RP
	store *Store
	si    *SignIn
}

func newRig(t *testing.T, authority kernel.Authority) *rig {
	t.Helper()
	iss := oidctest.New(t, clientID, secret)
	iss.SignIn(oidctest.Identity{Subject: "sub-1", Email: "Bob@Example.com", EmailVerified: true})
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rp := &RP{Issuer: iss.URL, ClientID: clientID, ClientSecret: secret}
	si := &SignIn{
		RP: rp, Store: store, Base: base, Namespace: "up",
		OwnerEmail: "bob@example.com", OwnerPrincipal: "bob",
		Ledger: func() (kernel.Authority, error) { return authority, nil },
		Log:    log.New(io.Discard, "", 0),
	}
	return &rig{iss, rp, store, si}
}

var ownerAuthority = kernel.Authority{"bob": {Roles: []string{"owner"}, Person: true}}

// login runs GET /auth/login and the provider's /authorize, and returns the
// flow cookie and the callback query the provider sent the browser back with.
func (r *rig) login(t *testing.T) (*http.Cookie, url.Values) {
	t.Helper()
	rec := httptest.NewRecorder()
	r.si.Login(rec, httptest.NewRequest("GET", LoginPath, nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("login status %d: %s", rec.Code, rec.Body)
	}
	var flow *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if IsFlowCookie(c.Name) && c.Value != "" {
			flow = c
		}
	}
	if flow == nil || !flow.HttpOnly || !flow.Secure || flow.Path != CallbackPath {
		t.Fatalf("flow cookie: %+v", flow)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	back, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || back.Path != CallbackPath {
		t.Fatalf("provider redirected to %q: %v", resp.Header.Get("Location"), err)
	}
	return flow, back.Query()
}

func (r *rig) callback(q url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", CallbackPath+"?"+q.Encode(), nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	r.si.Callback(rec, req)
	return rec
}

func sessionOf(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookie && c.Value != "" {
			return c
		}
	}
	return nil
}

func TestSignInBindsOwnerAndStartsSession(t *testing.T) {
	r := newRig(t, ownerAuthority)
	if err := r.si.CheckOwner(); err != nil {
		t.Fatal(err)
	}
	flow, q := r.login(t)
	auth := r.iss.LastAuthorize()
	if auth.Get("max_age") != "0" || auth.Get("prompt") != "login" || auth.Get("code_challenge_method") != "S256" || auth.Get("redirect_uri") != base+CallbackPath || auth.Get("scope") != "openid email profile" {
		t.Fatalf("authorize request: %v", auth)
	}
	rec := r.callback(q, flow)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/f" {
		t.Fatalf("callback: %d %s", rec.Code, rec.Body)
	}
	sess := sessionOf(rec)
	if sess == nil || !sess.HttpOnly || !sess.Secure || sess.MaxAge != int(SessionTTL/time.Second) {
		t.Fatalf("session cookie: %+v", sess)
	}
	owner, ok, err := r.store.Owner()
	if err != nil || !ok || owner.Principal != "bob" {
		t.Fatal(owner, ok, err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	if got := r.si.Principal(req); got != "" {
		t.Fatalf("no cookie, principal %q", got)
	}
	req.AddCookie(sess)
	if got := r.si.Principal(req); got != "bob" {
		t.Fatalf("principal %q, want bob", got)
	}
	// Once bound the owner settings are never read.
	r.si.OwnerEmail, r.si.OwnerPrincipal = "", ""
	if err := r.si.CheckOwner(); err != nil {
		t.Fatal(err)
	}
}

func TestCheckOwnerNeedsSettingsUntilBound(t *testing.T) {
	for _, c := range []struct{ email, principal string }{{"", "bob"}, {"a@b", ""}, {" ", " "}} {
		r := newRig(t, ownerAuthority)
		r.si.OwnerEmail, r.si.OwnerPrincipal = c.email, c.principal
		if err := r.si.CheckOwner(); err == nil {
			t.Errorf("%+v: started with no owner settings", c)
		}
	}
}

func TestSignInDoesNotBindOwner(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*rig)
	}{
		{"unverified email", func(r *rig) { r.iss.SignIn(oidctest.Identity{Subject: "s", Email: "bob@example.com"}) }},
		{"another email", func(r *rig) {
			r.iss.SignIn(oidctest.Identity{Subject: "s", Email: "eve@example.com", EmailVerified: true})
		}},
		{"principal is not a person", func(r *rig) {
			r.si.Ledger = func() (kernel.Authority, error) {
				return kernel.Authority{"bob": {Roles: []string{"owner"}}}, nil
			}
		}},
		{"principal lacks the owner role", func(r *rig) {
			r.si.Ledger = func() (kernel.Authority, error) {
				return kernel.Authority{"bob": {Roles: []string{"operator"}, Person: true}}, nil
			}
		}},
		{"principal is unknown", func(r *rig) {
			r.si.Ledger = func() (kernel.Authority, error) { return kernel.Authority{}, nil }
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, ownerAuthority)
			c.setup(r)
			flow, q := r.login(t)
			rec := r.callback(q, flow)
			// The visitor signs in, but is bound to no principal.
			if rec.Code != http.StatusSeeOther || sessionOf(rec) == nil {
				t.Fatalf("callback: %d %s", rec.Code, rec.Body)
			}
			if _, ok, _ := r.store.Owner(); ok {
				t.Fatal("owner bound")
			}
			req := httptest.NewRequest("GET", "/", nil)
			req.AddCookie(sessionOf(rec))
			if got := r.si.Principal(req); got != "" {
				t.Fatalf("principal %q", got)
			}
		})
	}
}

func TestSignInSecondOwnerIsNotBound(t *testing.T) {
	r := newRig(t, ownerAuthority)
	flow, q := r.login(t)
	r.callback(q, flow)
	r.iss.SignIn(oidctest.Identity{Subject: "sub-2", Email: "bob@example.com", EmailVerified: true})
	flow, q = r.login(t)
	rec := r.callback(q, flow)
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(sessionOf(rec))
	if got := r.si.Principal(req); got != "" {
		t.Fatalf("a second account was bound as %q", got)
	}
}

func TestCallbackRefusals(t *testing.T) {
	cases := []struct {
		name string
		do   func(r *rig, flow *http.Cookie, q url.Values) (*http.Cookie, url.Values)
	}{
		{"missing state", func(r *rig, f *http.Cookie, q url.Values) (*http.Cookie, url.Values) {
			q.Del("state")
			return f, q
		}},
		{"repeated state", func(r *rig, f *http.Cookie, q url.Values) (*http.Cookie, url.Values) {
			q.Add("state", q.Get("state"))
			return f, q
		}},
		{"missing flow cookie", func(r *rig, f *http.Cookie, q url.Values) (*http.Cookie, url.Values) { return nil, q }},
		{"state differs from the cookie", func(r *rig, f *http.Cookie, q url.Values) (*http.Cookie, url.Values) {
			q.Set("state", "other")
			return f, q
		}},
		{"cookie of the state holds another state", func(r *rig, f *http.Cookie, q url.Values) (*http.Cookie, url.Values) {
			f.Name = FlowCookieName("other")
			q.Set("state", "other")
			return f, q
		}},
		{"unknown state", func(r *rig, f *http.Cookie, q url.Values) (*http.Cookie, url.Values) {
			f.Name, f.Value = FlowCookieName("forged"), "forged."+strings.SplitN(f.Value, ".", 2)[1]
			q.Set("state", "forged")
			return f, q
		}},
		{"cookie verifier differs", func(r *rig, f *http.Cookie, q url.Values) (*http.Cookie, url.Values) {
			f.Value = q.Get("state") + ".wrong"
			return f, q
		}},
		{"provider error", func(r *rig, f *http.Cookie, q url.Values) (*http.Cookie, url.Values) {
			q.Del("code")
			q.Set("error", "access_denied")
			return f, q
		}},
		{"missing code", func(r *rig, f *http.Cookie, q url.Values) (*http.Cookie, url.Values) {
			q.Del("code")
			return f, q
		}},
		{"unknown code", func(r *rig, f *http.Cookie, q url.Values) (*http.Cookie, url.Values) {
			q.Set("code", "nope")
			return f, q
		}},
		{"expired state", func(r *rig, f *http.Cookie, q url.Values) (*http.Cookie, url.Values) {
			r.si.Now = func() time.Time { return time.Now().Add(FlowTTL + time.Second) }
			return f, q
		}},
		{"nonce mismatch", func(r *rig, f *http.Cookie, q url.Values) (*http.Cookie, url.Values) {
			r.iss.Tamper("", func(c map[string]any) { c["nonce"] = "other" }, false)
			return f, q
		}},
		{"no auth_time", func(r *rig, f *http.Cookie, q url.Values) (*http.Cookie, url.Values) {
			r.iss.Tamper("", func(c map[string]any) { delete(c, "auth_time") }, false)
			return f, q
		}},
		{"stale auth_time", func(r *rig, f *http.Cookie, q url.Values) (*http.Cookie, url.Values) {
			r.iss.Tamper("", func(c map[string]any) { c["auth_time"] = time.Now().Add(-time.Hour).Unix() }, false)
			return f, q
		}},
		{"forged signature", func(r *rig, f *http.Cookie, q url.Values) (*http.Cookie, url.Values) {
			r.iss.Tamper("", nil, true)
			return f, q
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, ownerAuthority)
			flow, q := r.login(t)
			flow, q = c.do(r, flow, q)
			rec := r.callback(q, flow)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			if sessionOf(rec) != nil {
				t.Fatal("a refused sign-in started a session")
			}
			if _, ok, _ := r.store.Owner(); ok {
				t.Fatal("a refused sign-in bound the owner")
			}
			for _, ck := range rec.Result().Cookies() {
				if IsFlowCookie(ck.Name) && ck.MaxAge >= 0 {
					t.Fatal("flow cookie not spent")
				}
			}
		})
	}
}

func TestCallbackStateIsSingleUse(t *testing.T) {
	r := newRig(t, ownerAuthority)
	flow, q := r.login(t)
	if rec := r.callback(q, flow); rec.Code != http.StatusSeeOther {
		t.Fatal(rec.Code)
	}
	if rec := r.callback(q, flow); rec.Code != http.StatusBadRequest {
		t.Fatalf("replayed callback: %d", rec.Code)
	}
}

func TestLoginAndCallbackMethods(t *testing.T) {
	r := newRig(t, ownerAuthority)
	rec := httptest.NewRecorder()
	r.si.Login(rec, httptest.NewRequest("POST", LoginPath, nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatal(rec.Code)
	}
	rec = httptest.NewRecorder()
	r.si.Callback(rec, httptest.NewRequest("POST", CallbackPath, nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatal(rec.Code)
	}
}

func TestLoginProviderDown(t *testing.T) {
	r := newRig(t, ownerAuthority)
	r.iss.Close()
	rec := httptest.NewRecorder()
	r.si.Login(rec, httptest.NewRequest("GET", LoginPath, nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestPrincipalIgnoresBadSessions(t *testing.T) {
	r := newRig(t, ownerAuthority)
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: SessionPrefix + strings.Repeat("0", 64)})
	if got := r.si.Principal(req); got != "" {
		t.Fatal(got)
	}
}

func TestVerifyAlgorithms(t *testing.T) {
	cases := []struct {
		name    string
		alg     string
		claims  func(map[string]any)
		wantErr string
	}{
		{name: "RS256", alg: "RS256"},
		{name: "ES256", alg: "ES256"},
		{name: "alg none", alg: "none", wantErr: "is not RS256 or ES256"},
		{name: "HS256", alg: "HS256", wantErr: "is not RS256 or ES256"},
		{name: "other issuer", claims: func(c map[string]any) { c["iss"] = "https://evil" }, wantErr: "issuer"},
		{name: "other audience", claims: func(c map[string]any) { c["aud"] = "other" }, wantErr: "audience"},
		{name: "several audiences without azp", claims: func(c map[string]any) { c["aud"] = []string{clientID, "other"} }, wantErr: "azp"},
		{name: "several audiences with azp", claims: func(c map[string]any) {
			c["aud"] = []string{clientID, "other"}
			c["azp"] = clientID
		}},
		{name: "expired", claims: func(c map[string]any) { c["exp"] = time.Now().Add(-time.Minute).Unix() }, wantErr: "expired"},
		{name: "no expiry", claims: func(c map[string]any) { delete(c, "exp") }, wantErr: "expired"},
		{name: "no subject", claims: func(c map[string]any) { c["sub"] = "" }, wantErr: "subject"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, ownerAuthority)
			r.iss.Tamper(c.alg, c.claims, false)
			flow, q := r.login(t)
			_ = flow
			// Exchange and verify directly, as the callback does.
			ctx := context.Background()
			verifier := strings.SplitN(flow.Value, ".", 2)[1]
			raw, err := r.rp.Exchange(ctx, q.Get("code"), verifier, base+CallbackPath)
			if err != nil {
				t.Fatal(err)
			}
			nonce := r.iss.LastAuthorize().Get("nonce")
			claims, err := r.rp.Verify(ctx, raw, nonce, time.Now().Add(-time.Minute))
			if c.wantErr == "" {
				if err != nil || claims.Subject != "sub-1" || claims.Email != "Bob@Example.com" || !claims.Verified() {
					t.Fatalf("%+v %v", claims, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("error %v, want %q", err, c.wantErr)
			}
		})
	}
}

func TestVerifyMalformedTokens(t *testing.T) {
	r := newRig(t, ownerAuthority)
	for _, raw := range []string{"", "a.b", "a.b.c.d", "!!.!!.!!", "e30.e30.e30"} {
		if _, err := r.rp.Verify(context.Background(), raw, "n", time.Now()); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestExchangeRefusals(t *testing.T) {
	r := newRig(t, ownerAuthority)
	_, q := r.login(t)
	ctx := context.Background()
	if _, err := r.rp.Exchange(ctx, q.Get("code"), "wrong-verifier", base+CallbackPath); err == nil {
		t.Error("exchange with a wrong PKCE verifier succeeded")
	}
	bad := &RP{Issuer: r.rp.Issuer, ClientID: clientID, ClientSecret: "wrong"}
	if _, err := bad.Exchange(ctx, q.Get("code"), "v", base+CallbackPath); err == nil {
		t.Error("exchange with a wrong client secret succeeded")
	}
}

func TestDiscover(t *testing.T) {
	r := newRig(t, ownerAuthority)
	p, err := r.rp.Discover(context.Background())
	if err != nil || p.Issuer != r.iss.URL || p.TokenEndpoint == "" || p.JWKSURI == "" || p.AuthorizationEndpoint == "" {
		t.Fatalf("%+v %v", p, err)
	}
	other := &RP{Issuer: r.iss.URL + "/", ClientID: clientID}
	if _, err := other.Discover(context.Background()); err == nil {
		t.Error("a discovery document for another issuer was accepted")
	}
	if _, err := (&RP{Issuer: "http://127.0.0.1:1"}).Discover(context.Background()); err == nil {
		t.Error("unreachable issuer discovered")
	}
}

func TestIDClaimsVerified(t *testing.T) {
	for raw, want := range map[string]bool{`true`: true, `"true"`: true, `false`: false, `"false"`: false, ``: false, `1`: false} {
		c := IDClaims{EmailVerified: []byte(raw)}
		if got := c.Verified(); got != want {
			t.Errorf("email_verified %s = %v, want %v", raw, got, want)
		}
	}
}

// Story 01c AC3: only a present, non-empty claims_supported without
// auth_time lets iat stand in for it.
func TestProviderIATFreshness(t *testing.T) {
	for _, c := range []struct {
		claims []string
		want   bool
	}{
		{nil, false},
		{[]string{}, false},
		{[]string{"sub", "auth_time", "iat"}, false},
		{oidctest.ClerkClaimsSupported, true},
	} {
		if got := (&Provider{ClaimsSupported: c.claims}).IATFreshness(); got != c.want {
			t.Errorf("claims_supported %v: %v, want %v", c.claims, got, c.want)
		}
	}
}
