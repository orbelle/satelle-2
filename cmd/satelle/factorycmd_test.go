package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// AC2: origins compare after removing userinfo and a trailing .git.
func TestNormalOrigin(t *testing.T) {
	same := [][2]string{
		{"git@github.com:orbelle/satelle-2.git", "github.com:orbelle/satelle-2"},
		{"git@github.com:orbelle/satelle-2.git", "deploy@github.com:orbelle/satelle-2"},
		{"https://user:secret@example.com/a/b.git", "https://example.com/a/b"},
		{"https://example.com/a/b/", "HTTPS://example.com/a/b.git"},
		{"/srv/git/app.git", "/srv/git/app"},
		{"ssh://git@host:2222/x.git", "ssh://host:2222/x"},
	}
	for _, p := range same {
		if !sameOrigin(p[0], p[1]) {
			t.Errorf("%q and %q should match (%q, %q)", p[0], p[1], normalOrigin(p[0]), normalOrigin(p[1]))
		}
	}
	differ := [][2]string{
		{"git@github.com:orbelle/satelle-2.git", "git@github.com:orbelle/satelle-2-infra.git"},
		{"https://example.com/a/b", "https://example.org/a/b"},
		{"/srv/git/app.git", "/srv/git/lib.git"},
	}
	for _, p := range differ {
		if sameOrigin(p[0], p[1]) {
			t.Errorf("%q and %q should differ", p[0], p[1])
		}
	}
}

// AC3: the absolute paths a member command names, and the {scripts} fix.
func TestHostPaths(t *testing.T) {
	got := hostPaths(`sh /home/x/factory/.satelle/scripts/land.sh {sha} {main} {remote}`)
	if len(got) != 1 || got[0] != "/home/x/factory/.satelle/scripts/land.sh" {
		t.Fatalf("paths %q", got)
	}
	if fix := portableFix(got[0]); !strings.Contains(fix, "{scripts}/land.sh") {
		t.Fatalf("fix %q does not suggest {scripts}", fix)
	}
	for _, cmd := range []string{"env XDG_CACHE_HOME=/var/tmp/x go test ./...", "sh {scripts}/land.sh {sha}", "go vet ./...", "a / b"} {
		if got := hostPaths(cmd); len(got) != 0 {
			t.Errorf("%q: unexpected paths %q", cmd, got)
		}
	}
	if got := hostPaths(`"/opt/tool" '/opt/other';`); len(got) != 2 {
		t.Errorf("quoted paths: %q", got)
	}
}

