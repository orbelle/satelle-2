package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/oidctest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/ledger"
)

type installed struct {
	t       *testing.T
	bin     string
	factory string
	home    string
	said    lockedBuffer
	db      cloudtest.Database
	env     []string
}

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

type program struct {
	cmd *exec.Cmd
	log *lockedBuffer
}

func install(t *testing.T) *installed {
	t.Helper()
	i := &installed{t: t, bin: t.TempDir(), factory: filepath.Join(t.TempDir(), "trial"), home: filepath.Join(commandRoot(t), "env", "home")}
	build := toolchainCommand("go", "build", "-o", i.bin, "./cmd/satelle", "./cmd/satelle-server", "./cmd/satelle-hub")
	build.Dir = repoRoot(t)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return i
}

func (i *installed) command(name string, named ...string) func(args ...string) *exec.Cmd {
	return func(args ...string) *exec.Cmd {
		cmd := fixtureCommand(i.t, filepath.Join(i.bin, name), args...)
		stand := filepath.Join(repoRoot(i.t), "cmd", "satelle", "testdata", "bin")
		cmd.Env = append(append(append(cmd.Env, "PATH="+stand+":"+os.Getenv("PATH")), i.env...), named...)
		cmd.Dir = i.home
		return cmd
	}
}

func (i *installed) start(cmd *exec.Cmd) *program {
	i.t.Helper()
	p := &program{cmd, &lockedBuffer{}}
	cmd.Stdout, cmd.Stderr = io.MultiWriter(p.log, &i.said), io.MultiWriter(p.log, &i.said)
	if err := cmd.Start(); err != nil {
		i.t.Fatal(err)
	}
	i.t.Cleanup(func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
		if i.t.Failed() {
			i.t.Logf("%s said:\n%s", filepath.Base(cmd.Path), p.log.String())
		}
	})
	return p
}

func (i *installed) stop(p *program) {
	i.t.Helper()
	p.cmd.Process.Signal(syscall.SIGTERM)
	if err := p.cmd.Wait(); err != nil {
		i.t.Fatalf("%s did not stop cleanly: %v", filepath.Base(p.cmd.Path), err)
	}
}

func (i *installed) satelle(args ...string) (string, error) {
	i.t.Helper()
	cmd := i.command("satelle")(args...)
	cmd.Dir = i.factory
	out, err := cmd.CombinedOutput()
	i.said.Write(out)
	return strings.TrimSpace(string(out)), err
}

func (i *installed) ok(args ...string) string {
	i.t.Helper()
	out, err := i.satelle(args...)
	if err != nil {
		i.t.Fatalf("satelle %v: %v\n%s", args, err, out)
	}
	return out
}

func (i *installed) raise(args ...string) string {
	i.t.Helper()
	id, _, _ := strings.Cut(i.ok(append([]string{"story", "new"}, args...)...), "\n")
	return id
}

func (i *installed) status() (s host.Status) {
	i.t.Helper()
	if err := json.Unmarshal([]byte(i.ok("status", "--json")), &s); err != nil {
		i.t.Fatal(err)
	}
	return s
}

func (i *installed) until(what string, done func() bool) {
	i.t.Helper()
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if done() {
			return
		}
	}
	i.t.Fatalf("it never came to this: %s", what)
}

