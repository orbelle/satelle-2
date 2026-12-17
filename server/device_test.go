package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

var carol = oidctest.Identity{Subject: "sub-carol", Email: "carol@example.com", EmailVerified: true}

// deviceVolume is volume with a second agent principal, grok.
func deviceVolume(t *testing.T) string {
	t.Helper()
	data := volume(t)
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "grok", kernel.Principal{Roles: []string{"worker"}}); err != nil {
		t.Fatal(err)
	}
	return data
}

// newDeviceEnv serves deviceVolume with bob bound as owner (by signing in)
// and carol, a person without role owner, bound as an invitation would.
func newDeviceEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t, deviceVolume(t), nil)
	e.bind(carol, "carol")
	return e
}

// bind writes the binding of id's account to principal.
func (e *env) bind(id oidctest.Identity, principal string) {
	e.t.Helper()
	acct := auth.AccountKey(namespace, id.Subject)
	b, _ := json.Marshal(auth.Binding{Account: acct, Principal: principal, Created: time.Now().UTC()})
	if err := os.WriteFile(filepath.Join(e.data, "auth", "bindings", acct+".json"), b, 0o600); err != nil {
		e.t.Fatal(err)
	}
}

// session signs id in in a browser and returns its session cookie.
func (e *env) session(id oidctest.Identity) *http.Cookie {
	e.t.Helper()
	resp := e.signIn(id)
	c := cookie(resp, auth.SessionCookie)
	if c == nil {
		e.t.Fatalf("sign-in as %s set no session: %s\n%s", id.Subject, resp.Status, e.logs.String())
	}
	return c
}

func (e *env) postForm(path string, form url.Values) (int, map[string]any) {
	e.t.Helper()
	resp, err := http.PostForm(e.ts.URL+path, form)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		e.t.Fatalf("%s reply %s: %s", path, resp.Status, body)
	}
	return resp.StatusCode, out
}

// deviceRequest asks for a device code for principal ("" for the approving
// person's own) from host.
func (e *env) deviceRequest(principal, host string) (string, string) {
	e.t.Helper()
	form := url.Values{"client_id": {"satelle-cli"}, "resource": {e.ts.URL + "/v1"}, "host": {host}}
	if principal != "" {
		form.Set("principal", principal)
	}
	status, out := e.postForm(auth.DeviceAuthorizationPath, form)
	device, _ := out["device_code"].(string)
	user, _ := out["user_code"].(string)
	if status != 200 || device == "" || user == "" {
		e.t.Fatalf("device authorization: %d %v", status, out)
	}
	return device, user
}

func (e *env) poll(device string) (int, map[string]any) {
	e.t.Helper()
	return e.postForm(auth.TokenPath, url.Values{"grant_type": {auth.DeviceGrantType}, "device_code": {device}, "client_id": {"satelle-cli"}})
}

var csrfField = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

// csrf reads the session's CSRF token from the code form at GET /device.
func (e *env) csrf(session *http.Cookie) string {
	e.t.Helper()
	resp, body := e.get(auth.DevicePath, nil, session)
	m := csrfField.FindStringSubmatch(body)
	if resp.StatusCode != 200 || m == nil {
		e.t.Fatalf("GET /device: %s %s", resp.Status, body)
	}
	return m[1]
}

// devicePost posts form to /device with the session and Origin origin
// ("" for none).
func (e *env) devicePost(session *http.Cookie, origin string, form url.Values) (int, string) {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.ts.URL+auth.DevicePath, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if session != nil {
		req.AddCookie(session)
	}
	resp := e.do(req)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, string(body)
}

// decide posts a code with a decision ("" only looks it up) as a browser
// on <base> would.
func (e *env) decide(session *http.Cookie, code, decision string) (int, string) {
	e.t.Helper()
	form := url.Values{"csrf": {e.csrf(session)}, "user_code": {code}}
	if decision != "" {
		form.Set("decision", decision)
	}
	return e.devicePost(session, e.ts.URL, form)
}

