package integration

import (
	"bufio"
	"bytes"
	"encoding/json"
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
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
	"github.com/pelletier/go-toml/v2"
)

var signInCarol = oidctest.Identity{Subject: "sub-carol", Email: "carol@example.com", EmailVerified: true}

func (d *devHub) browser() *browsertest.Browser {
	return browsertest.New(d.t, d.ts.Client().Transport)
}

func (d *devHub) deviceBrowser(id oidctest.Identity) *browsertest.Browser {
	d.t.Helper()
	b := d.browser()
	d.signInAtDevice(b, id)
	return b
}

func (d *devHub) signInAtDevice(b *browsertest.Browser, id oidctest.Identity) *browsertest.Page {
	d.t.Helper()
	d.iss.SignIn(id)
	out := b.Open(d.ts.URL + auth.DevicePath)
	if out.Status != http.StatusOK || out.Field("csrf") != "" {
		d.t.Fatalf("AC2: /device signed out: %d\n%s", out.Status, out.Body)
	}
	back := b.Follow(b.Click(out, "Sign in"))
	if back.URL.String() != d.ts.URL+auth.DevicePath || back.Status != http.StatusOK || back.Field("csrf") == "" {
		d.t.Fatalf("AC2: sign-in from /device ended at %s: %d\n%s\n%s", back.URL, back.Status, back.Body, d.logs.String())
	}
	if b.Cookie(d.ts.URL, auth.SessionCookie) == nil {
		d.t.Fatal("AC2: sign-in from /device left the browser with no session")
	}
	return back
}

func (d *devHub) decide(b *browsertest.Browser, code, decision string) (int, string) {
	d.t.Helper()
	confirm := b.Submit(b.Open(d.ts.URL+auth.DevicePath), auth.DevicePath, url.Values{"user_code": {code}})
	if confirm.Status != http.StatusOK {
		return confirm.Status, confirm.Body
	}
	done := b.Submit(confirm, auth.DevicePath, url.Values{"decision": {decision}})
	return done.Status, done.Body
}

var userCodeLine = regexp.MustCompile(`^\s*([BCDFGHJKLMNPQRSTVWXZ]{4}-[BCDFGHJKLMNPQRSTVWXZ]{4})\s*$`)

