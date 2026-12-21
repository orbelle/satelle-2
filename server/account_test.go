package server_test

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

func (e *env) post(path string, session *http.Cookie, origin string, form url.Values) (*http.Response, string) {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.ts.URL+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if origin == e.ts.URL {
		e.t.Fatalf("POST %s: a form from this server's page is sent by e.submit, which sends the Origin a browser derives", path)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if session != nil {
		req.AddCookie(session)
	}
	resp := e.do(req)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(body)
}

func (e *env) pageCSRF(path string, session *http.Cookie) string {
	e.t.Helper()
	resp, body := e.get(path, nil, session)
	m := csrfField.FindStringSubmatch(body)
	if resp.StatusCode != 200 || m == nil {
		e.t.Fatalf("GET %s: %s %s", path, resp.Status, body)
	}
	return m[1]
}

func (e *env) live(session *http.Cookie) bool {
	_, err := e.srv.Store.Session(session.Value)
	return err == nil
}

func TestSignedOutPageAC1(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	resp, body := e.get("/", nil)
	if resp.StatusCode != 200 || !strings.Contains(body, `<a href="/sign-in">Sign in</a>`) || !strings.Contains(body, "hub of a Satelle factory") {
		t.Fatalf("AC1: signed-out page: %s\n%s", resp.Status, body)
	}
	if strings.Contains(body, `href=""`) || strings.Contains(body, "About Satelle") {
		t.Errorf("AC1: no site is configured but a site link is shown:\n%s", body)
	}
	if strings.Contains(body, "Signed in") {
		t.Errorf("AC1: signed-out page says signed in:\n%s", body)
	}

	for _, id := range []oidctest.Identity{bob, alice} {
		if resp, _ := e.get("/", nil, e.session(id)); resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/f" {
			t.Errorf("AC1: a signed-in browser at / = %s %q, want a redirect to /f", resp.Status, resp.Header.Get("Location"))
		}
	}

	sited := newEnv(t, volume(t), func(c *server.Config) { c.SiteURL = "https://satelle.dev/" })
	_, body = sited.get("/", nil)
	if !strings.Contains(body, `<a href="https://satelle.dev">`) {
		t.Errorf("AC1: the site link is missing:\n%s", body)
	}
}

func TestSiteURLSettingAC1(t *testing.T) {
	if got, err := server.Site(""); got != "" || err != nil {
		t.Errorf("AC1: unset site = %q, %v", got, err)
	}
	for raw, want := range map[string]string{"https://satelle.dev": "https://satelle.dev", "https://satelle.dev/": "https://satelle.dev", "http://127.0.0.1:8080": "http://127.0.0.1:8080"} {
		if got, err := server.Site(raw); got != want || err != nil {
			t.Errorf("AC1: Site(%q) = %q, %v", raw, got, err)
		}
	}
	for _, raw := range []string{"http://satelle.dev", "https://satelle.dev/docs", "https://u:p@satelle.dev", "https://satelle.dev?x=1", "https://satelle.dev#x", "satelle.dev", "ftp://satelle.dev"} {
		if _, err := server.Site(raw); err == nil || !strings.Contains(err.Error(), "SATELLE_SERVER_SITE_URL") {
			t.Errorf("AC1: Site(%q) = %v, want an error naming SATELLE_SERVER_SITE_URL", raw, err)
		}
	}
	e := newEnv(t, volume(t), nil)
	if _, err := e.start(func(c *server.Config) { c.SiteURL = "https://satelle.dev/path" }); err == nil || !strings.Contains(err.Error(), "SATELLE_SERVER_SITE_URL") {
		t.Errorf("AC1: a malformed site URL starts the server: %v", err)
	}
	cfg := server.FromEnv(func(k string) string {
		if k == "SATELLE_SERVER_SITE_URL" {
			return " https://satelle.dev "
		}
		return ""
	})
	if cfg.SiteURL != "https://satelle.dev" {
		t.Errorf("AC1: FromEnv SiteURL = %q", cfg.SiteURL)
	}
}

func (e *env) signInFrom(id oidctest.Identity, path string) *http.Response {
	e.t.Helper()
	resp, _ := e.get(path, nil)
	if resp.StatusCode != http.StatusFound {
		e.t.Fatalf("GET %s: %s", path, resp.Status)
	}
	login, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || login.Path != auth.LoginPath {
		e.t.Fatalf("GET %s redirected to %q", path, resp.Header.Get("Location"))
	}
	callback, flow := e.beginNext(id, login.Query().Get("next"))
	back, _ := e.get(callback, nil, flow)
	return back
}

