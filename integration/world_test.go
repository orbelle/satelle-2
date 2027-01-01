package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/blobtest"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/githubtest"
	"github.com/orbelle/satelle/v2/cloud/oidctest"
	"github.com/orbelle/satelle/v2/cloud/posttest"
	"github.com/orbelle/satelle/v2/cloud/slacktest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const buildThePrograms = `
to=$1
platform=$2
mkdir -p "$to/source" "$to/releases/download" "$to/releases/latest"
go build -o "$to/" ./cmd/satelle-hub ./cmd/satelle-server ./cmd/smoke
git ls-files -z --cached --others --exclude-standard | tar --null --ignore-failed-read -T - -cf - | tar -xf - -C "$to/source"
cd "$to/source"
git init -q -b main
git add -A
for name in older newer; do
	git commit -q --allow-empty -m "$name"
	tag=$(go run ./cmd/dist -release -only "$platform" -out "$to/fresh")
	echo "{\"version\": \"$tag\"}" > "$to/fresh/release.json"
	mv "$to/fresh" "$to/releases/download/$tag"
	ln -s "download/$tag" "$to/releases/$name"
done
ln -s "../newer" "$to/releases/latest/download"
`

type release struct{ program, line string }

var built = sync.OnceValues(func() (releases [2]release, err error) {
	build := toolchainCommand("sh", "-euc", buildThePrograms, "sh", shelf, runtime.GOOS+"/"+runtime.GOARCH)
	build.Dir, build.Env = "..", toolchainEnv(fixtureNamed()...)
	if out, err := build.CombinedOutput(); err != nil {
		return releases, fmt.Errorf("%w\n%s", err, out)
	}
	for i, name := range []string{"older", "newer"} {
		r := release{program: filepath.Join(shelf, "releases", name, "satelle-"+runtime.GOOS+"-"+runtime.GOARCH)}
		line, err := toolchainCommand(r.program, "version").Output()
		if err != nil {
			return releases, err
		}
		r.line = strings.TrimSpace(string(line))
		releases[i] = r
	}
	return releases, nil
})

type world struct {
	t            *testing.T
	older, newer release
	stage        string
	releases     string
	remotes      string
	server       string
	from         string
	db           cloudtest.Database
	issuer       *oidctest.Issuer
	mail         *posttest.Resend
	slack        *slacktest.Slack
	github       *githubtest.GitHub
	contents     *blobtest.Store
	check        *cloudtest.Check
	browser      *browsertest.Browser
	services     []*service
	runs         []*testutil.Program
	machines     []*machine
	leftOpen     bool
}

func newWorld(t *testing.T) *world {
	t.Helper()
	releases, err := built()
	if err != nil {
		t.Fatal(err)
	}
	host := httptest.NewServer(http.FileServer(http.Dir(filepath.Join(shelf, "releases"))))
	t.Cleanup(host.Close)
	root := commandRoot(t)
	w := &world{t: t, older: releases[0], newer: releases[1], stage: filepath.Join(root, "stage"), releases: host.URL, remotes: filepath.Join(root, "remotes")}
	for _, dir := range []string{filepath.Join(w.stage, "sessions"), w.remotes} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

func (w *world) run(cmd *exec.Cmd) *testutil.Program {
	w.t.Helper()
	p := testutil.Start(w.t, cmd)
	w.runs = append(w.runs, p)
	return p
}

func (w *world) kill(p *testutil.Program) {
	w.runs = slices.DeleteFunc(w.runs, func(r *testutil.Program) bool { return r == p })
	p.Kill()
}

func (w *world) stop(p *testutil.Program) {
	w.t.Helper()
	w.runs = slices.DeleteFunc(w.runs, func(r *testutil.Program) bool { return r == p })
	if err := p.Stop(); err != nil {
		w.t.Fatalf("%v was asked to stop: %v\n%s", p.Cmd.Args, err, p.Said())
	}
}

func (w *world) await(what string, done func() bool) {
	w.t.Helper()
	testutil.Await(w.t, what, done, w.said, w.runs...)
}

func (w *world) said() (all string) {
	for _, m := range w.machines {
		if m.factory != "" {
			out, _ := m.satelle("status")
			all += m.name + " says:\n" + out + "\n"
		}
	}
	return all
}

type service struct {
	*testutil.Address
	w       *world
	name    string
	env     []string
	at      string
	program *testutil.Program
}

func (s *service) start() {
	s.w.t.Helper()
	cmd := fixtureCommand(s.w.t, filepath.Join(shelf, s.name), "serve", "--addr", "127.0.0.1:0", "--metrics-addr", "127.0.0.1:0")
	cmd.Env = append(cmd.Env, s.env...)
	s.program = s.w.run(cmd)
	s.w.await(s.name+" says where it listens", func() bool {
		at := regexp.MustCompile(`requests listening on (\S+)\n`).FindStringSubmatch(s.program.Said())
		if at != nil {
			s.at = at[1]
			s.PassTo(s.at)
		}
		return at != nil
	})
	s.w.await(s.name+" answers", func() bool {
		said, err := http.Get(s.URL + "/healthz")
		if err != nil {
			return false
		}
		said.Body.Close()
		return said.StatusCode == http.StatusOK
	})
}

func (s *service) kill() {
	s.PassToNobody()
	s.w.kill(s.program)
}

func (w *world) pages(hub *service) *service {
	w.t.Helper()
	s := &service{Address: testutil.Hold(w.t), w: w, name: filepath.Join(w.from, "satelle-server")}
	s.env = []string{"SATELLE_SERVER_BASE_URL=" + s.URL, "SATELLE_SERVER_HUB_URL=" + hub.URL,
		"SATELLE_SERVER_DATABASE_URL=" + w.db.Server, "SATELLE_SERVER_OIDC_ISSUER=" + w.issuer.URL, "SATELLE_SERVER_OIDC_CLIENT_ID=satelle",
		"SATELLE_SERVER_OIDC_CLIENT_SECRET=provider-secret-1", "SATELLE_SERVER_OIDC_NAMESPACE=stand-in", "SATELLE_SERVER_OWNER_EMAIL=ann@example.com",
		"SATELLE_SERVER_OWNER_PRINCIPAL=ann", "SATELLE_SERVER_HUB_LOGIN=" + w.db.HubRole, "SATELLE_SERVER_HUB_PASSWORD=" + cloudtest.Password}
	if w.mail != nil {
		s.env = append(s.env, "SATELLE_SERVER_RESEND_KEY="+w.mail.Key, "SATELLE_SERVER_RESEND_WEBHOOK_SECRET="+w.mail.Secret,
			"SATELLE_SERVER_MAIL_DOMAIN="+w.mail.Domain, "SATELLE_SERVER_RESEND_URL="+w.mail.URL)
	}
	if w.slack != nil {
		s.env = append(s.env, "SATELLE_SERVER_SLACK_URL="+w.slack.URL, "SATELLE_SERVER_SLACK_CLIENT_ID="+slacktest.ClientID,
			"SATELLE_SERVER_SLACK_CLIENT_SECRET="+slacktest.ClientSecret, "SATELLE_SERVER_SLACK_SIGNING_SECRET="+slacktest.SigningSecret)
	}
	if w.github != nil {
		s.env = append(s.env, "SATELLE_SERVER_GITHUB_URL="+w.github.URL, "SATELLE_SERVER_GITHUB_API_URL="+w.github.URL, "SATELLE_SERVER_GITHUB_APP_ID="+githubtest.ID,
			"SATELLE_SERVER_GITHUB_APP_SLUG="+githubtest.Slug, "SATELLE_SERVER_GITHUB_APP_CLIENT_ID="+githubtest.ClientID,
			"SATELLE_SERVER_GITHUB_APP_CLIENT_SECRET="+githubtest.ClientSecret, "SATELLE_SERVER_GITHUB_APP_PRIVATE_KEY="+w.github.PrivateKey, "SATELLE_SERVER_GITHUB_WEBHOOK_SECRET="+w.github.WebhookSecret)
	}
	if w.contents != nil {
		s.env = append(s.env, "SATELLE_SERVER_ATTACHMENTS_BUCKET="+w.contents.Bucket, "SATELLE_SERVER_ATTACHMENTS_ENDPOINT="+w.contents.Endpoint,
			"SATELLE_SERVER_ATTACHMENTS_ACCESS_KEY_ID="+w.contents.KeyID, "SATELLE_SERVER_ATTACHMENTS_SECRET_ACCESS_KEY="+w.contents.Secret)
	}
	if w.check != nil {
		s.env = append(s.env, "SATELLE_SERVER_CHECK_KEYS="+w.check.Public, "SATELLE_SERVER_CHECK_FACTORY=trial")
	}
	return s
}

func (w *world) signsInAt(s *service) {
	w.t.Helper()
	w.server, w.browser = s.URL, browsertest.New(w.t, nil)
	cloudtest.SignIn(w.browser, w.issuer, w.server, cloudtest.Ann, "/")
}

func (w *world) serveThePages() {
	w.t.Helper()
	w.issuer = oidctest.New(w.t, "satelle", "provider-secret-1")
	if w.db.Server == "" {
		w.db = cloudtest.Empty(w.t)
	}
	hub := &service{Address: testutil.Hold(w.t), w: w, name: filepath.Join(w.from, "satelle-hub")}
	hub.env = []string{"SATELLE_HUB_BASE_URL=" + hub.URL, "SATELLE_HUB_DATABASE_URL=" + w.db.Hub}
	if w.contents != nil {
		hub.env = append(hub.env, "SATELLE_HUB_ATTACHMENTS_BUCKET="+w.contents.Bucket, "SATELLE_HUB_ATTACHMENTS_ENDPOINT="+w.contents.Endpoint,
			"SATELLE_HUB_ATTACHMENTS_ACCESS_KEY_ID="+w.contents.KeyID, "SATELLE_HUB_ATTACHMENTS_SECRET_ACCESS_KEY="+w.contents.Secret)
	}
	server := w.pages(hub)
	w.services = []*service{server, hub}
	for _, s := range w.services {
		s.start()
	}
	w.signsInAt(server)
}

func (w *world) confirmed(cmd *exec.Cmd) {
	w.t.Helper()
	p := testutil.Start(w.t, cmd)
	w.confirms(p)
	w.endsWell(p)
}

func (w *world) endsWell(p *testutil.Program) {
	w.t.Helper()
	if err := p.Wait(); err != nil {
		w.t.Fatalf("%v: %v\n%s", p.Cmd.Args, err, p.Said())
	}
}

func (w *world) confirms(p *testutil.Program) {
	w.t.Helper()
	word := ""
	testutil.Await(w.t, "satelle shows a code", func() bool {
		word = regexp.MustCompile(`\b[A-Z]{4}-[A-Z]{4}\b`).FindString(p.Said())
		return word != ""
	}, func() string { return fmt.Sprintf("%s%v says:\n%s", w.said(), p.Cmd.Args, p.Said()) }, append(w.runs, p)...)
	if _, done := cloudtest.Confirm(w.browser, w.server, word, "approve"); done.Status != http.StatusOK {
		w.t.Fatalf("the page answers %d:\n%s", done.Status, done.Body)
	}
}

func (w *world) pauses(step string) (goOn func()) {
	w.t.Helper()
	at := filepath.Join(w.stage, "pause-"+step)
	writeFile(w.t, at, "")
	return func() {
		w.t.Helper()
		if err := os.Remove(at); err != nil {
			w.t.Fatal(err)
		}
	}
}

func (w *world) open(path string) string {
	w.t.Helper()
	return w.browser.Open(w.server + path).Body
}

func (w *world) item(path string) *browsertest.Page {
	w.t.Helper()
	return w.browser.Follow(w.browser.Open(w.server + path))
}

func (w *world) carriedOut(sent *browsertest.Page) (last *browsertest.Page) {
	w.t.Helper()
	if sent.Status != http.StatusSeeOther {
		w.t.Fatalf("%s answers %d:\n%s", sent.URL, sent.Status, sent.Body)
	}
	at := w.browser.Follow(sent).URL.String()
	if strings.HasSuffix(at, "/now") {
		at = sent.URL.String()
	}
	w.await("the page says that it was carried out", func() bool {
		last = w.browser.Open(at)
		if strings.Contains(last.Body, "was refused") {
			w.t.Fatalf("it was refused:\n%s", last.Body)
		}
		return strings.Contains(last.Body, "was carried out")
	})
	return last
}

func (w *world) pageShows(id, step string) bool {
	w.t.Helper()
	return regexp.MustCompile(`<tr aria-current="step"><td><span class="[^"]*">` + regexp.QuoteMeta(step) + `</span></td>`).MatchString(w.open("/f/trial/stories/" + id))
}

