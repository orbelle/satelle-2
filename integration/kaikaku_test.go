package integration

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/policy"
	"golang.org/x/sys/unix"
)

// The kaikaku and andon packs, applied with jidoka-delivery, are a clean
// policy. A station rename needs a migration map. After the substrate
// workflow is applied a person cannot apply, and a bare SATELLE_ITEM cannot
// either: the item is not at the apply station yet. Requests show in the frame and the TUI, and a repeated fault opens
// one correction story on substrate.
func TestKaikakuAndonThroughTheCLI(t *testing.T) {
	c := newCLI(t)
	repo := filepath.Join(testutil.TempDir(t), "app")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	project := filepath.Join(repo, ".satelle")
	copyPack(t, "jidoka-delivery", project)
	writeFile(t, filepath.Join(project, "workflows", "delivery.toml"), runnableDeliveryTOML)
	c.expect(0, repo, "principal", "add", "claude", "--kind", "agent", "--roles", "developer,planner")
	c.expect(0, repo, "principal", "add", "grok", "--kind", "agent", "--roles", "reviewer")
	commit(t, repo, "delivery")
	c.expect(0, repo, "policy", "apply", "main")

	first := raise(t, c, repo, "Show the holder", "")
	second := raise(t, c, repo, "Show the station", "")
	if st := station(t, c, repo, first); st != "code" {
		t.Fatalf("intake left %s at %s, not code", first, st)
	}

	flow := filepath.Join(project, "workflows", "delivery.toml")
	text := read(t, flow)
	text = strings.Replace(text, "version = 1", "version = 2", 1)
	text = strings.ReplaceAll(text, `"code"`, `"implement"`)
	text = strings.Replace(text, "[stations.code]", "[stations.implement]", 1)
	writeFile(t, flow, text)
	commit(t, repo, "rename code without a map")
	if out := c.expect(2, repo, "policy", "apply", "HEAD"); !strings.Contains(out, "migration") {
		t.Fatal(out)
	}
	if station(t, c, repo, first) != "code" {
		t.Fatal("a refused apply moved the story")
	}
	writeFile(t, flow, text+"\n[migrate.from.1]\nstations = { code = \"implement\" }\n")
	commit(t, repo, "map code to implement")
	if out := c.expect(0, repo, "policy", "apply", "HEAD"); !strings.Contains(out, "migrated "+first+" delivery/code -> implement") || !strings.Contains(out, "migrated "+second) {
		t.Fatal(out)
	}
	if station(t, c, repo, first) != "implement" || station(t, c, repo, second) != "implement" {
		t.Fatalf("stations %s %s", station(t, c, repo, first), station(t, c, repo, second))
	}

	overlayKaikaku(t, project)
	if out := c.expect(0, repo, "validate"); !strings.Contains(out, "0 advisories") || strings.Contains(out, "no-process-route") || strings.Contains(out, "no-andon") || strings.Contains(out, "no-constitution") || strings.Contains(out, "ungated-apply") {
		t.Fatalf("combined policy: %s", out)
	}
	commit(t, repo, "kaikaku and andon")
	c.expect(0, repo, "policy", "apply", "HEAD")

	change := raise(t, c, repo, "Record the process route", "substrate")
	if station(t, c, repo, change) != "propose" {
		t.Fatalf("process story at %s", station(t, c, repo, change))
	}
	flow = filepath.Join(project, "workflows", "substrate.toml")
	writeFile(t, flow, strings.Replace(read(t, flow), "version = 1", "version = 2", 1))
	commit(t, repo, "substrate v2")
	if out := c.expect(2, repo, "policy", "apply", "HEAD"); !strings.Contains(out, "apply station") {
		t.Fatal(out)
	}
	code, out, errOut := c.exec(repo, "", []string{"SATELLE_ITEM=" + change}, "policy", "apply", "HEAD")
	if code != 2 || !strings.Contains(out+errOut, "action is apply") {
		t.Fatalf("apply before the item reaches apply: %d %s %s", code, out, errOut)
	}

	ask := filepath.Join(testutil.TempDir(t), "ask.toml")
	writeFile(t, ask, `kind = "decision"
policy = "paid-service"
question = "Pay for the lookup API?"
why_unsettled = "The free tier is not enough."
[[options]]
id = "pay"
label = "Pay"
consequence = "About USD 40 a month."
[[options]]
id = "stop"
label = "Stop"
consequence = "Acceptance 2 stays unmet."
`)
	req := firstLine(c.expect(0, repo, "ask", "--file", ask, "--item", first))
	var fr frame.Frame
	if err := json.Unmarshal([]byte(c.expect(0, repo, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	if len(fr.Approvals) != 1 || fr.Approvals[0].ID != req || fr.Approvals[0].Question != "Pay for the lookup API?" {
		t.Fatalf("approvals: %+v", fr.Approvals)
	}
	if plain := c.expect(0, repo, "tui", "--once"); !strings.Contains(plain, "1 approvals") {
		t.Fatal(plain)
	}
	if err := json.Unmarshal([]byte(c.expect(0, repo, "tui", "--once", "--json")), &fr); err != nil || len(fr.Approvals) != 1 {
		t.Fatalf("tui json: %+v %v", fr.Approvals, err)
	}
	if out := c.expect(2, repo, "-actor", "claude", "answer", req, "pay"); !strings.Contains(out, "-actor") {
		t.Fatalf("agent posed as a person: %s", out)
	}
	c.expectTTY(0, repo, "answer", req, "pay")
	if err := json.Unmarshal([]byte(c.expect(0, repo, "status", "--json")), &fr); err != nil || len(fr.Approvals) != 0 {
		t.Fatalf("after answer: %+v %v", fr.Approvals, err)
	}
	waiting := false
	for _, s := range fr.Stories {
		if s.ID == first && s.Waiting != nil {
			waiting = true
		}
	}
	if waiting {
		t.Fatal("the story still waits on the answered request")
	}
	code, out, errOut = c.exec(repo, "", []string{"SATELLE_ITEM=" + first}, "answer", req, "pay")
	if code != 2 {
		t.Fatalf("answered under an item: %d %s %s", code, out, errOut)
	}
	// The answered request is closed, so the same question can be asked again.
	// A second copy while that one is open is refused.
	dup := firstLine(c.expect(0, repo, "ask", "--file", ask, "--item", first))
	if out := c.expect(2, repo, "ask", "--file", ask, "--item", first); !strings.Contains(out, dup) {
		t.Fatal(out)
	}

	if out := c.expect(0, repo, "fault", first, "--gate", "unit", "--finding", "TestHolder"); strings.Contains(out, "correction ") {
		t.Fatal(out)
	}
	out = c.expect(0, repo, "fault", second, "--gate", "unit", "--finding", "TestHolder")
	corr := ""
	for _, line := range strings.Split(out, "\n") {
		if id, ok := strings.CutPrefix(line, "correction "); ok {
			corr = id
		}
	}
	if corr == "" {
		t.Fatal(out)
	}
	if out := c.expect(0, repo, "fault", first, "--gate", "unit", "--finding", "TestHolder"); strings.Contains(out, "correction ") {
		t.Fatal(out)
	}
	if out := c.expect(0, repo, "fault", first, "--gate", "unit", "--finding", "unclassified"); strings.Contains(out, "correction ") {
		t.Fatal(out)
	}
	s, err := factory.ReadSnapshot(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	it := s.Items[corr]
	if it == nil || it.Fields["origin"] != "jidoka" || it.Workflow != "substrate" ||
		!strings.Contains(it.Fields["evidence"], first) || !strings.Contains(it.Fields["evidence"], second) ||
		!strings.HasPrefix(it.Fields["title"], "Correct process: unit") {
		t.Fatalf("correction item: %+v", it)
	}
	n := 0
	for _, item := range s.Items {
		if item.Fields["origin"] == "jidoka" && !item.Done {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d open corrections", n)
	}
}

func copyPack(t *testing.T, name, dest string) {
	t.Helper()
	sub, err := fs.Sub(policy.Packs, "packs/"+name)
	if err != nil {
		t.Fatal(err)
	}
	if err := fs.WalkDir(sub, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(dest, path)
		if d.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		data, err := fs.ReadFile(sub, path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0644)
	}); err != nil {
		t.Fatal(err)
	}
}

func copyPackFile(t *testing.T, pack, name, dest string) {
	t.Helper()
	data, err := fs.ReadFile(policy.Packs, "packs/"+pack+"/"+name)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dest, string(data))
}

func overlayKaikaku(t *testing.T, project string) {
	t.Helper()
	copyPackFile(t, "kaikaku", "workflows/substrate.toml", filepath.Join(project, "workflows", "substrate.toml"))
	copyPackFile(t, "andon", "requests.toml", filepath.Join(project, "requests.toml"))
	copyPackFile(t, "kaikaku", "constitution.md", filepath.Join(project, "constitution.md"))
	gates := read(t, filepath.Join(project, "gates.toml"))
	if !strings.Contains(gates, "process-approve") {
		writeFile(t, filepath.Join(project, "gates.toml"), gates+`
validate = { kind = "check", command = "validate" }
constitution = { kind = "judge", skill = "constitution-review", roster = "constitution", panel = 1, combine = "all" }
process-approve = { kind = "approval", role = "reviewer" }
`)
	}
	agents := read(t, filepath.Join(project, "agents.toml"))
	if !strings.Contains(agents, "constitution") {
		writeFile(t, filepath.Join(project, "agents.toml"), agents+"constitution = [\"grok\"]\n")
	}
	settings := read(t, filepath.Join(project, "satelle.toml"))
	settings = strings.Replace(settings, "refusals = 3\n", "refusals = 3\ncorrection = \"substrate\"\n", 1)
	settings = strings.Replace(settings, "pr = \"sh .satelle/scripts/pr.sh\"\n",
		"pr = \"sh .satelle/scripts/pr.sh\"\nvalidate = \"satelle validate --rev\"\nland = \"sh .satelle/scripts/land.sh\"\n", 1)
	writeFile(t, filepath.Join(project, "satelle.toml"), settings)
}

func raise(t *testing.T, c *cli, repo, title, workflow string) string {
	t.Helper()
	front := "title = \"" + title + "\"\ncategory = \"feature\"\n"
	if workflow != "" {
		front += "workflow = \"" + workflow + "\"\n"
		if workflow == "substrate" {
			front = "title = \"" + title + "\"\ncategory = \"process\"\nworkflow = \"" + workflow + "\"\n"
		}
	}
	path := filepath.Join(testutil.TempDir(t), title+".md")
	writeFile(t, path, "+++\n"+front+"+++\n## Description\nAs an operator, I want "+title+", so that the factory shows it.\n\n## Acceptance criteria\n1. Given a story, when it is raised, then it stands on its station.\n")
	return firstLine(c.expect(0, repo, "story", "new", path))
}

func station(t *testing.T, c *cli, repo, id string) string {
	t.Helper()
	var fr frame.Frame
	if err := json.Unmarshal([]byte(c.expect(0, repo, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	for _, s := range fr.Stories {
		if s.ID == id {
			return s.Station
		}
	}
	t.Fatalf("no story %s", id)
	return ""
}

// expectTTY runs satelle with stdin on a terminal, which answer requires.
func (c *cli) expectTTY(code int, dir string, args ...string) string {
	c.t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		c.t.Fatal(err)
	}
	defer master.Close()
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		c.t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		c.t.Fatal(err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		c.t.Fatal(err)
	}
	defer slave.Close()
	cmd := exec.Command(c.bin, args...)
	cmd.Dir, cmd.Stdin = dir, slave
	cmd.Env = cleanEnv(c.env...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	if _, ok := runErr.(*exec.ExitError); runErr != nil && !ok {
		c.t.Fatal(runErr)
	}
	if cmd.ProcessState.ExitCode() != code {
		c.t.Fatalf("satelle %v: exit %d, want %d\n%s%s", args, cmd.ProcessState.ExitCode(), code, stdout.String(), stderr.String())
	}
	return stdout.String() + stderr.String()
}

// A substrate story is the policy writer. Until the driver performs the
// agent-less stations, the owner lands and applies. The landed tip has to
// contain the reviewed revision and the same .satelle tree.
func TestSubstrateStoryLandsAndApplies(t *testing.T) {
	// The checks it runs in process take the per-user gate queue slot, which
	// a gate running this test already holds: queue in a cache of its own.
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	c := newCLI(t)
	t.Setenv("PATH", filepath.Dir(c.bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := filepath.Join(t.TempDir(), "reviewer")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' APPROVED\n"), 0700); err != nil {
		t.Fatal(err)
	}
	repo, project, root, _ := worktreeRepoWith(t, c, func(project string) {
		copyPackFile(t, "kaikaku", "workflows/substrate.toml", filepath.Join(project, "workflows", "substrate.toml"))
		copyPackFile(t, "kaikaku", "skills/constitution-review.md", filepath.Join(project, "skills", "constitution-review.md"))
		writeFile(t, filepath.Join(project, "gates.toml"), read(t, filepath.Join(project, "gates.toml"))+`
validate = { kind = "check", command = "validate" }
constitution = { kind = "judge", skill = "constitution-review", roster = "constitution", panel = 1, combine = "all" }
process-approve = { kind = "approval", role = "reviewer" }
`)
		settings := read(t, filepath.Join(project, "satelle.toml"))
		settings = strings.Replace(settings, "[members.self]\n", "[members.self]\ndefault_workflow = \"delivery\"\n", 1)
		settings = strings.Replace(settings, "test = \"go test ./...\"\n",
			"test = \"go test ./...\"\nvalidate = \"satelle validate --rev\"\nland = \"git fetch -q origin && git -c user.name=Fixture -c user.email=fixture@example.com merge --no-ff --no-edit origin/story/$1\"\n", 1)
		writeFile(t, filepath.Join(project, "satelle.toml"), settings)
		writeFile(t, filepath.Join(project, "agents.toml"), read(t, filepath.Join(project, "agents.toml"))+fmt.Sprintf(`
[agents.grok]
harness = "grok"
family = "xai"
launch = [%q, "{prompt}"]
read_only = true
[rosters]
constitution = ["grok"]
`, script))
		c.expect(0, filepath.Dir(project), "principal", "add", "grok", "--kind", "agent", "--roles", "reviewer")
	})
	if helpText := c.expect(0, repo, "help", "kaikaku"); !strings.Contains(helpText, "apply station") || !strings.Contains(helpText, "satelle land") || !strings.Contains(helpText, "role owner") {
		t.Fatalf("help does not say who lands and applies: %s", helpText)
	}
	f, err := factory.Open(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	id := raise(t, c, repo, "Record the process route", "substrate")
	tip := landStory(t, c, f, repo, project, root, id)
	if st := station(t, c, repo, id); st != "apply" {
		t.Fatalf("after land: %s", st)
	}
	policyRev := snapshotOf(t, project).Policy.Revision
	code, out, errOut := c.exec(repo, "", []string{"SATELLE_ITEM=" + id}, "-actor", "claude", "policy", "apply", "HEAD")
	if code != 2 {
		t.Fatalf("agent apply: %d %s %s", code, out, errOut)
	}
	if snapshotOf(t, project).Policy.Revision != policyRev || station(t, c, repo, id) != "apply" {
		t.Fatal("an agent apply changed the policy or the station")
	}
	code, out, errOut = c.exec(repo, "", []string{"SATELLE_ITEM=" + id}, "policy", "apply", "HEAD")
	if code != 0 || !strings.Contains(out, tip) {
		t.Fatalf("owner apply: %d %s %s", code, out, errOut)
	}
	s := snapshotOf(t, project)
	if s.Policy.Revision != tip || !s.Items[id].Done || s.Items[id].Station != "done" {
		t.Fatalf("applied %s, item %+v", s.Policy.Revision, s.Items[id])
	}
	code, out, errOut = c.exec(repo, "", []string{"SATELLE_ITEM=" + id}, "policy", "apply", "HEAD")
	if code != 2 {
		t.Fatalf("second apply: %d %s %s", code, out, errOut)
	}
	if snapshotOf(t, project).Policy.Revision != tip {
		t.Fatal("a second apply changed the policy")
	}

	other := raise(t, c, repo, "A second process change", "substrate")
	presentStory(t, c, f, repo, project, root, other)
	if st := station(t, c, repo, other); st != "land" {
		t.Fatalf("second story at %s", st)
	}
	writeFile(t, filepath.Join(repo, ".satelle", "drift.md"), "unreviewed\n")
	commit(t, repo, "unreviewed satelle")
	if out := c.expect(2, repo, "land", other); !strings.Contains(out, ".satelle") {
		t.Fatalf("differing tree: %s", out)
	}
	s = snapshotOf(t, project)
	if station(t, c, repo, other) != "land" || len(eventsOf(s, "item.land", other)) != 0 || s.Policy.Revision != tip {
		t.Fatalf("a differing tree was recorded: station %s policy %s events %v", station(t, c, repo, other), s.Policy.Revision, eventsOf(s, "item.land", other))
	}
}

// landStory drives id from propose through the owner's land and returns the
// control-branch tip. An agent is refused before that land runs.
func landStory(t *testing.T, c *cli, f *factory.Factory, repo, project, root, id string) string {
	t.Helper()
	presentStory(t, c, f, repo, project, root, id)
	if st := station(t, c, repo, id); st != "land" {
		t.Fatalf("%s reached %s, not land", id, st)
	}
	before := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))
	if out := c.expect(2, repo, "-actor", "claude", "land", id); !strings.Contains(out, "agent") {
		t.Fatalf("agent land: %s", out)
	}
	if strings.TrimSpace(git(t, repo, "rev-parse", "HEAD")) != before || station(t, c, repo, id) != "land" {
		t.Fatal("an agent land moved the branch or the item")
	}
	if out := c.expect(0, repo, "land", id); !strings.Contains(out, "landed "+id) {
		t.Fatalf("land: %s", out)
	}
	tip := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))
	s := snapshotOf(t, project)
	if s.Items[id].Station != "apply" || len(eventsOf(s, "item.land", id)) != 1 || !strings.Contains(eventsOf(s, "item.land", id)[0], tip) {
		t.Fatalf("landing %s: %+v %v", tip, s.Items[id], eventsOf(s, "item.land", id))
	}
	return tip
}

// presentStory opens, commits a .satelle change, pushes, presents, runs the
// validate station and the review station, and leaves the item at land.
func presentStory(t *testing.T, c *cli, f *factory.Factory, repo, project, root, id string) {
	t.Helper()
	if st := station(t, c, repo, id); st != "propose" {
		t.Fatalf("%s started at %s", id, st)
	}
	c.expect(0, repo, "open", id, "--no-launch")
	wt := filepath.Join(root, id)
	writeFile(t, filepath.Join(wt, ".satelle", id+".md"), id+"\n")
	git(t, wt, "add", filepath.Join(".satelle", id+".md"))
	c.expect(0, wt, "commit", "-m", id)
	c.expect(0, wt, "push")
	c.expect(0, wt, "done")
	runPresented(t, c, f, repo, project, id, "validate")
	runPresented(t, c, f, repo, project, id, "review")
	if out := c.expect(0, repo, "judge", id); !strings.Contains(out, `"result"`) {
		t.Fatalf("judge: %s", out)
	}
	if st := station(t, c, repo, id); st != "land" {
		t.Fatalf("after review: %s", st)
	}
}

func runPresented(t *testing.T, c *cli, f *factory.Factory, repo, project, id, want string) {
	t.Helper()
	p := presentedOf(t, project, id)
	results, err := gate.Run(t.Context(), f, repo, id, p.Base, p.Revision)
	if err != nil {
		t.Fatalf("%s: %v", id, err)
	}
	if st := station(t, c, repo, id); st != want {
		t.Fatalf("%s at %s, want %s: %+v", id, st, want, results)
	}
}

func presentedOf(t *testing.T, project, id string) factory.Presentation {
	t.Helper()
	s := snapshotOf(t, project)
	if p, ok := s.PresentedRevision(id); ok {
		return p
	}
	if p, ok := s.ReviewPresentation(id); ok {
		return p
	}
	st := ""
	if s.Items[id] != nil {
		st = s.Items[id].Station
	}
	t.Fatalf("%s has no presentation at %s", id, st)
	return factory.Presentation{}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return strings.TrimSpace(line)
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