func TestSignInReturnPathAC2AC8(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	resp, _ := e.get("/sign-in?next=/f/x", nil)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != auth.LoginPath+"?next=%2Ff%2Fx" {
		t.Fatalf("AC2: /sign-in?next=/f/x = %s %q", resp.Status, resp.Header.Get("Location"))
	}
	back := e.signInFrom(bob, "/sign-in?next=/f/x")
	if back.StatusCode != http.StatusSeeOther || back.Header.Get("Location") != "/f/x" {
		t.Errorf("AC2: the callback returned to %q (%s)", back.Header.Get("Location"), back.Status)
	}
	for _, next := range []string{"/auth/login", "/sign-in", "/sign-out", "/oauth/authorize?client_id=x", "/f/../oauth/authorize", "//evil.example", "https://evil.example"} {
		path := "/sign-in?next=" + url.QueryEscape(next)
		if back := e.signInFrom(bob, path); back.Header.Get("Location") != auth.DefaultReturn {
			t.Errorf("AC2/AC8: %s returned to %q", path, back.Header.Get("Location"))
		}
	}
	for _, next := range []string{"//evil.example", "https://evil.example"} {
		callback, flow := e.beginNext(bob, next)
		if back, _ := e.get(callback, nil, flow); back.Header.Get("Location") != auth.DefaultReturn {
			t.Errorf("AC2: /auth/login?next=%s returned to %q", next, back.Header.Get("Location"))
		}
	}
	bobS := e.session(bob)
	if resp, _ := e.get("/sign-in?next=/account/connections", nil, bobS); resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/account/connections" {
		t.Errorf("AC2: a signed-in browser at /sign-in went to %q", resp.Header.Get("Location"))
	}
}

func TestSignOutAC3(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	for _, id := range []oidctest.Identity{bob, alice} {
		session := e.session(id)
		resp, body := e.get(auth.SignOutPath, nil, session)
		if resp.StatusCode != 200 || !strings.Contains(body, `method="post" action="/sign-out"`) || !e.live(session) {
			t.Fatalf("AC3: GET /sign-out for %s: %s live=%v\n%s", id.Subject, resp.Status, e.live(session), body)
		}
		csrf := e.pageCSRF(auth.SignOutPath, session)
		for name, c := range map[string]struct {
			origin string
			form   url.Values
		}{
			"no Origin":    {"", url.Values{"csrf": {csrf}}},
			"other Origin": {"https://evil.test", url.Values{"csrf": {csrf}}},
		} {
			if resp, _ := e.post(auth.SignOutPath, session, c.origin, c.form); resp.StatusCode != 403 || !e.live(session) {
				t.Errorf("AC3: %s for %s: %s live=%v", name, id.Subject, resp.Status, e.live(session))
			}
		}
		for name, form := range map[string]url.Values{"no CSRF token": {"csrf": nil}, "wrong CSRF": {"csrf": {"x" + csrf}}} {
			if resp, _ := e.submit(session, auth.SignOutPath, auth.SignOutPath, form); resp.StatusCode != 403 || !e.live(session) {
				t.Errorf("AC3: %s for %s: %s live=%v", name, id.Subject, resp.Status, e.live(session))
			}
		}
		resp, _ = e.submit(session, auth.SignOutPath, auth.SignOutPath, nil)
		cleared := cookie(resp, auth.SessionCookie)
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" || cleared == nil || cleared.MaxAge >= 0 || cleared.Value != "" {
			t.Fatalf("AC3: sign-out for %s: %s %q %+v", id.Subject, resp.Status, resp.Header.Get("Location"), cleared)
		}
		if e.live(session) {
			t.Errorf("AC3: the session of %s is still live in the store", id.Subject)
		}
		if _, body := e.get("/", nil, session); !strings.Contains(body, `<a href="/sign-in">Sign in</a>`) || strings.Contains(body, "Signed in") {
			t.Errorf("AC3: the old cookie of %s still signs in:\n%s", id.Subject, body)
		}
	}
}