func errorOf(out map[string]any) string { s, _ := out["error"].(string); return s }

// AC1: the device authorization endpoint (RFC 8628) returns a device code,
// a user code, <base>/device, expires_in and interval; the metadata names
// it; polls answer authorization_pending, and slow_down when faster than
// the interval. Malformed requests are refused.
func TestDeviceAuthorization(t *testing.T) {
	e := newDeviceEnv(t)
	resp, body := e.get(auth.ServerMetadataPath, nil)
	var as struct {
		Device string   `json:"device_authorization_endpoint"`
		Grants []string `json:"grant_types_supported"`
	}
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &as) != nil || as.Device != e.ts.URL+auth.DeviceAuthorizationPath || !strings.Contains(strings.Join(as.Grants, " "), auth.DeviceGrantType) {
		t.Fatalf("AC1: metadata %s %s", resp.Status, body)
	}
	form := url.Values{"client_id": {"satelle-cli"}, "resource": {e.ts.URL + "/v1"}, "host": {"nuc-agents"}, "principal": {"worker"}}
	status, out := e.postForm(auth.DeviceAuthorizationPath, form)
	if status != 200 {
		t.Fatalf("AC1: device authorization %d %v", status, out)
	}
	if out["verification_uri"] != e.ts.URL+"/device" || out["expires_in"] != float64(600) || out["interval"] != float64(5) {
		t.Errorf("AC1: device authorization reply %v", out)
	}
	if code, _ := out["user_code"].(string); !regexp.MustCompile(`^[BCDFGHJKLMNPQRSTVWXZ]{4}-[BCDFGHJKLMNPQRSTVWXZ]{4}$`).MatchString(code) {
		t.Errorf("AC1: user code %q", code)
	}
	if _, ok := out["verification_uri_complete"]; ok {
		t.Error("AC1: the user code travels in a URL")
	}
	device := out["device_code"].(string)
	if status, out := e.poll(device); status != 400 || errorOf(out) != "authorization_pending" {
		t.Errorf("AC1: first poll %d %v", status, out)
	}
	if status, out := e.poll(device); status != 400 || errorOf(out) != "slow_down" {
		t.Errorf("AC1: a poll faster than the interval: %d %v", status, out)
	}
	e.offset.Add(int64(11 * time.Second)) // the interval grew by 5s to 10s
	if status, out := e.poll(device); status != 400 || errorOf(out) != "authorization_pending" {
		t.Errorf("AC1: a poll after the interval: %d %v", status, out)
	}
	for name, edit := range map[string]func(url.Values){
		"unknown client":   func(f url.Values) { f.Set("client_id", "other") },
		"other resource":   func(f url.Values) { f.Set("resource", "https://elsewhere.test/v1") },
		"no host label":    func(f url.Values) { f.Del("host") },
		"control in host":  func(f url.Values) { f.Set("host", "box\nevil") },
		"long host label":  func(f url.Values) { f.Set("host", strings.Repeat("h", 65)) },
		"bad principal":    func(f url.Values) { f.Set("principal", "../bob") },
		"repeated param":   func(f url.Values) { f.Add("host", "again") },
		"no resource sent": func(f url.Values) { f.Del("resource") },
	} {
		f := url.Values{}
		for k, v := range form {
			f[k] = append([]string(nil), v...)
		}
		edit(f)
		if status, out := e.postForm(auth.DeviceAuthorizationPath, f); status != 400 {
			t.Errorf("AC1: %s: %d %v", name, status, out)
		}
	}
	if resp, _ := e.get(auth.DeviceAuthorizationPath, nil); resp.StatusCode != 405 {
		t.Errorf("AC1: GET device authorization: %s", resp.Status)
	}
	if status, out := e.poll("sddc_" + strings.Repeat("0", 64)); status != 400 || errorOf(out) != "invalid_grant" {
		t.Errorf("AC1: unknown device code: %d %v", status, out)
	}
}

