package integration

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
	"github.com/pelletier/go-toml/v2"
)

var signInCarol = oidctest.Identity{Subject: "sub-carol", Email: "carol@example.com", EmailVerified: true}

// deviceSession signs id in from <base>/device in a browser and returns
// the session cookie (carried by hand: it is Secure).
func (d *devHub) deviceSession(id oidctest.Identity) *http.Cookie {
	d.t.Helper()
	d.iss.SignIn(id)
	c := &http.Client{Transport: d.ts.Client().Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var flow *http.Cookie
	next := d.ts.URL + auth.LoginPath + "?next=" + auth.DevicePath
	for range 4 {
		req, _ := http.NewRequest("GET", next, nil)
		if flow != nil && strings.HasPrefix(next, d.ts.URL+auth.CallbackPath) {
			req.AddCookie(flow)
		}
		resp, err := c.Do(req)
		if err != nil {
			d.t.Fatal(err)
		}
		resp.Body.Close()
		for _, ck := range resp.Cookies() {
			switch {
			case ck.Name == auth.FlowCookie && ck.Value != "":
				flow = ck
			case ck.Name == auth.SessionCookie && ck.Value != "":
				if loc := resp.Header.Get("Location"); loc != auth.DevicePath {
					d.t.Fatalf("sign-in from /device returned to %q", loc)
				}
				return ck
			}
		}
		if resp.StatusCode != http.StatusFound {
			d.t.Fatalf("browser: GET %s: %s", next, resp.Status)
		}
		next = resp.Header.Get("Location")
	}
	d.t.Fatal("browser: no session")
	return nil
}

// decide is the person at <base>/device: it reads the CSRF token from the
// page, enters code and posts decision with Origin <base>.
func (d *devHub) decide(session *http.Cookie, code, decision string) (int, string) {
	d.t.Helper()
	c := d.ts.Client()
	req, _ := http.NewRequest("GET", d.ts.URL+auth.DevicePath, nil)
	req.AddCookie(session)
	resp, err := c.Do(req)
	if err != nil {
		d.t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	m := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindSubmatch(page)
	if m == nil {
		d.t.Fatalf("GET /device: %s %s", resp.Status, page)
	}
	form := url.Values{"csrf": {string(m[1])}, "user_code": {code}, "decision": {decision}}
	req, _ = http.NewRequest("POST", d.ts.URL+auth.DevicePath, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", d.ts.URL)
	req.AddCookie(session)
	resp, err = c.Do(req)
	if err != nil {
		d.t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, string(body)
}

var userCodeLine = regexp.MustCompile(`^\s*([BCDFGHJKLMNPQRSTVWXZ]{4}-[BCDFGHJKLMNPQRSTVWXZ]{4})\s*$`)

// deviceLogin runs satelle with args in dir and, once it prints a user
// code, calls decide with it; it returns the exit code and output.
func (d *devHub) deviceLogin(c *cli, dir string, decide func(code string), args ...string) (int, string, string) {
	d.t.Helper()
	cmd := exec.Command(c.bin, args...)
	cmd.Dir, cmd.Env = dir, cleanEnv(c.env...)
	var stdout bytes.Buffer
	var stderr lockedBuffer
	cmd.Stdout = &stdout
	pipe, err := cmd.StderrPipe()
	if err != nil {
		d.t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		d.t.Fatal(err)
	}
	codes, eof := make(chan string, 1), make(chan struct{})
	go func() {
		defer close(eof)
		sc := bufio.NewScanner(pipe)
		for sc.Scan() {
			stderr.Write([]byte(sc.Text() + "\n"))
			if m := userCodeLine.FindStringSubmatch(sc.Text()); m != nil {
				codes <- m[1]
			}
		}
	}()
	select {
	case code := <-codes:
		decide(code)
	case <-eof:
	case <-time.After(30 * time.Second):
		_ = cmd.Process.Kill()
		d.t.Fatal("satelle login --device printed no code")
	}
	<-eof
	_ = cmd.Wait()
	return cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()
}

func entry(creds []hub.Credential, principal string) (hub.Credential, bool) {
	for _, c := range creds {
		if c.Principal == principal {
			return c, true
		}
	}
	return hub.Credential{}, false
}

// Story sto_454b688c (login-05): a machine whose browser is elsewhere signs
// in with satelle login URL --device, against satelle-server and the fixture
// issuer, with a person approving at <base>/device in another browser.
func TestDeviceLoginCLI(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	config := testutil.TempDir(t)
	c.env = append(c.env, "XDG_CONFIG_HOME="+config)
	data := testutil.TempDir(t)
	f, err := factory.InitOwned(data, "test", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]kernel.Principal{
		"carol":  {Person: true, Roles: []string{"reviewer"}},
		"worker": {Roles: []string{"worker"}},
		"grok":   {Roles: []string{"worker"}},
	} {
		if err := f.AddPrincipal("bob", name, p); err != nil {
			t.Fatal(err)
		}
	}
	d := startDevHubOn(t, data, "bob")
	d.srv.SignIn.DeviceInterval = time.Second
	base := d.ts.URL
	host, _ := os.Hostname()

	// A person's own sign-in on this host, which device sign-ins leave alone.
	outside := testutil.TempDir(t)
	if code, out, errOut := d.login(c, outside, &signInBob); code != 0 {
		t.Fatalf("login as bob: %d %s%s", code, out, errOut)
	}
	bobEntry := credentials(t, config)[0]
	bobS := d.deviceSession(signInBob)

	// AC1, AC3: --device --as worker in a control checkout; bob (owner)
	// approves at <base>/device; the CLI prints the host label, the page
	// and the code, stores worker's device entry and joins as worker.
	repo := controlCheckout(t, c)
	code, out, errOut := d.deviceLogin(c, repo, func(code string) {
		if status, body := d.decide(bobS, code, "approve"); status != 200 {
			t.Errorf("AC3: approve: %d %s", status, body)
		}
	}, "login", base, "--device", "--as", "worker", "--ca", d.ca)
	if code != 0 || !strings.Contains(out, "Signed in to "+base+" as worker (device grant for "+host+")") {
		t.Fatalf("AC3: device login: exit %d\n%s%s\n%s", code, out, errOut, d.logs.String())
	}
	for _, want := range []string{"(" + host + ")", "as worker", base + "/device", "enter the code"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("AC1: the CLI did not print %q:\n%s", want, errOut)
		}
	}
	info, err := os.Stat(filepath.Join(config, "satelle", "hubs.toml"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("AC3: hubs.toml %v %v", info, err)
	}
	creds := credentials(t, config)
	worker, ok := entry(creds, "worker")
	if len(creds) != 2 || !ok || worker.Kind != "device" || worker.Host != host || worker.Resource != base+"/v1" || worker.AccessToken == "" {
		t.Fatalf("AC3: hubs.toml entries %+v", creds)
	}
	if b, _ := entry(creds, "bob"); b != bobEntry {
		t.Errorf("AC3: the person's entry changed: %+v", b)
	}
	raw, err := os.ReadFile(filepath.Join(repo, ".satelle", "hub.local.toml"))
	if err != nil {
		t.Fatal(err)
	}
	var settings policy.HubSettings
	if err := toml.Unmarshal(raw, &settings); err != nil || settings.Auth != "login" || settings.TokenFile != "" {
		t.Errorf("AC3: hub.local.toml %s %v", raw, err)
	}
	var meta struct{ Principal string }
	raw, _ = os.ReadFile(filepath.Join(repo, ".satelle", "runtime", "replica", "hub.json"))
	if json.Unmarshal(raw, &meta) != nil || meta.Principal != "worker" {
		t.Errorf("AC3: the checkout joined as %q: %s", meta.Principal, raw)
	}
	// sync acts as worker though bob's person entry is on the host: the
	// replica uses the entry of the principal it joined as.
	if got := c.expect(0, repo, "sync"); !strings.Contains(got, d.head()) {
		t.Errorf("AC3: sync as worker: %q", got)
	}
	c.expect(0, repo, "story", "list")

	// AC3: a second --device --as grok adds grok's entry; the others stay.
	code, out, errOut = d.deviceLogin(c, outside, func(code string) { d.decide(bobS, code, "approve") },
		"login", base, "--device", "--as", "grok", "--ca", d.ca)
	if code != 0 || !strings.Contains(out, "as grok") {
		t.Fatalf("AC3: device login as grok: %d %s%s", code, out, errOut)
	}
	creds = credentials(t, config)
	if len(creds) != 3 {
		t.Fatalf("AC3: entries %+v", creds)
	}
	if b, _ := entry(creds, "bob"); b != bobEntry {
		t.Errorf("AC3: the person's entry changed: %+v", b)
	}
	if w, _ := entry(creds, "worker"); w != worker {
		t.Errorf("AC3: worker's entry changed: %+v", w)
	}
	if g, ok := entry(creds, "grok"); !ok || g.Kind != "device" || g.AccessToken == worker.AccessToken {
		t.Errorf("AC3: grok's entry %+v", g)
	}

	// AC5: a denial ends the CLI with access_denied and stores nothing.
	code, out, errOut = d.deviceLogin(c, outside, func(code string) { d.decide(bobS, code, "deny") },
		"login", base, "--device", "--as", "worker", "--ca", d.ca)
	if code == 0 || !strings.Contains(errOut, "access_denied") {
		t.Errorf("AC5: denied device login: %d %s%s", code, out, errOut)
	}
	if got := credentials(t, config); len(got) != 3 {
		t.Errorf("AC5: a denial stored %+v", got)
	}

	// AC4: carol, without role owner, may not approve worker.
	writeBinding(t, data, signInCarol, "carol")
	carolS := d.deviceSession(signInCarol)
	code, _, errOut = d.deviceLogin(c, outside, func(code string) {
		if status, body := d.decide(carolS, code, "approve"); status != 403 {
			t.Errorf("AC4: carol approving worker: %d %s", status, body)
		}
		d.decide(carolS, code, "deny")
	}, "login", base, "--device", "--as", "worker", "--ca", d.ca)
	if code == 0 {
		t.Errorf("AC4: refused approval signed the device in: %s", errOut)
	}

	// AC7: --device with no --as signs in carol's own principal.
	code, out, errOut = d.deviceLogin(c, outside, func(code string) { d.decide(carolS, code, "approve") },
		"login", base, "--device", "--ca", d.ca)
	if code != 0 || !strings.Contains(out, "Signed in to "+base+" as carol") || !strings.Contains(errOut, "as your own principal") {
		t.Errorf("AC7: device login with no --as: %d %s%s", code, out, errOut)
	}
	if got, ok := entry(credentials(t, config), "carol"); !ok || got.Kind != "device" {
		t.Errorf("AC7: carol's entry %+v", got)
	}

	// --as names a device sign-in's principal only with --device.
	for _, args := range [][]string{{"login", base, "--as", "worker"}, {"login", base, "--device", "--no-browser"}} {
		if code, _, msg := c.exec(outside, "", nil, args...); code == 0 || !strings.Contains(msg, "--device [--as PRINCIPAL]") {
			t.Errorf("%v: %d %s", args, code, msg)
		}
	}

	// No device secret reaches satelle-server's log.
	for _, cred := range credentials(t, config) {
		if strings.Contains(d.logs.String(), cred.AccessToken) {
			t.Errorf("the access token of %s appears in satelle-server's log", cred.Principal)
		}
	}
}

// writeBinding binds id's account to principal, as an invitation would.
func writeBinding(t *testing.T, data string, id oidctest.Identity, principal string) {
	t.Helper()
	acct := auth.AccountKey("fixture", id.Subject)
	b, _ := json.Marshal(auth.Binding{Account: acct, Principal: principal, Created: time.Now().UTC()})
	writeFile(t, filepath.Join(data, "auth", "bindings", acct+".json"), string(b))
}
