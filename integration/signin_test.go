package integration

import (
	"bufio"
	"bytes"
	"encoding/pem"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
	"github.com/pelletier/go-toml/v2"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// devHub is satelle-server serving HTTPS on 127.0.0.1 against a fixture
// issuer, with a private CA the CLI is given by --ca.
type devHub struct {
	t       *testing.T
	ts      *httptest.Server
	iss     *oidctest.Issuer
	data    string
	ca      string
	owner   string // SATELLE_SERVER_OWNER_PRINCIPAL
	logs    *lockedBuffer
	srv     *server.Server
	handler atomic.Pointer[http.Handler]
}

func startDevHub(t *testing.T) *devHub {
	t.Helper()
	data := testutil.TempDir(t)
	if _, err := factory.InitOwned(data, "test", factory.Owner{Name: "bob"}); err != nil {
		t.Fatal(err)
	}
	return startDevHubOn(t, data, "bob")
}

// startDevHubOn serves satelle-server on the volume data, with owner as
// SATELLE_SERVER_OWNER_PRINCIPAL and bob@example.com as the owner email.
func startDevHubOn(t *testing.T, data, owner string) *devHub {
	t.Helper()
	d := &devHub{t: t, data: data, owner: owner, logs: &lockedBuffer{}}
	d.iss = oidctest.New(t, "satelle-server-test", "fixture-secret")
	d.ts = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		(*d.handler.Load()).ServeHTTP(w, r)
	}))
	d.ts.StartTLS()
	t.Cleanup(d.ts.Close)
	d.ca = filepath.Join(testutil.TempDir(t), "ca.pem")
	writeFile(t, d.ca, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: d.ts.Certificate().Raw})))
	d.serve(false)
	return d
}

// serve (re)starts satelle-server on the volume, with or without --token-files.
func (d *devHub) serve(tokenFiles bool) {
	d.t.Helper()
	srv, err := server.New(server.Config{
		Data: d.data, TokenFiles: tokenFiles, BaseURL: d.ts.URL, Issuer: d.iss.URL,
		ClientID: "satelle-server-test", ClientSecret: "fixture-secret", Namespace: "fixture",
		OwnerEmail: "bob@example.com", OwnerPrincipal: d.owner, Log: log.New(d.logs, "", 0),
	})
	if err != nil {
		d.t.Fatal(err)
	}
	d.srv = srv
	var h http.Handler = srv
	d.handler.Store(&h)
}