// AC2: /device signs a browser in and back; a signed-in person who enters
// the code sees the host label, the principal asked for, Approve and Deny;
// only a POST with the session's CSRF token and Origin <base> looks up,
// approves or denies, never a GET.
func TestDevicePage(t *testing.T) {
	e := newDeviceEnv(t)
	resp, body := e.get(auth.DevicePath, nil)
	if resp.StatusCode != 200 || !strings.Contains(body, `href="/auth/login?next=/device"`) {
		t.Fatalf("AC2: anonymous /device: %s %s", resp.Status, body)
	}
	// Sign-in from the device page returns to it.
	callback, flow := e.beginNext(bob, auth.DevicePath)
	resp, _ = e.get(callback, nil, flow)
	session := cookie(resp, auth.SessionCookie)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != auth.DevicePath || session == nil {
		t.Fatalf("AC2: sign-in from /device returned to %q (%s)", resp.Header.Get("Location"), resp.Status)
	}
	other, unbound := e.session(bob), e.session(alice)
	device, code := e.deviceRequest("worker", "nuc-agents")
	csrf := e.csrf(session)

	// GET never acts, whatever its query.
	for _, q := range []string{"?user_code=" + code + "&decision=approve&csrf=" + csrf, "?user_code=" + code + "&decision=deny"} {
		if resp, body := e.get(auth.DevicePath+q, map[string]string{"Origin": e.ts.URL}, session); resp.StatusCode != 200 || strings.Contains(body, "nuc-agents") {
			t.Errorf("AC2: GET %s: %s %s", q, resp.Status, body)
		}
	}
	if status, out := e.poll(device); status != 400 || errorOf(out) != "authorization_pending" {
		t.Fatalf("AC2: after GETs the request is %d %v", status, out)
	}
	e.offset.Add(int64(6 * time.Second)) // poll at the interval
	approve := url.Values{"csrf": {csrf}, "user_code": {code}, "decision": {"approve"}}
	for name, c := range map[string]struct {
		origin string
		form   url.Values
		ses    *http.Cookie
		status int
	}{
		"no Origin":      {"", approve, session, 403},
		"other Origin":   {"https://evil.test", approve, session, 403},
		"null Origin":    {"null", approve, session, 403},
		"no CSRF token":  {e.ts.URL, url.Values{"user_code": {code}, "decision": {"approve"}}, session, 403},
		"wrong CSRF":     {e.ts.URL, url.Values{"csrf": {"x" + csrf}, "user_code": {code}, "decision": {"approve"}}, session, 403},
		"no session":     {e.ts.URL, approve, nil, 401},
		"other session":  {e.ts.URL, approve, other, 403},
		"repeated CSRF":  {e.ts.URL, url.Values{"csrf": {csrf, csrf}, "user_code": {code}, "decision": {"approve"}}, session, 403},
		"unknown action": {e.ts.URL, url.Values{"csrf": {csrf}, "user_code": {code}, "decision": {"maybe"}}, session, 400},
	} {
		if status, body := e.devicePost(c.ses, c.origin, c.form); status != c.status {
			t.Errorf("AC2: %s: %d, want %d: %s", name, status, c.status, body)
		}
	}
	if status, out := e.poll(device); status != 400 || errorOf(out) != "authorization_pending" {
		t.Fatalf("AC2: after refused POSTs the request is %d %v", status, out)
	}
	// The code is entered as typed: lower case, without the dash.
	status, body := e.decide(session, strings.ToLower(strings.ReplaceAll(code, "-", "")), "")
	for _, want := range []string{"nuc-agents", "<strong>worker</strong>", `value="approve"`, `value="deny"`, `method="post"`} {
		if status != 200 || !strings.Contains(body, want) {
			t.Errorf("AC2: confirm page lacks %q: %d %s", want, status, body)
		}
	}
	if strings.Contains(body, "action=\"/device?") {
		t.Error("AC2: the code travels in a URL")
	}
	if status, body := e.decide(session, code, "approve"); status != 200 || !strings.Contains(body, "Approved") {
		t.Fatalf("AC2: approve: %d %s", status, body)
	}
	status, out := e.poll(device)
	if status != 200 || out["principal"] != "worker" || out["kind"] != "device" || out["host"] != "nuc-agents" {
		t.Fatalf("AC2: poll after approval: %d %v", status, out)
	}
	if status, out := e.poll(device); status != 400 || errorOf(out) != "invalid_grant" {
		t.Errorf("AC2: a device code redeemed twice: %d %v", status, out)
	}
	// The page is framed by nobody and posts only to itself.
	resp, _ = e.get(auth.DevicePath, nil, session)
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "form-action 'self'") {
		t.Errorf("AC2: Content-Security-Policy %q", csp)
	}
	// An account bound to no principal approves nothing.
	if resp, _ := e.get(auth.DevicePath, nil, unbound); resp.StatusCode != 403 {
		t.Errorf("AC2: unbound account at /device: %s", resp.Status)
	}
}