func TestConnectionsAC4(t *testing.T) {
	e := newDeviceEnv(t)
	bobS := e.session(bob)
	bobAcct, carolAcct := auth.AccountKey(namespace, bob.Subject), auth.AccountKey(namespace, carol.Subject)
	laptop, err := e.srv.Store.IssueGrant(bobAcct, auth.KindPerson, "bob-laptop")
	if err != nil {
		t.Fatal(err)
	}
	nucCredential, err := e.srv.Store.IssueDeviceToken(bobAcct, "worker", "nuc-agents", auth.DeviceGrantTTL)
	if err != nil {
		t.Fatal(err)
	}
	nuc := e.signedDevice(nucCredential)
	carols, err := e.srv.Store.IssueGrant(carolAcct, auth.KindPerson, "carol-box")
	if err != nil {
		t.Fatal(err)
	}
	resp, body := e.get(auth.ConnectionsPath, nil, bobS)
	for _, want := range []string{"bob-laptop", "nuc-agents", "CLI", "device", "Last used", "?revoke=" + laptop.Grant.ID} {
		if resp.StatusCode != 200 || !strings.Contains(body, want) {
			t.Errorf("AC4: the connections page lacks %q: %s\n%s", want, resp.Status, body)
		}
	}
	if strings.Contains(body, "carol-box") || strings.Contains(body, carols.Grant.ID) {
		t.Errorf("AC4: another account's grant is listed:\n%s", body)
	}
	if strings.Contains(body, "<form") {
		t.Errorf("AC4: the list revokes without a confirmation page:\n%s", body)
	}

	revokeLaptop := auth.ConnectionsPath + "?revoke=" + laptop.Grant.ID
	csrf := e.pageCSRF(revokeLaptop, bobS)
	if status, _ := e.bearer("/v1/snapshot", laptop.AccessToken); status != 200 {
		t.Fatalf("AC4: the CLI grant before revoking: %d", status)
	}
	if resp, _ := e.get(auth.ConnectionsPath+"?revoke="+carols.Grant.ID, nil, bobS); resp.StatusCode != 404 {
		t.Errorf("AC4: confirming another account's grant: %s", resp.Status)
	}
	if resp, _ := e.submit(bobS, revokeLaptop, auth.ConnectionsPath, url.Values{"grant": {carols.Grant.ID}}); resp.StatusCode != 404 {
		t.Errorf("AC4: revoking another account's grant: %s", resp.Status)
	}
	if status, _ := e.bearer("/v1/snapshot", carols.AccessToken); status != 200 {
		t.Errorf("AC4: another account's grant changed: %d", status)
	}
	for name, c := range map[string]struct {
		origin string
		form   url.Values
	}{
		"no Origin":    {"", url.Values{"csrf": {csrf}, "grant": {laptop.Grant.ID}}},
		"other Origin": {"https://evil.test", url.Values{"csrf": {csrf}, "grant": {laptop.Grant.ID}}},
	} {
		if resp, _ := e.post(auth.ConnectionsPath, bobS, c.origin, c.form); resp.StatusCode != 403 {
			t.Errorf("AC4: %s: %s", name, resp.Status)
		}
	}
	for name, form := range map[string]url.Values{"no CSRF": {"csrf": nil}, "wrong CSRF": {"csrf": {"x"}}} {
		if resp, _ := e.submit(bobS, revokeLaptop, auth.ConnectionsPath, form); resp.StatusCode != 403 {
			t.Errorf("AC4: %s: %s", name, resp.Status)
		}
	}
	if status, _ := e.bearer("/v1/snapshot", laptop.AccessToken); status != 200 {
		t.Fatalf("AC4: a refused revoke changed the grant: %d", status)
	}

	resp, _ = e.submit(bobS, revokeLaptop, auth.ConnectionsPath, nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != auth.ConnectionsPath {
		t.Fatalf("AC4: revoke: %s %q", resp.Status, resp.Header.Get("Location"))
	}
	if status, _ := e.bearer("/v1/snapshot", laptop.AccessToken); status != 401 {
		t.Errorf("AC4: the revoked CLI grant's next call: %d", status)
	}
	if _, err := e.srv.Store.Refresh(laptop.RefreshToken); err == nil {
		t.Error("AC4: the revoked CLI grant still refreshes")
	}

	grants, err := e.srv.Store.AccountGrants(bobAcct)
	if err != nil || len(grants) != 1 || grants[0].Kind != auth.KindDevice {
		t.Fatalf("AC4: grants after revoking: %+v %v", grants, err)
	}
	if status, _ := e.bearer("/v1/snapshot", nuc); status != 200 {
		t.Fatalf("AC4: the device grant before revoking: %d", status)
	}
	if resp, _ := e.submit(bobS, auth.ConnectionsPath+"?revoke="+grants[0].ID, auth.ConnectionsPath, nil); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("AC4: revoke device: %s", resp.Status)
	}
	if status, _ := e.bearer("/v1/snapshot", nuc); status != 401 {
		t.Errorf("AC4: the revoked device grant's next call: %d", status)
	}
	if _, body := e.get(auth.ConnectionsPath, nil, bobS); !strings.Contains(body, "no connections") {
		t.Errorf("AC4: the page after revoking both:\n%s", body)
	}
}