// browse is the person's browser: it opens the authorization URL, signs in
// at the fixture issuer as id and follows the redirects back to the CLI's
// loopback listener. The flow cookie is carried by hand (it is Secure).
func (d *devHub) browse(authorize string, id oidctest.Identity) {
	d.t.Helper()
	d.iss.SignIn(id)
	c := &http.Client{Transport: d.ts.Client().Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var flow *http.Cookie
	next := authorize
	for range 4 {
		req, err := http.NewRequest("GET", next, nil)
		if err != nil {
			d.t.Fatal(err)
		}
		if flow != nil && strings.HasPrefix(next, d.ts.URL+auth.CallbackPath) {
			req.AddCookie(flow)
		}
		resp, err := c.Do(req)
		if err != nil {
			d.t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		for _, ck := range resp.Cookies() {
			if auth.IsFlowCookie(ck.Name) && ck.Value != "" {
				flow = ck
			}
		}
		if resp.StatusCode != http.StatusFound {
			if resp.StatusCode != http.StatusOK {
				d.t.Fatalf("browser: GET %s: %s %s", next, resp.Status, body)
			}
			return
		}
		next = resp.Header.Get("Location")
	}
	d.t.Fatal("browser: too many redirects")
}

// login runs satelle login URL --no-browser --ca CA in dir and, when id is
// set, completes the sign-in in the browser as id.
func (d *devHub) login(c *cli, dir string, id *oidctest.Identity, args ...string) (int, string, string) {
	d.t.Helper()
	if len(args) == 0 {
		args = []string{"login", d.ts.URL, "--no-browser", "--ca", d.ca}
	}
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
	urls, eof := make(chan string, 1), make(chan struct{})
	go func() {
		defer close(eof)
		sc := bufio.NewScanner(pipe)
		for sc.Scan() {
			line := sc.Text()
			stderr.Write([]byte(line + "\n"))
			if s := strings.TrimSpace(line); strings.HasPrefix(s, d.ts.URL+auth.AuthorizePath+"?") {
				urls <- s
			}
		}
	}()
	if id != nil {
		select {
		case u := <-urls:
			d.browse(u, *id)
		case <-eof:
		case <-time.After(30 * time.Second):
			_ = cmd.Process.Kill()
			d.t.Fatal("satelle login printed no sign-in URL")
		}
	}
	<-eof
	_ = cmd.Wait()
	return cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()
}

// controlCheckout is a fresh control checkout, not joined to any hub.
func controlCheckout(t *testing.T, c *cli) string {
	t.Helper()
	repo := filepath.Join(testutil.TempDir(t), "app")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	return repo
}

func credentials(t *testing.T, config string) []hub.Credential {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(config, "satelle", "hubs.toml"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct{ Hub []hub.Credential }
	if err := toml.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f.Hub
}

func (d *devHub) head() string {
	d.t.Helper()
	s, err := d.srv.Factory.Snapshot()
	if err != nil {
		d.t.Fatal(err)
	}
	p := hub.At(s)
	return p.Hub + " synced at " + strconv.FormatUint(p.Head.Seq, 10) + " " + p.Head.Hash
}

var signInBob = oidctest.Identity{Subject: "sub-bob", Email: "Bob@Example.com", EmailVerified: true}

// The owner signs in with satelle login and syncs with no token file
// (SPEC 17.3, story login-01b), against satelle-server and the fixture issuer.
func TestSignInCLI(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	config := testutil.TempDir(t)
	c.env = append(c.env, "XDG_CONFIG_HOME="+config)
	d := startDevHub(t)
	base := d.ts.URL
	hubsToml := filepath.Join(config, "satelle", "hubs.toml")

	// AC5: login --no-browser outside any checkout, as Bob@Example.com with
	// a verified email: hubs.toml (0600) holds the person entry for
	// (<base>/v1, bob) and the CLI prints the principal of the hub's reply.
	outside := testutil.TempDir(t)
	code, out, errOut := d.login(c, outside, &signInBob)
	if code != 0 || !strings.Contains(out, "Signed in to "+base+" as bob\n") {
		t.Fatalf("AC5: login: exit %d\n%s%s\n%s", code, out, errOut, d.logs.String())
	}
	info, err := os.Stat(hubsToml)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("AC5: hubs.toml: %v %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(config, "satelle", "credentials.toml")); !os.IsNotExist(err) {
		t.Errorf("AC5: 1.x's credentials.toml was written: %v", err)
	}
	creds := credentials(t, config)
	if len(creds) != 1 || creds[0].Resource != base+"/v1" || creds[0].Principal != "bob" || creds[0].Kind != "person" || creds[0].AccessToken == "" {
		t.Fatalf("AC5: hubs.toml entries %+v", creds)
	}
	bearer := creds[0].AccessToken
	if strings.Contains(d.logs.String(), bearer) {
		t.Error("AC5: the access token appears in satelle-server's log")
	}

	// AC6 (CLI): another account signs in; nothing binds or is stored.
	code, out, errOut = d.login(c, outside, &oidctest.Identity{Subject: "sub-alice", Email: "alice@example.com", EmailVerified: true})
	if code == 0 || !strings.Contains(errOut, "not a member of this factory") {
		t.Errorf("AC6: login as alice: exit %d %s%s", code, out, errOut)
	}
	if got := credentials(t, config); len(got) != 1 || got[0].AccessToken != bearer {
		t.Errorf("AC6: hubs.toml changed: %+v", got)
	}

	// AC7: login in a control checkout not yet joined joins it with
	// auth = "login" and no token file; no file under .satelle/ holds the
	// bearer; satelle sync prints the hub's head.
	repo := controlCheckout(t, c)
	code, out, errOut = d.login(c, repo, &signInBob)
	if code != 0 || !strings.Contains(out, "Signed in to "+base+" as bob\n") {
		t.Fatalf("AC7: login in a checkout: exit %d\n%s%s", code, out, errOut)
	}
	raw, err := os.ReadFile(filepath.Join(repo, ".satelle", "hub.local.toml"))
	if err != nil {
		t.Fatal(err)
	}
	var settings policy.HubSettings
	if err := toml.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	if settings.Hub != base || settings.Auth != "login" || settings.TokenFile != "" || strings.Contains(string(raw), "token_file") {
		t.Errorf("AC7: hub.local.toml:\n%s", raw)
	}
	bearer = credentials(t, config)[0].AccessToken
	err = filepath.WalkDir(filepath.Join(repo, ".satelle"), func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err == nil && bytes.Contains(b, []byte(bearer)) {
			t.Errorf("AC7: %s holds the bearer", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".satelle", "runtime", "hub.token")); !os.IsNotExist(err) {
		t.Errorf("AC7: a sign-in join wrote hub.token: %v", err)
	}
	if status := git(t, repo, "status", "--porcelain", "--ignored=no"); strings.Contains(status, "hub.local.toml") {
		t.Errorf("AC7: hub.local.toml is not ignored: %s", status)
	}
	if out := c.expect(0, repo, "sync"); !strings.Contains(out, d.head()) {
		t.Errorf("AC7: sync printed %q, want the hub's head %q", out, d.head())
	}
	c.expect(0, repo, "story", "list")

	// AC8: a checkout already joined with a token file; after login, later
	// commands use the sign-in credential (token files are then refused by
	// the hub) and the token file is left untouched.
	d.serve(true)
	token, err := hub.AddToken(d.srv.Factory, "bob", "bob")
	if err != nil {
		t.Fatal(err)
	}
	joined := controlCheckout(t, c)
	tokenFile := writeTemp(t, token+"\n")
	c.expect(0, joined, "hub", "join", base, "--token-file", tokenFile, "--ca", d.ca)
	machineToken := filepath.Join(joined, ".satelle", "runtime", "hub.token")
	before, err := os.ReadFile(machineToken)
	if err != nil {
		t.Fatal(err)
	}
	beforeInfo, _ := os.Stat(machineToken)
	localBefore, _ := os.ReadFile(filepath.Join(joined, ".satelle", "hub.local.toml"))
	code, out, errOut = d.login(c, joined, &signInBob)
	if code != 0 || !strings.Contains(out, "Signed in to "+base+" as bob\n") {
		t.Fatalf("AC8: login in a joined checkout: exit %d\n%s%s", code, out, errOut)
	}
	d.serve(false) // token files now get 401
	if out := c.expect(0, joined, "sync"); !strings.Contains(out, d.head()) {
		t.Errorf("AC8: sync with the sign-in credential: %q", out)
	}
	c.expect(0, joined, "story", "list")
	after, err := os.ReadFile(machineToken)
	afterInfo, _ := os.Stat(machineToken)
	if err != nil || !bytes.Equal(before, after) || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Errorf("AC8: the token file changed: %v", err)
	}
	if localAfter, _ := os.ReadFile(filepath.Join(joined, ".satelle", "hub.local.toml")); !bytes.Equal(localBefore, localAfter) {
		t.Errorf("AC8: hub.local.toml changed:\n%s\n%s", localBefore, localAfter)
	}
	// Precedence: SATELLE_TOKEN_FILE comes before the sign-in credential.
	if code, _, msg := c.exec(joined, "", []string{"SATELLE_TOKEN_FILE=" + tokenFile}, "sync"); code == 0 || !strings.Contains(msg, "invalid hub token") {
		t.Errorf("AC8: SATELLE_TOKEN_FILE did not take precedence: %d %s", code, msg)
	}

	// Story 02 AC6, AC7: whoami and hub grants in the sign-in checkout.
	if out := c.expect(0, repo, "whoami"); !strings.Contains(out, "hub:        "+base) || !strings.Contains(out, "principal:  bob") ||
		!strings.Contains(out, "kind:       person") || !strings.Contains(out, "owner") {
		t.Errorf("story 02 AC6: whoami: %q", out)
	}
	if out := c.expect(0, repo, "hub", "grants", "ls"); !strings.Contains(out, "LAST USED") || strings.Count(out, "grt_") < 3 || !strings.Contains(out, " bob ") {
		t.Errorf("story 02 AC7: hub grants ls: %q", out)
	}
	signedIn := credentials(t, config)[0]

	// AC9: logout removes the entry; the next sync fails naming satelle
	// login URL. Plain HTTP to another host is refused naming HTTPS.
	// Story 02 AC5: logout revokes the grant at the hub, with the CA the
	// checkout was joined with.
	if out := c.expect(0, repo, "logout", base); !strings.Contains(out, "Signed out of "+base+" (bob)") || !strings.Contains(out, "The hub revoked") {
		t.Errorf("AC9: logout: %q", out)
	}
	if hc, err := hub.NewClientCA(base, signedIn.AccessToken, d.ca); err != nil {
		t.Fatal(err)
	} else if _, err := hc.Snapshot(t.Context()); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("story 02 AC5: the revoked grant's access token: %v", err)
	}
	if got := credentials(t, config); len(got) != 0 {
		t.Errorf("AC9: hubs.toml after logout: %+v", got)
	}
	if code, _, msg := c.exec(repo, "", nil, "sync"); code == 0 || !strings.Contains(msg, "satelle login "+base) {
		t.Errorf("AC9: sync after logout: %d %s", code, msg)
	}
	for _, args := range [][]string{
		{"login", "http://hub.example", "--no-browser"},
		{"login", "http://10.1.2.3:8080", "--no-browser"},
	} {
		if code, _, msg := c.exec(outside, "", nil, args...); code == 0 || !strings.Contains(msg, "HTTPS") {
			t.Errorf("AC9: %v: %d %s", args, code, msg)
		}
	}
	// --ca is required here: without it the hub's private certificate is
	// not trusted (every login above passed it).
	if code, _, msg := c.exec(outside, "", nil, "login", base, "--no-browser"); code == 0 || !strings.Contains(msg, "certificate") {
		t.Errorf("AC9: login without --ca: %d %s", code, msg)
	}
	// Signing in again restores the checkout; URL defaults to its hub and CA.
	code, out, errOut = d.login(c, repo, &signInBob, "login", "--no-browser")
	if code != 0 || !strings.Contains(out, "Signed in to "+base+" as bob") {
		t.Fatalf("login with the checkout's hub: %d %s%s", code, out, errOut)
	}
	c.expect(0, repo, "sync")

	// No bearer ever reaches satelle-server's log.
	logs := d.logs.String()
	for _, secret := range []string{token, credentials(t, config)[0].AccessToken} {
		if strings.Contains(logs, secret) {
			t.Errorf("a bearer appears in satelle-server's log")
		}
	}
}

// AC10: docs/HOSTING.md describes the shipped sign-in flow, not a future one.
func TestHostingDocumentsSignIn(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "HOSTING.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	for _, want := range []string{
		"GET /.well-known/oauth-protected-resource/v1", "GET /.well-known/oauth-authorization-server",
		"GET /oauth/authorize", "POST /oauth/token", "`satelle_client_id` = `satelle-cli`",
		"http://127.0.0.1:PORT/callback", "within 60 seconds", "lasting 1h",
		// Story 02: refresh rotation, revocation, whoami and grants.
		"POST /oauth/revoke", "lapse after 30 days\nunused", "hubs.toml.lock", "satelle whoami", "GET /v1/grants",
		"$XDG_CONFIG_HOME/satelle/hubs.toml", "`auth = \"login\"`", "satelle login \"$URL\" [--no-browser] [--ca FILE]",
		"`SATELLE_TOKEN_FILE`, the\nsign-in credential in `hubs.toml`, then `hub.local.toml`'s token file",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("AC10: docs/HOSTING.md does not describe %q", want)
		}
	}
	if strings.Contains(doc, "`satelle login` arrives with story 01b") {
		t.Error("AC10: docs/HOSTING.md still says satelle login has not shipped")
	}
}