// beginNext starts a browser sign-in from /auth/login?next=next.
func (e *env) beginNext(id oidctest.Identity, next string) (string, *http.Cookie) {
	e.t.Helper()
	e.iss.SignIn(id)
	resp, _ := e.get(auth.LoginPath+"?next="+url.QueryEscape(next), nil)
	flow := cookie(resp, auth.FlowCookie)
	if resp.StatusCode != http.StatusFound || flow == nil {
		e.t.Fatalf("login: %s", resp.Status)
	}
	req, _ := http.NewRequest("GET", resp.Header.Get("Location"), nil)
	back := e.do(req)
	back.Body.Close()
	u, err := url.Parse(back.Header.Get("Location"))
	if err != nil || u.Path != auth.CallbackPath {
		e.t.Fatalf("authorize redirected to %q", back.Header.Get("Location"))
	}
	return u.RequestURI(), flow
}

// AC4: a person without role owner approves only their own principal;
// nobody, an owner included, approves another person's; only an owner
// approves an agent principal. A refused approval leaves the request
// pending. AC7 (server): a request with no principal is for the approving
// person's own.
func TestDeviceApprovalRules(t *testing.T) {
	e := newDeviceEnv(t)
	bobS, carolS := e.session(bob), e.session(carol)
	for _, c := range []struct {
		name, approver, asked, want string
		ses                         *http.Cookie
	}{
		{"carol for agent worker", "carol", "worker", "", carolS},
		{"carol for person bob", "carol", "bob", "", carolS},
		{"owner bob for person carol", "bob", "carol", "", bobS},
		{"bob for a principal not on the ledger", "bob", "nobody", "", bobS},
		{"carol for herself", "carol", "carol", "carol", carolS},
		{"carol with no principal asked", "carol", "", "carol", carolS},
		{"owner bob for agent worker", "bob", "worker", "worker", bobS},
		{"owner bob for himself", "bob", "", "bob", bobS},
	} {
		device, code := e.deviceRequest(c.asked, "box")
		status, body := e.decide(c.ses, code, "approve")
		if c.want == "" {
			if status != 403 || !strings.Contains(body, "Refused") {
				t.Errorf("AC4: %s: %d %s", c.name, status, body)
			}
			if status, out := e.poll(device); errorOf(out) != "authorization_pending" {
				t.Errorf("AC4: %s: after a refused approval the poll is %d %v", c.name, status, out)
			}
			continue
		}
		if status != 200 {
			t.Errorf("AC4: %s: %d %s", c.name, status, body)
			continue
		}
		if status, out := e.poll(device); status != 200 || out["principal"] != c.want || out["kind"] != "device" {
			t.Errorf("AC4/AC7: %s: poll %d %v", c.name, status, out)
		}
	}
}