type machine struct {
	w       *world
	name    string
	home    string
	bin     string
	stage   string
	path    string
	env     []string
	factory string
	serving *testutil.Program
}

func (w *world) machine(name string, r release) *machine {
	w.t.Helper()
	root := filepath.Join(commandRoot(w.t), name)
	m := &machine{w: w, name: name, home: homeIn(root), bin: filepath.Join(root, "bin"), stage: w.stage}
	stand := filepath.Join(repoRoot(w.t), "cmd", "satelle", "testdata", "bin")
	m.path = m.bin + ":" + stand + ":" + os.Getenv("PATH")
	m.env = append(isolatedEnv(w.t, root), "PATH="+m.path, "STAGE="+w.stage, "SATELLE_RELEASE_BASE="+w.releases)
	if err := os.MkdirAll(m.bin, 0o700); err != nil {
		w.t.Fatal(err)
	}
	if r.program != "" {
		if err := os.Link(r.program, filepath.Join(m.bin, "satelle")); err != nil {
			w.t.Fatal(err)
		}
	}
	w.machines = append(w.machines, m)
	return m
}

func (m *machine) command(args ...string) *exec.Cmd {
	m.w.t.Helper()
	cmd := fixtureCommand(m.w.t, filepath.Join(m.bin, "satelle"), args...)
	cmd.Env, cmd.Dir = m.env, m.home
	if m.factory != "" {
		cmd.Dir = m.factory
	}
	return cmd
}