func TestConnectionsNeedSignInAC5(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	resp, _ := e.get(auth.ConnectionsPath, nil)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/sign-in?next=%2Faccount%2Fconnections" {
		t.Fatalf("AC5: %s %q", resp.Status, resp.Header.Get("Location"))
	}
	back := e.signInFrom(bob, resp.Header.Get("Location"))
	if back.StatusCode != http.StatusSeeOther || back.Header.Get("Location") != auth.ConnectionsPath {
		t.Errorf("AC5: sign-in returned to %q", back.Header.Get("Location"))
	}
	grant, err := e.srv.Store.IssueGrant(auth.AccountKey(namespace, bob.Subject), auth.KindPerson, "bob-laptop")
	if err != nil {
		t.Fatal(err)
	}
	_, page := e.open(cookie(back, auth.SessionCookie), auth.ConnectionsPath+"?revoke="+grant.Grant.ID)
	if sent := e.browser(nil).Submit(page, auth.ConnectionsPath, nil); sent.Status != 403 {
		t.Errorf("AC5: a POST without a session: %d", sent.Status)
	}
	if status, _ := e.bearer("/v1/snapshot", grant.AccessToken); status != 200 {
		t.Errorf("AC5: a POST without a session revoked the grant: %d", status)
	}
}

func TestHeaderOnEveryPageAC6(t *testing.T) {
	e := newDeviceEnv(t)
	bobS := e.session(bob)
	for _, path := range []string{"/f", auth.SignOutPath, auth.ConnectionsPath, auth.DevicePath, auth.InvitePath} {
		resp, body := e.get(path, nil, bobS)
		for _, want := range []string{`<a href="/account/connections"`, `<a href="/sign-out"`, `class="site-header"`, "/static/css/tokens."} {
			if resp.StatusCode != 200 || !strings.Contains(body, want) {
				t.Errorf("AC6: %s lacks %q: %s", path, want, resp.Status)
			}
		}
		if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("AC6: %s Content-Security-Policy %q", path, csp)
		}
	}
	for _, path := range []string{"/", auth.SignOutPath, auth.DevicePath, auth.InvitePath} {
		_, body := e.get(path, nil)
		if strings.Contains(body, `href="/sign-out"`) || strings.Contains(body, `href="/account/connections"`) || !strings.Contains(body, `class="site-header"`) {
			t.Errorf("AC6: signed-out %s shows the signed-in header", path)
		}
	}
}

func checkSetCookies(t *testing.T, step string, resp *http.Response) int {
	t.Helper()
	n := 0
	for _, raw := range resp.Header.Values("Set-Cookie") {
		n++
		low := strings.ToLower(raw)
		if strings.Contains(low, "domain=") || !strings.Contains(low, "; secure") || !strings.Contains(low, "; httponly") || !strings.Contains(low, "; samesite=lax") {
			t.Errorf("AC7: %s sent Set-Cookie %q", step, raw)
		}
	}
	return n
}

func TestCookiesAndSameSiteOriginAC7(t *testing.T) {
	e := newDeviceEnv(t)
	e.iss.SignIn(bob)
	resp, _ := e.get(auth.LoginPath, nil)
	n := checkSetCookies(t, "login", resp)
	req, _ := http.NewRequest("GET", resp.Header.Get("Location"), nil)
	back := e.do(req)
	back.Body.Close()
	u, _ := url.Parse(back.Header.Get("Location"))
	resp, _ = e.get(u.RequestURI(), nil, flowCookieOf(resp))
	n += checkSetCookies(t, "callback", resp)
	session := cookie(resp, auth.SessionCookie)
	if session == nil {
		t.Fatal("no session")
	}

	grant, err := e.srv.Store.IssueGrant(auth.AccountKey(namespace, bob.Subject), auth.KindPerson, "bob-laptop")
	if err != nil {
		t.Fatal(err)
	}
	signOutCSRF := e.pageCSRF(auth.SignOutPath, session)
	connCSRF := e.pageCSRF(auth.ConnectionsPath+"?revoke="+grant.Grant.ID, session)
	if resp, _ := e.post(auth.SignOutPath, session, "https://satelle.dev", url.Values{"csrf": {signOutCSRF}}); resp.StatusCode != 403 || !e.live(session) || resp.Header.Get("Set-Cookie") != "" {
		t.Errorf("AC7: a same-site POST /sign-out: %s live=%v", resp.Status, e.live(session))
	}
	if resp, _ := e.post(auth.ConnectionsPath, session, "https://satelle.dev", url.Values{"csrf": {connCSRF}, "grant": {grant.Grant.ID}}); resp.StatusCode != 403 {
		t.Errorf("AC7: a same-site POST /account/connections: %s", resp.Status)
	}
	if status, _ := e.bearer("/v1/snapshot", grant.AccessToken); status != 200 {
		t.Errorf("AC7: a same-site POST changed the grant: %d", status)
	}

	resp, _ = e.submit(session, auth.SignOutPath, auth.SignOutPath, nil)
	n += checkSetCookies(t, "sign-out", resp)
	if n < 4 {
		t.Errorf("AC7: only %d Set-Cookie headers inspected", n)
	}
	if e.live(session) {
		t.Error("AC7: sign-out left the session live")
	}
}