// AC5: a denial ends the poll with access_denied, no decision within 10
// minutes with expired_token, and neither stores a grant. Five wrong codes
// from one browser session or account lock it out with 429; pending
// requests are unaffected.
func TestDeviceDenialExpiryAndLockout(t *testing.T) {
	e := newDeviceEnv(t)
	// Browser sessions first: the fixture issuer's clock is not offset.
	bobS, carolS, carolS2, carolS3 := e.session(bob), e.session(carol), e.session(carol), e.session(carol)
	tokens := e.count("tokens")

	device, code := e.deviceRequest("worker", "box")
	if status, body := e.decide(bobS, code, "deny"); status != 200 || !strings.Contains(body, "Denied") {
		t.Fatalf("AC5: deny: %d %s", status, body)
	}
	if status, out := e.poll(device); status != 400 || errorOf(out) != "access_denied" {
		t.Errorf("AC5: poll after denial: %d %v", status, out)
	}
	if status, body := e.decide(bobS, code, "approve"); status != 400 {
		t.Errorf("AC5: a denied code was approvable: %d %s", status, body)
	}

	device, code = e.deviceRequest("worker", "box")
	e.offset.Add(int64(10*time.Minute + time.Second))
	if status, body := e.decide(bobS, code, "approve"); status != 400 {
		t.Errorf("AC5: an expired code was approvable: %d %s", status, body)
	}
	if status, out := e.poll(device); status != 400 || errorOf(out) != "expired_token" {
		t.Errorf("AC5: poll after 10 minutes: %d %v", status, out)
	}
	if n := e.count("tokens"); n != tokens {
		t.Errorf("AC5: denial or expiry stored %d grants", n-tokens)
	}

	// Lock-out: carol's session enters 5 wrong codes; the 6th submission,
	// even of a right code, gets 429, as does a new session of her account.
	pending, right := e.deviceRequest("", "box")
	for i := range auth.DeviceMaxFailures {
		if status, _ := e.decide(carolS, "BBBB-BBB"+string(rune('B'+i)), ""); status != 400 {
			t.Fatalf("AC5: wrong code %d: %d", i+1, status)
		}
	}
	if status, _ := e.decide(carolS, right, ""); status != http.StatusTooManyRequests {
		t.Errorf("AC5: a sixth submission: %d, want 429", status)
	}
	if status, _ := e.decide(carolS2, right, "approve"); status != http.StatusTooManyRequests {
		t.Errorf("AC5: another session of the locked account: %d, want 429", status)
	}
	if status, out := e.poll(pending); errorOf(out) != "authorization_pending" {
		t.Errorf("AC5: the lock-out touched a pending request: %d %v", status, out)
	}
	// Another account is not locked out and approves the pending request.
	if status, body := e.decide(bobS, right, "approve"); status != 200 {
		t.Errorf("AC5: another account after carol's lock-out: %d %s", status, body)
	}
	if status, out := e.poll(pending); status != 200 || out["principal"] != "bob" {
		t.Errorf("AC5: the pending request after the lock-out: %d %v", status, out)
	}
	// The lock-out lapses.
	e.offset.Add(int64(auth.DeviceLockout + time.Second))
	_, code = e.deviceRequest("", "box")
	if status, _ := e.decide(carolS3, code, ""); status != 200 {
		t.Errorf("AC5: after the lock-out period: %d", status)
	}
}