func (m *machine) satelle(args ...string) (string, error) {
	m.w.t.Helper()
	out, err := m.command(args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (m *machine) ok(args ...string) string {
	m.w.t.Helper()
	out, err := m.satelle(args...)
	if err != nil {
		m.w.t.Fatalf("on %s satelle %v: %v\n%s", m.name, args, err, out)
	}
	return out
}

func (m *machine) reads(into any, args ...string) {
	m.w.t.Helper()
	out := m.ok(append(args, "--json")...)
	if err := json.Unmarshal([]byte(out), into); err != nil {
		m.w.t.Fatalf("satelle %v: %v\n%s", args, err, out)
	}
}

type standing struct {
	Serving bool
	Runs    []struct{ Item, Step, Worker string }
	Joined  struct {
		Unsent int
		Types  map[int]string
		Hosts  []struct {
			ID                  int
			Version             string
			Prime, This, Serves bool
			Offer               struct{ Type string }
		}
	}
	Session struct {
		There bool
		Heard *time.Time
	}
	Troubles []struct{ Title string }
}

func (s standing) prime() bool {
	for _, h := range s.Joined.Hosts {
		if h.This {
			return h.Prime
		}
	}
	return false
}

func (s standing) otherIs(kind, said string) bool {
	for _, h := range s.Joined.Hosts {
		if !h.This && s.Joined.Types[h.ID] == kind && h.Offer.Type == said {
			return true
		}
	}
	return false
}

func (s standing) workers() int {
	all := map[string]bool{}
	for _, r := range s.Runs {
		all[r.Worker] = true
	}
	return len(all)
}

func (m *machine) status() (s standing) {
	m.w.t.Helper()
	m.reads(&s, "status")
	return s
}

func (m *machine) lackIsListed() (actions int) {
	m.w.t.Helper()
	if testutil.LandlockLacks() == nil {
		return 0
	}
	m.w.await("status lists that agents are not kept from secrets", func() bool {
		return slices.ContainsFunc(m.status().Troubles, func(t struct{ Title string }) bool { return t.Title == "agents kept from secrets: missing" })
	})
	return 1
}

type entry struct {
	At                           time.Time
	Actor, Kind, Did, Item, Step string
	Evidence                     struct {
		Gate, From, To, Schedule, Reason, Agent, For, Worker, SignedIn string
		Set                                                            struct{ Source string }
	}
}

type record []entry

func (m *machine) log() (r record) {
	m.w.t.Helper()
	m.reads(&r, "log")
	return r
}

func (r record) times(item, did, step string) (n int) {
	for _, e := range r {
		if e.Item == item && e.Did == did && e.Step == step && e.Evidence.Gate == "" {
			n++
		}
	}
	return n
}

func (w *world) endedOnce(r record, ids ...string) {
	w.t.Helper()
	for _, id := range ids {
		ends, results := 0, map[string]int{}
		for _, e := range r {
			switch {
			case e.Item != id:
			case e.Did == "moved" && e.Evidence.To == "last":
				ends++
			case e.Did == "finished":
				results[e.Step+" "+e.Evidence.Gate]++
			}
		}
		if ends != 1 {
			w.t.Errorf("the log holds %d ends of %s", ends, id)
		}
		if len(results) == 0 {
			w.t.Errorf("the log holds no result of %s", id)
		}
		for step, n := range results {
			if n != 1 {
				w.t.Errorf("the log holds %d results of %s at %s", n, id, step)
			}
		}
	}
}

type story struct {
	ID, Workflow string
	Ended        bool
	Tags         []string
}

func (m *machine) stories() (all []story) {
	m.w.t.Helper()
	m.reads(&all, "story", "ls")
	return all
}

func (m *machine) ended(ids ...string) bool {
	m.w.t.Helper()
	all := m.stories()
	return !slices.ContainsFunc(ids, func(id string) bool {
		return !slices.ContainsFunc(all, func(s story) bool { return s.ID == id && s.Ended })
	})
}

func (m *machine) raise(title, text string, more ...string) (id string) {
	m.w.t.Helper()
	file := filepath.Join(m.home, "story.toml")
	writeFile(m.w.t, file, fmt.Sprintf("title = %q\ntext = %q\nrepository = \"trial\"\n%s", title, text, strings.Join(more, "\n")))
	return strings.Fields(m.ok("story", "new", file))[0]
}

func (m *machine) login(how ...string) {
	m.w.t.Helper()
	cmd := m.command(append(append([]string{"login"}, how...), m.w.server)...)
	cmd.Dir = m.home
	m.w.confirmed(cmd)
}

func (m *machine) serve() {
	m.w.t.Helper()
	m.serving = m.w.run(m.command("serve"))
}

func (m *machine) works(how ...string) {
	m.w.t.Helper()
	m.login(how...)
	m.ok("join", "--as", "lead", "--no-service")
	m.serve()
}

const (
	coder = "[agents.coder]\nprogram = \"claude\"\nmodel = \"one\"\nfamily = \"claude\"\nlimit = \"2h\"\n"
	small = "name = \"small\"\nstart = \"first\"\n[steps.first]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\ngates = [\"neat\"]\npass = \"second\"\n[steps.second]\ncommand = \"add\"\npass = \"last\"\n[steps.last]\nend = true\n"
	rules = "[gates.neat]\ncommand = \"look\"\n[gates.liked]\nperson = \"reader\"\n[[workflows.rule]]\nworkflow = \"small\"\n"
)

func settings(name, machine string) string {
	return fmt.Sprintf("name = %q\n[machine]\n%s\n[repositories.trial]\npath = \".\"\nbranch = \"main\"\n[people]\nann = [\"reader\"]\n", name, machine)
}

func (m *machine) makeFactory(name string, files map[string]string) {
	t := m.w.t
	t.Helper()
	m.factory = filepath.Join(m.home, name)
	all := map[string]string{
		"satelle.toml":         settings(name, ""),
		"machines.toml":        "max_stories = 1\nmachine_type = \"server\"\n",
		".gitignore":           "/runtime/\n",
		"agents.toml":          coder,
		"skills/do.md":         "Do it.\n",
		"scripts/look":         "#!/bin/sh\necho it is so\n",
		"scripts/add":          "#!/bin/sh\nset -eu\necho \"$SATELLE_TITLE\" >> added\ngit add added\ngit commit -q -m added\n",
		"workflows/small.toml": small,
		"workflows/rules.toml": rules,
	}
	for name, text := range files {
		all[name] = text
	}
	for name, text := range all {
		writeFile(t, filepath.Join(m.factory, ".satelle", name), text)
	}
	git(t, m.factory, "init", "-q", "-b", "main")
	git(t, m.factory, "add", "--all")
	git(t, m.factory, "commit", "-q", "-m", "Start")
	remote := filepath.Join(m.w.remotes, name+".git")
	git(t, m.factory, "clone", "-q", "--bare", m.factory, remote)
	git(t, m.factory, "remote", "add", "origin", remote)
	m.ok("apply")
}

func (m *machine) clones(name string) {
	m.w.t.Helper()
	m.factory = filepath.Join(m.home, name)
	git(m.w.t, m.home, "clone", "-q", filepath.Join(m.w.remotes, name+".git"), m.factory)
}

func (m *machine) boot() {
	t := m.w.t
	t.Helper()
	unit, err := os.ReadFile(filepath.Join(m.home, ".config", "systemd", "user", "satelle.service"))
	if err != nil {
		t.Fatal(err)
	}
	starts := regexp.MustCompile(`(?m)^ExecStart="(.*)" service run$`).FindStringSubmatch(string(unit))
	if starts == nil {
		t.Fatalf("the unit starts nothing:\n%s", unit)
	}
	cmd := fixtureCommand(t, starts[1], "service", "run")
	cmd.Dir, cmd.Env = m.home, append(handedOn(), "HOME="+m.home, "STAGE="+m.stage, "PATH=/usr/bin:/bin")
	for _, e := range regexp.MustCompile(`(?m)^Environment="(.*)"$`).FindAllStringSubmatch(string(unit), -1) {
		cmd.Env = append(cmd.Env, e[1])
	}
	m.w.run(cmd)
}

func readIf(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}