// AC5: an agent whose launch program is missing warns while every station
// and roster it serves keeps another installed agent, and fails otherwise.
func TestAgentChecks(t *testing.T) {
	bin := t.TempDir()
	present := filepath.Join(bin, "present-cli")
	if err := os.WriteFile(present, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := &policy.Policy{}
	p.Agents = map[string]kernel.Agent{
		"here":   {Launch: []string{present}},
		"backup": {Launch: []string{filepath.Join(bin, "missing-cli")}},
		"only":   {Launch: []string{"satelle-test-no-such-cli"}},
		"idle":   {Launch: []string{"satelle-test-no-such-cli"}}, // named by no station or roster
	}
	p.Rosters = map[string][]string{"code-review": {"here", "backup"}}
	p.Workflows = map[string]kernel.Flow{"delivery": {Stations: map[string]kernel.Station{
		"code":  {Agent: "only"},
		"done":  {Terminal: true},
		"check": {Agent: "here"},
	}}}
	checks := (&factoryHost{decl: p}).agentChecks()
	got := map[string]hostCheck{}
	for _, c := range checks {
		got[c.Subject] = c
	}
	if c := got["here"]; c.Status != statusPass || !strings.Contains(c.Detail, present) {
		t.Errorf("installed agent: %+v", c)
	}
	if c := got["backup"]; c.Status != statusWarn || c.Fix == "" {
		t.Errorf("missing agent with a backup: %+v", c)
	}
	if c := got["only"]; c.Status != statusFail || !strings.Contains(c.Detail, "station delivery/code") || !strings.Contains(c.Fix, "satelle-test-no-such-cli") {
		t.Errorf("missing agent alone at a station: %+v", c)
	}
	if _, ok := got["idle"]; ok || len(checks) != 3 {
		t.Errorf("only agents a station or roster names are reported: %+v", checks)
	}
}

func TestAC2FactoryDoctorAgentsWarnsAtEachStationDispatchingAHeadlessClaude(t *testing.T) {
	bin := t.TempDir()
	claude := filepath.Join(bin, "claude")
	if err := os.WriteFile(claude, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := &policy.Policy{}
	p.Agents = map[string]kernel.Agent{
		"writer": {Harness: "claude", Family: "anthropic", Launch: []string{claude, "-p", "{prompt}", "--permission-mode", "acceptEdits"}},
		"auto":   {Harness: "claude", Family: "anthropic", Launch: []string{claude, "-p", "{prompt}", "--permission-mode", "auto"}},
	}
	p.Rosters = map[string][]string{"code-review": {"writer"}}
	p.Workflows = map[string]kernel.Flow{
		"delivery":  {Stations: map[string]kernel.Station{"code": {Agent: "writer"}, "check": {Agent: "auto"}, "done": {Terminal: true}}},
		"substrate": {Stations: map[string]kernel.Station{"edit": {Agent: "writer"}}},
	}
	headless := func(h *factoryHost) map[string]hostCheck {
		got := map[string]hostCheck{}
		for _, c := range h.agentChecks() {
			if strings.Contains(c.Detail, kernel.HeadlessPermissionCode) {
				got[c.Subject] = c
			}
		}
		return got
	}
	got := headless(&factoryHost{decl: p})
	if len(got) != 2 {
		t.Fatalf("AC2: want the two stations that dispatch writer: %+v", got)
	}
	for _, station := range []string{"station delivery/code", "station substrate/edit"} {
		c := got[station]
		if c.Status != statusWarn || !strings.Contains(c.Detail, "dispatches agent writer") || !strings.Contains(c.Detail, "--permission-mode acceptEdits") ||
			!strings.Contains(c.Fix, "--permission-mode auto with --output-format stream-json --verbose") || !strings.Contains(c.Fix, "satelle advisory accept 'headless-permission-mode@.satelle/agents.toml:agents.writer.launch.permission-mode=acceptEdits'") {
			t.Errorf("AC2: %s: %+v", station, c)
		}
	}
	accepted := &factory.State{Accepted: map[string]factory.Acceptance{"headless-permission-mode@.satelle/agents.toml:agents.writer.launch.permission-mode=acceptEdits": {By: "owner", Why: "reviewed"}}}
	if got := headless(&factoryHost{decl: p, state: accepted}); len(got) != 0 {
		t.Errorf("AC5: an accepted advisory is reported again: %+v", got)
	}
	writer := p.Agents["writer"]
	writer.Launch = []string{claude, "-p", "{prompt}", "--permission-mode", "plan"}
	p.Agents["writer"] = writer
	if got := headless(&factoryHost{decl: p, state: accepted}); len(got) != 2 {
		t.Errorf("AC5: accepting one mode accepted another: %+v", got)
	}
}

// AC6: the hub's three cases: joined (reachable or not, credential,
// device grant), a local hub, and not joined.
func TestHubChecks(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var heads int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead && r.URL.Path == "/healthz" && r.Header.Get("Authorization") == "" {
			heads++
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	state := &factory.State{Authority: kernel.Authority{
		"bob": {Person: true, Roles: []string{"owner"}},
		"m1":  {Roles: []string{factory.DriverRole}},
	}}
	joined := &factoryHost{state: state, principal: "bob", runtime: "/r"}
	joined.local.Hub, joined.local.Auth = srv.URL, policy.AuthLogin
	byStatus := func(checks []hostCheck) map[string]hostCheck {
		out := map[string]hostCheck{}
		for _, c := range checks {
			out[c.Subject] = c
		}
		return out
	}
	ctx := context.Background()

	// Reachable, but no sign-in entry: the credential fails.
	got := byStatus(joined.hubChecks(ctx))
	if c := got[srv.URL]; c.Status != statusPass || heads != 1 {
		t.Fatalf("reachable hub: %+v (heads %d)", c, heads)
	}
	if c := got["sign-in"]; c.Status != statusFail || !strings.Contains(c.Fix, "satelle login "+srv.URL) {
		t.Fatalf("missing sign-in: %+v", c)
	}
	// Signed in as a person: passes, and the driver's device grant is warned.
	resource := hub.ResourceOf(srv.URL)
	if err := hub.SaveCredential(hub.Credential{Resource: resource, Principal: "bob", Kind: hub.KindPerson, AccessToken: "t1", Expires: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	got = byStatus(joined.hubChecks(ctx))
	if c := got["sign-in"]; c.Status != statusPass {
		t.Fatalf("signed in: %+v", c)
	}
	if c := got["device grant m1"]; c.Status != statusWarn || c.Fix != "satelle login "+srv.URL+" --device --as m1 (a person with role owner approves it)" {
		t.Fatalf("no device grant: %+v", c)
	}
	// An expired device grant is no grant: serve cannot drive with it.
	if err := hub.SaveCredential(hub.Credential{Resource: resource, Principal: "m1", Kind: hub.KindDevice, Host: "nuc", AccessToken: "t0", Expires: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if c := byStatus(joined.hubChecks(ctx))["device grant m1"]; c.Status != statusWarn || !strings.Contains(c.Detail, "expired") ||
		c.Fix != "satelle login "+srv.URL+" --device --as m1 (a person with role owner approves it)" {
		t.Fatalf("expired device grant: %+v", c)
	}
	if err := hub.SaveCredential(hub.Credential{Resource: resource, Principal: "m1", Kind: hub.KindDevice, Host: "nuc", AccessToken: "t2"}); err != nil {
		t.Fatal(err)
	}
	if c := byStatus(joined.hubChecks(ctx))["device grant m1"]; c.Status != statusPass {
		t.Fatalf("device grant held: %+v", c)
	}
	if c := byStatus(joined.hubChecks(ctx))["sign-in"]; c.Status != statusPass || !strings.Contains(c.Detail, "as m1") {
		t.Fatalf("the host's one sign-in is not the principal that joined: %+v", c)
	}
	// A hub that does not answer fails, naming the URL and the error.
	srv.Close()
	if c := byStatus(joined.hubChecks(ctx))[srv.URL]; c.Status != statusFail || !strings.Contains(c.Detail, srv.URL) || !strings.Contains(c.Detail, "within 10s") {
		t.Fatalf("unreachable hub: %+v", c)
	}
	// A token-file join with its file gone fails.
	tokenJoin := &factoryHost{state: state}
	tokenJoin.local.Hub, tokenJoin.local.TokenFile = srv.URL, filepath.Join(t.TempDir(), "hub.token")
	if c := byStatus(tokenJoin.hubChecks(ctx))["token file"]; c.Status != statusFail {
		t.Fatalf("missing token file: %+v", c)
	}

	// A local ledger: this host is the hub, and nobody else can join yet.
	local := (&factoryHost{state: state, runtime: "/r"}).hubChecks(ctx)
	if len(local) != 2 || local[0].Status != statusPass || !strings.Contains(local[0].Detail, "this host is the hub") ||
		local[1].Status != statusWarn || !strings.Contains(local[1].Detail, "SPEC 22.1") {
		t.Fatalf("local hub: %+v", local)
	}
	// Neither: not joined, naming both ways to join (and the declared hub).
	none := &factoryHost{decl: &policy.Policy{}}
	none.decl.Hub = "https://hub.example"
	out := none.hubChecks(ctx)
	if len(out) != 1 || out[0].Status != statusFail || out[0].Subject != "not joined" ||
		out[0].Fix != "satelle login https://hub.example (a sign-in hub), or satelle hub join https://hub.example --token-file FILE" {
		t.Fatalf("not joined: %+v", out)
	}
}

// AC6: the checks another story adds to satelle doctor print "not checked",
// naming the story file, in a build without them.
func TestNotChecked(t *testing.T) {
	out := notChecked()
	if len(out) != 2 || !strings.Contains(out[0].Detail, "not checked") || !strings.Contains(out[0].Detail, harnessStory) ||
		!strings.Contains(out[1].Detail, "not checked") || !strings.Contains(out[1].Detail, serviceStory) {
		t.Fatalf("%+v", out)
	}
}

// AC1: one line per check, with its status and subject, and the fix for a
// warn or a fail.
func TestCheckLine(t *testing.T) {
	if got := checkLine(pass("member", "app", "checkout /x")); got != "pass  member    app: checkout /x" {
		t.Errorf("%q", got)
	}
	if got := checkLine(fail("member", "app", "no entry", "satelle factory setup --clone")); got != "fail  member    app: no entry  fix: satelle factory setup --clone" {
		t.Errorf("%q", got)
	}
	if got := doctorSummary([]hostCheck{pass("a", "b", "c"), warn("a", "b", "c", "d"), fail("a", "b", "c", "d"), fail("a", "b", "c", "d")}); got != "factory doctor: 1 pass, 1 warn, 2 fail" {
		t.Errorf("%q", got)
	}
}

// AC11: init in a fresh clone of an existing factory refuses and changes
// nothing: it names login and factory setup and never advises moving
// .satelle/ aside.
func TestInitInAFreshCloneOfAFactory(t *testing.T) {
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "maintenance.auto=false", "-c", "gc.auto=0"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	project := filepath.Join(repo, ".satelle")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "satelle.toml"), []byte("name = \"fac\"\nmode = \"observe\"\n[members.self]\norigin = \"git@example.com:fac.git\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".gitignore"), []byte(projectIgnores), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-q", "-m", "factory")
	before := listTree(t, repo)
	err := initProject(repo)
	if err == nil {
		t.Fatal("init succeeded in a clone of an existing factory")
	}
	msg := err.Error()
	// sto_441fb15e AC2: both paths by name, joining the hub and the first host.
	for _, want := range []string{"existing factory", "new host", "satelle login URL", "satelle hub join", "satelle factory setup", "Set this host up instead", "grants the declared [principals]", "satelle init --first-ledger"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q: %s", want, msg)
		}
	}
	if strings.Contains(msg, "mv ") || strings.Contains(msg, "move the old directory aside") {
		t.Errorf("message advises moving .satelle/ aside: %s", msg)
	}
	if after := listTree(t, repo); after != before {
		t.Fatalf("init changed the checkout:\n%s\n---\n%s", before, after)
	}
	// An untracked satelle.toml without a ledger keeps the old advice.
	other := t.TempDir()
	if err := os.MkdirAll(filepath.Join(other, ".satelle"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, ".satelle", "satelle.toml"), []byte("name = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := initProject(other); err == nil || strings.Contains(err.Error(), "existing factory") {
		t.Fatalf("an untracked install is not a factory clone: %v", err)
	}
}

func listTree(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		data := []byte(nil)
		if info.Mode().IsRegular() {
			data, _ = os.ReadFile(p)
		}
		b.WriteString(rel + " " + info.Mode().String() + " " + string(data) + "\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// AC7, AC13: satelle help commands documents factory doctor and setup, the
// JSON fields, and when to use init and when setup; docs/RUN.md has the
// runbook for adding a host.
func TestFactoryCommandsDocumented(t *testing.T) {
	topic, ok := help.Lookup("commands")
	if !ok {
		t.Fatal("no commands topic")
	}
	for _, want := range []string{"satelle factory doctor [--json] [--root DIR]", "satelle factory setup [--no-clone] [--root DIR]",
		"host, os, arch, version, commit", "check, subject, status, detail, fix", "init creates a new factory"} {
		if !strings.Contains(topic.Body, want) {
			t.Errorf("satelle help commands lacks %q", want)
		}
	}
	run, err := os.ReadFile(filepath.Join("..", "..", "docs", "RUN.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(run)
	start := strings.Index(doc, "## Add a host to a factory")
	if start < 0 {
		t.Fatal("docs/RUN.md has no \"Add a host to a factory\" runbook")
	}
	section := doc[start:]
	at := 0
	for _, step := range []string{"git clone", "satelle login URL", "satelle factory setup", "satelle login URL --device --as PRINCIPAL", "satelle service install", "satelle factory doctor", "Host check failed", "repair: satelle factory\nsetup"} {
		i := strings.Index(section[at:], step)
		if i < 0 {
			t.Fatalf("the runbook lacks %q after position %d", step, at)
		}
		at += i + len(step)
	}
	if !strings.Contains(doc, "satelle init") {
		t.Error("docs/RUN.md does not say when to use init")
	}
}

func selfHost(control, checkout, worktrees string) *factoryHost {
	h := &factoryHost{control: control, decl: &policy.Policy{}}
	h.local.Members = map[string]struct{ Checkout, Worktrees string }{"self": {checkout, worktrees}}
	return h
}

func TestAC1SelfCheckRepairsAnUnusableCheckoutFromTheControlCheckout(t *testing.T) {
	control := t.TempDir()
	file := filepath.Join(control, "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	add := "satelle member add self --checkout " + control + " --worktrees " + control + "-wt"
	for name, checkout := range map[string]string{
		"missing":       filepath.Join(control, "gone"),
		"not directory": file,
		"relative":      "relative/self",
	} {
		for _, worktrees := range []string{"", filepath.Join(control, "elsewhere-wt")} {
			c := selfHost(control, checkout, worktrees).selfCheck()
			if c.Status != statusFail || !strings.Contains(c.Detail, "checkout "+checkout+" is not a directory") ||
				c.Fix != add {
				t.Fatalf("%s checkout, worktrees %q: %+v", name, worktrees, c)
			}
		}
	}
}

func TestAC1SelfCheckOffersSetupOnlyWhenSetupWouldRegisterSelf(t *testing.T) {
	control := t.TempDir()
	add := "satelle member add self --checkout " + control + " --worktrees " + control + "-wt"
	none := selfHost(control, "", "").selfCheck()
	if none.Status != statusFail || none.Fix != add+" (or satelle factory setup)" {
		t.Fatalf("no worktree root: %+v", none)
	}
	inside := selfHost(control, "", filepath.Join(control, "wt")).selfCheck()
	if inside.Status != statusFail || !strings.Contains(inside.Detail, "inside the checkout") || inside.Fix != add {
		t.Fatalf("worktree root inside the checkout: %+v", inside)
	}
	relative := selfHost(control, control, "wt").selfCheck()
	if relative.Status != statusFail || relative.Fix != add {
		t.Fatalf("relative worktree root: %+v", relative)
	}
}