// AC6: an issued device grant is in the server's grant store with kind
// device, the host label and the principal, and /v1 serves it as that
// principal.
func TestDeviceGrantStored(t *testing.T) {
	e := newDeviceEnv(t)
	device, code := e.deviceRequest("worker", "nuc-agents")
	if status, body := e.decide(e.session(bob), code, "approve"); status != 200 {
		t.Fatalf("approve: %d %s", status, body)
	}
	status, out := e.poll(device)
	token, _ := out["access_token"].(string)
	if status != 200 || token == "" {
		t.Fatalf("poll: %d %v", status, out)
	}
	grants, err := e.srv.Store.Grants()
	if err != nil {
		t.Fatal(err)
	}
	var found int
	for _, g := range grants {
		if g.Kind == auth.KindDevice {
			found++
			if g.Principal != "worker" || g.Host != "nuc-agents" || g.Account != auth.AccountKey(namespace, bob.Subject) || !strings.HasPrefix(g.ID, auth.GrantPrefix) {
				t.Errorf("AC6: device grant %+v", g)
			}
			if d := g.Expires.Sub(g.Created); d != auth.DeviceGrantTTL {
				t.Errorf("AC6: device grant lasts %s", d)
			}
		}
	}
	if found != 1 {
		t.Errorf("AC6: %d device grants in %+v", found, grants)
	}
	if strings.Contains(e.logs.String(), token) || strings.Contains(e.logs.String(), device) {
		t.Error("AC6: a device secret appears in the log")
	}
	rep, err := e.client(token).Snapshot(context.Background())
	if err != nil || rep.Principal != "worker" {
		t.Errorf("AC6: /v1 with the device grant: %v %+v", err, rep.Principal)
	}
}

// AC3, AC5, AC7 (CLI against satelle-server): hub.DeviceLogin polls at the
// returned interval and returns the device entry of the principal approved;
// a denial or expiry returns access_denied or expired_token.
func TestDeviceLoginRun(t *testing.T) {
	e := newDeviceEnv(t)
	bobS, carolS := e.session(bob), e.session(carol)
	run := func(principal string, decide func(hub.DevicePrompt)) (hub.Credential, []time.Duration, error) {
		var mu sync.Mutex
		var waits []time.Duration
		var prompt hub.DevicePrompt
		decided := false
		cred, err := hub.DeviceLogin{Hub: e.ts.URL, Principal: principal, Host: "nuc-agents",
			Show: func(p hub.DevicePrompt) { prompt = p },
			Sleep: func(ctx context.Context, d time.Duration) error {
				mu.Lock()
				waits = append(waits, d)
				mu.Unlock()
				e.offset.Add(int64(d))
				if !decided {
					decided = true
					decide(prompt)
				}
				return nil
			}}.Run(context.Background())
		return cred, waits, err
	}
	var shown hub.DevicePrompt
	cred, waits, err := run("worker", func(p hub.DevicePrompt) {
		shown = p
		if status, body := e.decide(bobS, p.UserCode, "approve"); status != 200 {
			t.Errorf("approve: %d %s", status, body)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if shown.VerificationURI != e.ts.URL+"/device" || shown.Host != "nuc-agents" || shown.Principal != "worker" || shown.ExpiresIn != 10*time.Minute {
		t.Errorf("AC1: prompt %+v", shown)
	}
	if len(waits) != 1 || waits[0] != 5*time.Second {
		t.Errorf("AC1: the CLI waited %v, want the returned interval", waits)
	}
	if cred.Kind != hub.KindDevice || cred.Principal != "worker" || cred.Host != "nuc-agents" || cred.Resource != e.ts.URL+"/v1" || cred.AccessToken == "" {
		t.Errorf("AC3: credential %+v", cred)
	}
	// AC7: with no --as, the approving person's own principal.
	cred, _, err = run("", func(p hub.DevicePrompt) { e.decide(carolS, p.UserCode, "approve") })
	if err != nil || cred.Principal != "carol" || cred.Kind != hub.KindDevice {
		t.Errorf("AC7: device login with no principal: %v %+v", err, cred)
	}
	// AC5: denial and expiry.
	if _, _, err := run("worker", func(p hub.DevicePrompt) { e.decide(bobS, p.UserCode, "deny") }); !errors.Is(err, hub.ErrDeviceDenied) || !strings.Contains(err.Error(), "access_denied") {
		t.Errorf("AC5: denied device login: %v", err)
	}
	if _, _, err := run("worker", func(hub.DevicePrompt) { e.offset.Add(int64(10 * time.Minute)) }); !errors.Is(err, hub.ErrDeviceExpired) || !strings.Contains(err.Error(), "expired_token") {
		t.Errorf("AC5: expired device login: %v", err)
	}
}