func freeAddress(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func (i *installed) healthy(name, address string) cloud.Health {
	i.t.Helper()
	var h cloud.Health
	i.until(name+" answers", func() bool {
		resp, err := http.Get(address + cloud.HealthPath)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		return json.NewDecoder(resp.Body).Decode(&h) == nil && resp.StatusCode == http.StatusOK
	})
	if h.Name != name || !h.Database {
		i.t.Errorf("AC9: %s says it is %+v", address, h)
	}
	return h
}

func (i *installed) makeFactory() {
	i.t.Helper()
	if err := os.MkdirAll(i.factory, 0o755); err != nil {
		i.t.Fatal(err)
	}
	git(i.t, i.factory, "init", "-q", "-b", "main")
	git(i.t, i.factory, "config", "user.name", "Fixture")
	git(i.t, i.factory, "config", "user.email", "fixture@example.com")
	for name, text := range map[string]string{
		"satelle.toml":         "name = \"trial\"\n[machine]\nitems = 1\n[repositories.trial]\npath = \".\"\nbranch = \"main\"\n",
		".gitignore":           "/runtime/\n",
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"work\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/asked.toml": "name = \"asked\"\nstart = \"draft\"\n[steps.draft]\ncommand = \"work\"\ngates = [\"neat\", \"liked\"]\npass = \"sent\"\n[steps.sent]\nend = true\n",
		"workflows/rules.toml": "[gates.neat]\ncommand = \"work\"\n[gates.liked]\nperson = \"reader\"\n[[workflows.rule]]\nworkflow = \"asked\"\ncategory = \"letter\"\n[[workflows.rule]]\nworkflow = \"small\"\n",
	} {
		writeFile(i.t, filepath.Join(i.factory, ".satelle", name), text)
	}
	script := filepath.Join(i.factory, ".satelle", "scripts", "work")
	writeFile(i.t, script, "#!/bin/sh\necho the work is done\n")
	if err := os.Chmod(script, 0o755); err != nil {
		i.t.Fatal(err)
	}
	git(i.t, i.factory, "add", "--all")
	git(i.t, i.factory, "commit", "-q", "-m", "Start")
	i.ok("apply")
}

func (i *installed) story(title string) {
	i.t.Helper()
	file := filepath.Join(i.home, "story.toml")
	writeFile(i.t, file, fmt.Sprintf("title = %q\ntext = \"a text\"\n", title))
	id := i.raise(file)
	i.until(title+" ends", func() bool { return regexp.MustCompile(id + `\s+small\s+last`).MatchString(i.ok("story", "ls")) })
}

func (i *installed) confirmed(server string, b *browsertest.Browser, cmd *exec.Cmd) (*program, *browsertest.Page) {
	i.t.Helper()
	p := i.start(cmd)
	var word string
	i.until("satelle shows a code", func() bool {
		word = regexp.MustCompile(`\b[A-Z]{4}-[A-Z]{4}\b`).FindString(p.log.String())
		return word != ""
	})
	asked, _ := cloudtest.Confirm(b, server, word, "approve")
	return p, asked
}

func (i *installed) login(server string, b *browsertest.Browser, how ...string) {
	i.t.Helper()
	cmd := i.command("satelle")(append(append([]string{"login"}, how...), server)...)
	p, asked := i.confirmed(server, b, cmd)
	machine, _ := os.Hostname()
	if !strings.Contains(asked.Body, machine) {
		i.t.Errorf("AC4: the page does not name %s:\n%s", machine, asked.Body)
	}
	if err := cmd.Wait(); err != nil {
		i.t.Fatalf("AC4: login: %v\n%s", err, p.log.String())
	}
	if out := p.log.String(); !strings.Contains(out, server+"/device") || !strings.HasSuffix(out, "signed in to "+server+" as ann\n") {
		i.t.Errorf("AC4: login says:\n%s", out)
	}
}

func (i *installed) readBack(b *browsertest.Browser, server string) []ledger.Event {
	i.t.Helper()
	var all []ledger.Event
	for {
		var events []ledger.Event
		page := b.Open(server + "/events?" + url.Values{"factory": {"trial"}, "after": {fmt.Sprint(len(all))}}.Encode())
		if err := json.Unmarshal([]byte(page.Body), &events); err != nil {
			i.t.Fatalf("AC8: %d %s", page.Status, page.Body)
		}
		if len(events) == 0 {
			return all
		}
		all = append(all, events...)
	}
}

func (i *installed) readPages(issuer *oidctest.Issuer, server string, sent func() bool) {
	i.t.Helper()
	file := filepath.Join(i.home, "letter.toml")
	writeFile(i.t, file, "title = \"A letter\"\ntext = \"Dear reader\"\ncategory = \"letter\"\n")
	id := i.raise(file)
	i.until("the letter waits for a person", func() bool { return strings.Contains(i.ok("status"), "answer "+id+" liked") })
	i.until("the letter is sent", sent)
	b := browsertest.New(i.t, nil)
	overview := cloudtest.SignIn(b, issuer, server, cloudtest.Ann, "/")
	if overview.URL.Path != "/f/trial/" || !strings.Contains(overview.Body, "What needs a person: 1") {
		i.t.Fatalf("AC14 of the pages: the person came to %s with %d:\n%s", overview.URL, overview.Status, overview.Body)
	}
	needs := b.Click(overview, "What needs a person: 1")
	if !strings.Contains(needs.Body, "gate liked asks reader") || strings.Contains(needs.Body, "satelle answer") || strings.Contains(needs.Body, "/acts/") {
		i.t.Errorf("AC14 of the pages: what needs a person:\n%s", needs.Body)
	}
	story := b.Click(needs, "A letter")
	for _, want := range []string{"<h1>A letter</h1>", "Dear reader", `<li aria-current="step">draft</li>`, `<td>neat</td><td data-label="Judged by">work</td><td data-label="Verdict">passed</td>`, `<td>liked</td><td data-label="Judged by">reader</td><td data-label="Verdict">under way</td>`} {
		if !strings.Contains(story.Body, want) {
			i.t.Errorf("AC14 of the pages: the story does not show %s:\n%s", want, story.Body)
		}
	}
}

func (i *installed) migrateWhileTheyWork(b *browsertest.Browser, server, hub string) {
	i.t.Helper()
	known := len(store.Schema)
	schema := func(at int) {
		i.t.Helper()
		for name, address := range map[string]string{"satelle-server": server, "satelle-hub": hub} {
			if h := i.healthy(name, address); h.Schema != at {
				i.t.Errorf("AC4 of the schema: %s names version %d, and the database is at %d", name, h.Schema, at)
			}
		}
	}
	schema(known)
	last := store.Schema[known-1]
	later := append(slices.Clone(store.Schema), store.Version{Lowest: last.Lowest, Rights: append([]string{"later SELECT", "later INSERT"}, last.Rights...), Tables: `
CREATE TABLE cloud.later (account bigint NOT NULL REFERENCES cloud.accounts, key text NOT NULL);
ALTER TABLE cloud.accounts ADD COLUMN later text;
ALTER TABLE cloud.credentials ADD COLUMN later text NOT NULL DEFAULT '';
ALTER TABLE cloud.events ADD COLUMN later text;
`})
	holder, err := pgx.Connect(i.t.Context(), i.db.Owner)
	if err != nil {
		i.t.Fatal(err)
	}
	defer holder.Close(context.Background())
	if _, err := holder.Exec(i.t.Context(), "BEGIN; LOCK TABLE cloud.events IN ACCESS SHARE MODE"); err != nil {
		i.t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		pool, err := later.SetUp(i.t.Context(), i.db.Setup(cloudtest.Ann), nil, log.New(io.Discard, "", 0))
		if err == nil {
			pool.Close()
		}
		done <- err
	}()
	for asked, running := 0, true; running; asked++ {
		if asked == 2 {
			if _, err := holder.Exec(i.t.Context(), "COMMIT"); err != nil {
				i.t.Fatal(err)
			}
		}
		select {
		case err := <-done:
			if err != nil || asked < 2 {
				i.t.Fatalf("AC2 of the schema: the later migration, in which each service was asked %d times: %v", asked, err)
			}
			running = false
		default:
		}
		if page := b.Open(server + "/f/trial/"); page.Status != http.StatusOK {
			i.t.Fatalf("AC2 of the schema: while it is migrated the server answers %d\n%s", page.Status, page.Body)
		}
		for _, address := range []string{server, hub} {
			resp, err := http.Get(address + cloud.HealthPath)
			if err != nil {
				i.t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				i.t.Fatalf("AC2 of the schema: while it is migrated %s answers %d", address, resp.StatusCode)
			}
		}
	}
	schema(known + 1)
}

func (i *installed) kept() []ledger.Event {
	i.t.Helper()
	s, err := host.OpenStore(filepath.Join(i.factory, ".satelle", "runtime", "ledger.db"))
	if err != nil {
		i.t.Fatal(err)
	}
	defer s.Close()
	events, err := s.Read(0)
	if err != nil {
		i.t.Fatal(err)
	}
	return events
}

func (i *installed) finding(what string) host.Finding {
	i.t.Helper()
	out, _ := i.satelle("doctor", "--json")
	var found []host.Finding
	if err := json.NewDecoder(strings.NewReader(out)).Decode(&found); err != nil {
		i.t.Fatalf("%v\n%s", err, out)
	}
	at := slices.IndexFunc(found, func(f host.Finding) bool { return f.What == what })
	if at < 0 {
		return host.Finding{What: "nothing"}
	}
	return found[at]
}

func (i *installed) services(server, hub string, issuer *oidctest.Issuer) (hubProgram, serverProgram func(args ...string) *exec.Cmd) {
	return i.command("satelle-hub", "SATELLE_HUB_BASE_URL="+hub, "SATELLE_HUB_DATABASE_URL="+i.db.Hub),
		i.command("satelle-server", "SATELLE_SERVER_BASE_URL="+server, "SATELLE_SERVER_HUB_URL="+hub, "SATELLE_SERVER_SITE_URL=https://site.example",
			"SATELLE_SERVER_DATABASE_URL="+i.db.Server, "SATELLE_SERVER_OIDC_ISSUER="+issuer.URL, "SATELLE_SERVER_OIDC_CLIENT_ID=satelle",
			"SATELLE_SERVER_OIDC_CLIENT_SECRET=provider-secret-1", "SATELLE_SERVER_OIDC_NAMESPACE=stand-in", "SATELLE_SERVER_OWNER_EMAIL=ann@example.com", "SATELLE_SERVER_OWNER_PRINCIPAL=ann",
			"SATELLE_SERVER_HUB_LOGIN="+i.db.HubRole, "SATELLE_SERVER_HUB_PASSWORD="+cloudtest.Password)
}

func TestAMachineSignsInJoinsItsFactoryAndTheServerKeepsItsLedger(t *testing.T) {
	i := install(t)
	i.db = cloudtest.Empty(t)
	issuer := oidctest.New(t, "satelle", "provider-secret-1")
	serverAddr, hubAddr, serverMetrics, hubMetrics := freeAddress(t), freeAddress(t), freeAddress(t), freeAddress(t)
	server, hub := "http://"+serverAddr, "http://"+hubAddr

	hubProgram, serverProgram := i.services(server, hub, issuer)
	wrong := serverProgram("serve", "--addr", serverAddr)
	wrong.Env = append(wrong.Env, "SATELLE_SERVER_DATABASE_URL="+strings.Replace(i.db.Server, cloudtest.Password, "a-wrong-password", 1))
	out, err := wrong.CombinedOutput()
	if said := string(out); err == nil || strings.Count(said, "\n") != 1 || !strings.Contains(said, "the check that the database can be reached failed") || strings.Contains(said, "a-wrong-password") {
		t.Fatalf("AC7: the server with a wrong login: %v\n%s", err, said)
	}
	startHub := func() *program {
		p := i.start(hubProgram("serve", "--addr", hubAddr, "--metrics-addr", hubMetrics))
		i.healthy("satelle-hub", hub)
		return p
	}
	startServer := func() *program {
		p := i.start(serverProgram("serve", "--addr", serverAddr, "--metrics-addr", serverMetrics))
		i.healthy("satelle-server", server)
		return p
	}
	early := i.start(hubProgram("serve", "--addr", hubAddr))
	i.until("the hub that started first says that its database is not ready", func() bool {
		resp, err := http.Get(hub + cloud.HealthPath)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		var h cloud.Health
		return resp.StatusCode == http.StatusServiceUnavailable && json.NewDecoder(resp.Body).Decode(&h) == nil && h.Name == "satelle-hub" && !h.Database
	})
	runningServer := startServer()
	i.healthy("satelle-hub", hub)
	if said := runningServer.log.String(); !strings.Contains(said, "the schema cloud was at version 0 and is at version ") || strings.Index(said, "schema cloud") > strings.Index(said, "listening on") {
		t.Errorf("AC7: the server says\n%s", said)
	}
	i.stop(early)
	runningHub := startHub()

	i.makeFactory()
	if s := i.status(); s.Joined != nil || strings.Contains(i.ok("status"), "joined") || i.finding("satelle-server").What != "nothing" {
		t.Errorf("AC6: a factory that has not joined speaks of a server: %+v", s.Joined)
	}
	if out, err := i.satelle("join"); err == nil || !strings.Contains(out, "satelle login URL") {
		t.Errorf("AC5: join with no sign-in: %v\n%s", err, out)
	}
	b := browsertest.New(t, nil)
	if page := cloudtest.SignIn(b, issuer, server, cloudtest.Ann, "/"); !strings.Contains(page.Body, "No factory has joined yet") {
		t.Fatalf("AC3: %d\n%s", page.Status, page.Body)
	}
	i.login(server, b)
	if out := i.ok("join"); !strings.Contains(out, "joined to "+server+" as trial") {
		t.Errorf("AC5: join says %s", out)
	}
	if s := i.status(); s.Joined == nil || s.Joined.Unsent != uint64(len(i.kept())-1) || s.Joined.SignedIn != "ann" || s.Joined.Server != server {
		t.Errorf("AC6: before serve: %+v", s.Joined)
	}

	serving := i.command("satelle")("serve")
	serving.Dir = i.factory
	work := i.start(serving)
	i.story("one")
	sent := func() bool { return i.status().Joined.Unsent == 0 }
	i.until("everything is sent", sent)
	if out := i.ok("status"); !strings.Contains(out, "joined to "+server+" as trial: signed in as ann, 0 events still to be sent") {
		t.Errorf("AC6: status says\n%s", out)
	}
	for _, what := range []string{"satelle-server", "satelle-hub", "sign-in"} {
		if f := i.finding(what); !f.Works {
			t.Errorf("AC6: doctor finds of %s: %+v", what, f)
		}
	}

	i.stop(runningHub)
	i.story("two")
	i.until("events wait", func() bool { return i.status().Joined.Unsent > 0 })
	other := browsertest.New(t, nil)
	if page := cloudtest.SignIn(other, issuer, server, cloudtest.Ann, "/"); page.Status != http.StatusOK || !strings.Contains(page.Body, "<h1>trial</h1>") {
		t.Errorf("AC9: with the hub stopped, the server answers %d\n%s", page.Status, page.Body)
	}
	if f := i.finding("satelle-hub"); f.Works || !strings.Contains(f.Fix, "satelle-hub serve") {
		t.Errorf("AC6: doctor finds of a stopped hub: %+v", f)
	}
	if f := i.finding("satelle-server"); !f.Works {
		t.Errorf("AC6: doctor finds of the server: %+v", f)
	}
	runningHub = startHub()
	i.until("what waited is sent", sent)

	i.stop(runningServer)
	i.story("three")
	i.until("events are sent with the server stopped", sent)
	if f := i.finding("satelle-server"); f.Works || !strings.Contains(f.Fix, "satelle-server serve") {
		t.Errorf("AC6: doctor finds of a stopped server: %+v", f)
	}
	if f := i.finding("sign-in"); !f.Works {
		t.Errorf("AC9: the sign-in with the server stopped: %+v", f)
	}
	if out, err := i.satelle("logout"); err == nil || !strings.Contains(out, "stays signed in") {
		t.Errorf("AC4: logout with the server stopped: %v\n%s", err, out)
	}
	runningServer = startServer()

	i.readPages(issuer, server, sent)

	i.migrateWhileTheyWork(b, server, hub)
	i.story("four")
	i.until("events are sent after a later migration", sent)
	i.stop(runningHub)
	i.stop(runningServer)
	runningHub, runningServer = startHub(), startServer()
	i.story("five")
	i.until("events are sent to services that started on a later schema", sent)

	i.stop(work)
	work = i.start(func() *exec.Cmd { c := i.command("satelle")("serve"); c.Dir = i.factory; return c }())
	i.until("the last events are sent", sent)
	i.stop(work)
	kept := i.kept()
	read := i.readBack(b, server)
	unsent := int(i.status().Joined.Unsent)
	if len(read) != len(kept)-unsent || !slices.Equal(read, kept[:len(read)]) || ledger.Verify(read) != nil || len(read) < 10 {
		t.Errorf("AC8: %d events were read back of %d, and %d wait", len(read), len(kept), unsent)
	}
	for name, address := range map[string]string{"satelle-server": serverMetrics, "satelle-hub": hubMetrics} {
		resp, err := http.Get("http://" + address + "/metrics")
		if err != nil {
			t.Fatal(err)
		}
		text, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if !regexp.MustCompile(`satelle_database_statements_total\{service="` + name + `",route="[A-Z]+ /[^"]+"\} [1-9]`).Match(text) {
			t.Errorf("AC9: the report of %s:\n%s", name, text)
		}
	}

	config := filepath.Join(i.home, ".config", "satelle", "sign-ins", url.PathEscape(server)+".json")
	secrets := []string{"provider-secret-1", cloudtest.Password}
	token := func() string {
		var kept struct{ Server, Token string }
		if err := json.Unmarshal(readBytes(t, config), &kept); err != nil || kept.Server != server {
			t.Fatalf("AC4: the sign-in that is kept is to %q: %v", kept.Server, err)
		}
		return kept.Token
	}
	secrets = append(secrets, token(), b.Cookie(server, "satelle-session").Value, other.Cookie(server, "satelle-session").Value)
	i.login(server, b)
	secrets = append(secrets, token())
	i.ok("logout")
	if f := i.finding("sign-in"); f.Works || f.Fix != "satelle login "+server {
		t.Errorf("AC6: doctor finds of a sign-in that is gone: %+v", f)
	}
	if out := i.ok("status"); !strings.Contains(out, "run satelle login "+server) {
		t.Errorf("AC6: status with no sign-in says\n%s", out)
	}
	i.stop(runningHub)
	i.stop(runningServer)
	said := i.said.String()
	for n, secret := range secrets {
		if len(secret) < 8 || strings.Contains(said, secret) {
			t.Errorf("AC8: secret %d was printed or logged", n)
		}
		if grep := fixtureCommand(t, "grep", "-rqF", "--", secret, i.factory); grep.Run() == nil {
			t.Errorf("AC4: secret %d is in the factory", n)
		}
	}
	if !bytes.Contains([]byte(said), []byte("requests listening on")) {
		t.Error("the test kept nothing of what the programs said")
	}
}