// deviceLogin runs satelle with args in dir and, once it prints a user
// code, calls decide with it; it returns the exit code and output.
func (d *devHub) deviceLogin(c *cli, dir string, decide func(code string), args ...string) (int, string, string) {
	d.t.Helper()
	cmd := exec.Command(c.bin, args...)
	cmd.Dir, cmd.Env = dir, commandEnv(c.t, c.env...)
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
	d.t.Cleanup(func() { _ = cmd.Process.Kill() })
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
func TestDeviceLoginCLIFromASignedOutBrowserAC2(t *testing.T) {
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
	bobB := d.deviceBrowser(signInBob)

	// AC1, AC3: --device --as worker in a control checkout; bob (owner)
	// approves at <base>/device; the CLI prints the host label, the page
	// and the code, stores worker's device entry and joins as worker.
	repo := controlCheckout(t, c)
	code, out, errOut := d.deviceLogin(c, repo, func(code string) {
		if status, body := d.decide(bobB, code, "approve"); status != 200 {
			t.Fatalf("AC3: approve: %d %s", status, body)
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
	if _, principal, err := replica.Peek(filepath.Join(repo, ".satelle", "runtime")); err != nil || principal != "worker" {
		t.Errorf("AC3: the checkout joined as %q: %v", principal, err)
	}
	// sync acts as worker though bob's person entry is on the host: the
	// replica uses the entry of the principal it joined as.
	if got := c.expect(0, repo, "sync"); !strings.Contains(got, d.head()) {
		t.Errorf("AC3: sync as worker: %q", got)
	}
	c.expect(0, repo, "story", "list")

	// AC3: a second --device --as grok adds grok's entry; the others stay.
	code, out, errOut = d.deviceLogin(c, outside, func(code string) {
		if status, body := d.decide(bobB, code, "approve"); status != 200 {
			t.Fatalf("AC3: approve grok: %d %s", status, body)
		}
	},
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
	code, out, errOut = d.deviceLogin(c, outside, func(code string) {
		if status, body := d.decide(bobB, code, "deny"); status != 200 {
			t.Fatalf("AC5: deny: %d %s", status, body)
		}
	},
		"login", base, "--device", "--as", "worker", "--ca", d.ca)
	if code == 0 || !strings.Contains(errOut, "access_denied") {
		t.Errorf("AC5: denied device login: %d %s%s", code, out, errOut)
	}
	if got := credentials(t, config); len(got) != 3 {
		t.Errorf("AC5: a denial stored %+v", got)
	}

	// AC4: carol, without role owner, may not approve worker.
	writeBinding(t, data, signInCarol, "carol")
	carolB := d.deviceBrowser(signInCarol)
	carolB.OmitsFetchMetadata = true
	code, _, errOut = d.deviceLogin(c, outside, func(code string) {
		if status, body := d.decide(carolB, code, "approve"); status != 403 {
			t.Errorf("AC4: carol approving worker: %d %s", status, body)
		}
		if status, body := d.decide(carolB, code, "deny"); status != 200 {
			t.Fatalf("AC4: carol denying worker: %d %s", status, body)
		}
	}, "login", base, "--device", "--as", "worker", "--ca", d.ca)
	if code == 0 {
		t.Errorf("AC4: refused approval signed the device in: %s", errOut)
	}

	// AC7: --device with no --as signs in carol's own principal.
	code, out, errOut = d.deviceLogin(c, outside, func(code string) {
		if status, body := d.decide(carolB, code, "approve"); status != 200 {
			t.Fatalf("AC7: carol's browser sends no Fetch Metadata, so her approval needs the Origin the page's Referrer-Policy keeps: %d %s", status, body)
		}
	},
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

type noReferrerWriter struct {
	http.ResponseWriter
	wrote bool
}

func (w *noReferrerWriter) WriteHeader(status int) {
	if !w.wrote {
		w.wrote = true
		w.Header().Set("Referrer-Policy", "no-referrer")
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *noReferrerWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

func (d *devHub) userCode() string {
	d.t.Helper()
	resp, err := d.ts.Client().PostForm(d.ts.URL+auth.DeviceAuthorizationPath, url.Values{
		"client_id": {"satelle-cli"}, "resource": {d.ts.URL + "/v1"}, "host": {"nuc"},
	})
	if err != nil {
		d.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		UserCode string `json:"user_code"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != http.StatusOK || out.UserCode == "" {
		d.t.Fatalf("device authorization: %s %v", resp.Status, err)
	}
	return out.UserCode
}

func TestDeviceApprovalFailsWhenPagesSendNoReferrerAC4(t *testing.T) {
	t.Parallel()
	d := startDevHub(t)
	served := *d.handler.Load()
	var mutated http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.ServeHTTP(&noReferrerWriter{ResponseWriter: w}, r)
	})
	d.handler.Store(&mutated)

	modern := d.deviceBrowser(signInBob)
	legacy := d.deviceBrowser(signInBob)
	legacy.OmitsFetchMetadata = true
	code := d.userCode()

	page := modern.Open(d.ts.URL + auth.DevicePath)
	if got := browsertest.ReferrerPolicy(page.Header); got != "no-referrer" {
		t.Fatalf("AC4: the mutated server's /device sends Referrer-Policy %q", got)
	}
	confirm := modern.Submit(page, auth.DevicePath, url.Values{"user_code": {code}})
	if got := confirm.Sent.Get("Origin"); got != "null" || confirm.Sent.Get("Sec-Fetch-Site") != "same-origin" {
		t.Errorf("AC4: under no-referrer the browser posted Origin %q with Sec-Fetch-Site %q", got, confirm.Sent.Get("Sec-Fetch-Site"))
	}
	if status, body := d.decide(legacy, code, "approve"); status != http.StatusForbidden {
		t.Errorf("AC4: under no-referrer the device test's approval still passed: %d %s", status, body)
	}

	d.handler.Store(&served)
	if status, body := d.decide(legacy, code, "approve"); status != http.StatusOK || !strings.Contains(body, "Approved.") {
		t.Errorf("AC4: with Referrer-Policy same-origin the approval failed: %d %s", status, body)
	}
}
