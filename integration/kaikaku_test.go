package integration

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"golang.org/x/sys/unix"
)

// The kaikaku and andon packs, applied with jidoka-delivery, are a clean
// policy. A station rename needs a migration map. After the substrate
// workflow is applied a person cannot apply, and a bare SATELLE_ITEM cannot
// either: the item is not at the apply station yet. Requests show in the frame and the TUI, and a repeated fault opens
// one correction story on substrate.
func TestKaikakuAndonThroughTheCLI(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo := filepath.Join(testutil.TempDir(t), "app")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	c.expect(0, repo, "init")
	project := filepath.Join(repo, ".satelle")
	copyPolicy(t, "delivery", project)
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
	text = strings.Replace(text, `category = "implement"`, `category = "code"`, 1)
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
	writeFile(t, flow, strings.Replace(read(t, flow), "version = 3", "version = 4", 1))
	commit(t, repo, "substrate v3")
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

func policyFixture(name string) fs.FS {
	return os.DirFS(filepath.Join("testdata", "policies", name))
}

func copyPolicy(t *testing.T, name, dest string) {
	t.Helper()
	sub := policyFixture(name)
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
		return writeLocked(target, data, 0644)
	}); err != nil {
		t.Fatal(err)
	}
}

func copyPolicyFile(t *testing.T, fixture, name, dest string) {
	t.Helper()
	data, err := fs.ReadFile(policyFixture(fixture), name)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dest, string(data))
}

func substrateWithoutRisk(t *testing.T) string {
	t.Helper()
	data, err := fs.ReadFile(policyFixture("process"), "workflows/substrate.toml")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for old, now := range map[string]string{
		`start = "intake"`: `start = "propose"`,
		"[stations.intake]\ncategory = \"backlog\"\ngates = [\"risk\"]\nreturn = \"intake\"\nrounds = 2\nnext = \"propose\"\n\n": "",
		`"weakening", "riskelle"]`: `"weakening"]`,
	} {
		if !strings.Contains(text, old) {
			t.Fatalf("the kaikaku substrate lacks %q", old)
		}
		text = strings.Replace(text, old, now, 1)
	}
	levels := strings.Index(text, "[risk.levels.normal]")
	migrate := strings.Index(text, "[migrate.from.2]")
	if levels < 0 || migrate < levels {
		t.Fatal("the kaikaku substrate's levels are not before its migration")
	}
	return text[:levels] + text[migrate:]
}

var prCommand = regexp.MustCompile(`(?m)^pr = .*\n`)

func overlayKaikaku(t *testing.T, project string) {
	t.Helper()
	writeFile(t, filepath.Join(project, "workflows", "substrate.toml"), substrateWithoutRisk(t))
	copyPolicyFile(t, "process", "requests.toml", filepath.Join(project, "requests.toml"))
	copyPolicyFile(t, "process", "constitution.md", filepath.Join(project, "constitution.md"))
	gates := read(t, filepath.Join(project, "gates.toml"))
	if !strings.Contains(gates, "process-approve") {
		writeFile(t, filepath.Join(project, "gates.toml"), gates+`
validate = { kind = "check", command = "validate" }
weakening = { kind = "check", builtin = "weakening" }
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
	settings = prCommand.ReplaceAllString(settings, "${0}validate = \"satelle validate --rev\"\nland = \"sh .satelle/scripts/land.sh\"\n")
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
	return c.confirm(repo, c.expect(0, repo, "story", "new", path))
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
	cmd.Env = commandEnv(c.t, c.env...)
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
	if err := writeLocked(script, []byte("#!/bin/sh\nprintf '%s\\n' APPROVED\n"), 0700); err != nil {
		t.Fatal(err)
	}
	repo, project, root := substrateRepo(t, c, map[string]string{"grok": script})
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

func TestAC1AnOrchestratorAgentAppliesAnItemAtItsApplyStationThroughTheCLI(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	c := newCLI(t)
	t.Setenv("PATH", filepath.Dir(c.bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := filepath.Join(t.TempDir(), "reviewer")
	if err := writeLocked(script, []byte("#!/bin/sh\nprintf '%s\\n' APPROVED\n"), 0700); err != nil {
		t.Fatal(err)
	}
	repo, project, root := substrateRepoWith(t, c, map[string]string{"grok": script}, func(project string) {
		settings := filepath.Join(project, "satelle.toml")
		writeFile(t, settings, strings.Replace(read(t, settings), `validate = "satelle validate --rev"`, `validate = "satelle validate --rev HEAD"`, 1))
	})
	f, err := factory.Open(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	id := raise(t, c, repo, "Applied by the orchestrator", "substrate")
	tip := landStory(t, c, f, repo, project, root, id)
	c.expect(0, repo, "principal", "add", "orc", "--kind", "agent", "--roles", "orchestrator")
	policyRev := snapshotOf(t, project).Policy.Revision
	code, out, errOut := c.exec(repo, "", []string{"SATELLE_ITEM=" + id, "CLAUDECODE=1"}, "policy", "apply", "HEAD")
	if code != 2 || !strings.Contains(errOut, "no declared principal") {
		t.Fatalf("an agent session with no principal: %d %s %s", code, out, errOut)
	}
	if snapshotOf(t, project).Policy.Revision != policyRev {
		t.Fatal("a refused apply changed the policy")
	}
	code, out, errOut = c.exec(repo, "", []string{"SATELLE_ITEM=" + id, "SATELLE_PRINCIPAL=orc", "CLAUDECODE=1"}, "policy", "apply", "HEAD")
	if code != 0 || !strings.Contains(out, tip) {
		t.Fatalf("orchestrator apply: %d %s %s", code, out, errOut)
	}
	s := snapshotOf(t, project)
	if s.Policy.Revision != tip || !s.Items[id].Done {
		t.Fatalf("applied %s, item %+v", s.Policy.Revision, s.Items[id])
	}
	for i := len(s.Events) - 1; i >= 0; i-- {
		if e := s.Events[i]; e.Operation == "policy.apply" {
			if e.Actor != "orc" || e.ActorKind != "agent" {
				t.Fatalf("policy apply recorded by %s (%s)", e.Actor, e.ActorKind)
			}
			return
		}
	}
	t.Fatal("no policy.apply event")
}

// kaikakuGates are the kaikaku pack's gates beside the fixture's own.
const kaikakuGates = `
validate = { kind = "check", command = "validate" }
weakening = { kind = "check", builtin = "weakening" }
constitution = { kind = "judge", skill = "constitution-review", roster = "constitution", panel = 1, combine = "all" }
process-approve = { kind = "approval", role = "reviewer" }
`

// substrateRepo applies the kaikaku substrate workflow over the worktree
// fixture, with reviewers (agent name -> launch script, in roster order,
// grok first) as the constitution roster, each of its own family and with
// role reviewer.
func substrateRepo(t *testing.T, c *cli, reviewers map[string]string) (repo, project, root string) {
	t.Helper()
	return substrateRepoWith(t, c, reviewers, nil)
}

// substrateRepoWith is substrateRepo with edit also run on the policy
// directory before it is applied.
func substrateRepoWith(t *testing.T, c *cli, reviewers map[string]string, edit func(project string)) (repo, project, root string) {
	t.Helper()
	families := map[string]string{"grok": "xai", "gemini": "google"}
	names := []string{"grok"}
	if _, ok := reviewers["gemini"]; ok {
		names = append(names, "gemini")
	}
	repo, project, root, _ = worktreeRepoWith(t, c, func(project string) {
		writeFile(t, filepath.Join(project, "workflows", "substrate.toml"), substrateWithoutRisk(t))
		copyPolicyFile(t, "process", "skills/constitution-review.md", filepath.Join(project, "skills", "constitution-review.md"))
		writeFile(t, filepath.Join(project, "skills", "approval.md"), read(t, filepath.Join("testdata", "approval.md")))
		writeFile(t, filepath.Join(project, "gates.toml"), read(t, filepath.Join(project, "gates.toml"))+kaikakuGates)
		settings := read(t, filepath.Join(project, "satelle.toml"))
		settings = strings.Replace(settings, "[members.self]\n", "[members.self]\ndefault_workflow = \"delivery\"\n", 1)
		settings = strings.Replace(settings, "test = \"go test ./...\"\n",
			"test = \"go test ./...\"\nvalidate = \"satelle validate --rev\"\nland = \"git fetch -q origin && git -c user.name=Fixture -c user.email=fixture@example.com merge --no-ff --no-edit origin/story/$1\"\n", 1)
		writeFile(t, filepath.Join(project, "satelle.toml"), settings)
		agents := read(t, filepath.Join(project, "agents.toml"))
		var roster []string
		for _, name := range names {
			agents += fmt.Sprintf("\n[agents.%s]\nharness = %q\nfamily = %q\nlaunch = [%q, \"{prompt}\"]\nread_only = true\n", name, name, families[name], reviewers[name])
			roster = append(roster, fmt.Sprintf("%q", name))
			c.expect(0, filepath.Dir(project), "principal", "add", name, "--kind", "agent", "--roles", "reviewer")
		}
		writeFile(t, filepath.Join(project, "agents.toml"), agents+"[rosters]\nconstitution = ["+strings.Join(roster, ", ")+"]\n")
		if edit != nil {
			edit(project)
		}
	})
	return repo, project, root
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
	results, err := gate.Run(gate.WithSlotDir(t.Context(), c.slots), f, repo, id, p.Base, p.Revision)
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

// Story 25 AC4, AC5, AC6: a process item that removes a gate is reported by
// the weakening check at validate, and its review station's approval needs a
// second reviewer of another family than the author's: with the second
// reviewer unavailable, one approval does not advance it; once that reviewer
// approves too, it moves on to land. An item that changes no gate passes
// review on one approval, as before. satelle validate --plan lists the
// conditional second approval on the review station.
func TestWeakeningNeedsASecondApproval(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	c := newCLI(t)
	t.Setenv("PATH", filepath.Dir(c.bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir := t.TempDir()
	grok, gemini, away := filepath.Join(dir, "grok"), filepath.Join(dir, "gemini"), filepath.Join(dir, "gemini-away")
	writeExec := func(path, text string) {
		if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeExec(grok, "#!/bin/sh\nprintf '%s\\n' APPROVED\n")
	// gemini is out of quota while the away file exists.
	writeExec(gemini, fmt.Sprintf("#!/bin/sh\nif [ -e %q ]; then echo 'SATELLE-WAIT quota'; exit 75; fi\nprintf '%%s\\n' APPROVED\n", away))
	writeExec(away, "")
	repo, project, root := substrateRepo(t, c, map[string]string{"grok": grok, "gemini": gemini})
	f, err := factory.Open(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}

	// AC5: the review station lists the conditional second approval.
	plan := c.expect(0, repo, "validate", "--plan")
	var review, validate string
	for _, line := range strings.Split(plan, "\n") {
		if strings.HasPrefix(line, "substrate/review ") {
			review = line
		}
		if strings.HasPrefix(line, "substrate/validate ") {
			validate = line
		}
	}
	if !strings.Contains(review, `second-approval=["process-approve"]`) || !strings.Contains(review, "weakening") ||
		strings.Contains(validate, "second-approval") || !strings.Contains(validate, "weakening:") {
		t.Fatalf("plan:\n%s", plan)
	}

	// AC4: with no findings, one approval suffices as today, even with the
	// second reviewer away.
	plain := raise(t, c, repo, "Note the process", "substrate")
	presentStory(t, c, f, repo, project, root, plain)
	s := snapshotOf(t, project)
	if got := s.WeakeningFindings(plain, s.Items[plain].Git.Pushed); len(got) != 0 {
		t.Fatalf("a change of no gate reported %+v", got)
	}

	// A process item that removes the scope gate from the validate station.
	weak := raise(t, c, repo, "Drop the scope check", "substrate")
	c.expect(0, repo, "open", weak, "--no-launch")
	wt := filepath.Join(root, weak)
	flow := filepath.Join(wt, ".satelle", "workflows", "substrate.toml")
	text := read(t, flow)
	text = strings.Replace(text, "version = 3", "version = 4", 1)
	text = strings.Replace(text, `gates = ["scope", "validate", "weakening"]`, `gates = ["validate", "weakening"]`, 1)
	writeFile(t, flow, text)
	git(t, wt, "add", filepath.Join(".satelle", "workflows", "substrate.toml"))
	c.expect(0, wt, "commit", "-m", weak)
	c.expect(0, wt, "push")
	c.expect(0, wt, "done")
	runPresented(t, c, f, repo, project, weak, "validate")
	runPresented(t, c, f, repo, project, weak, "review")
	s = snapshotOf(t, project)
	revision := s.Items[weak].Git.Pushed
	findings := s.WeakeningFindings(weak, revision)
	if len(findings) != 1 || findings[0].ID != "gate-removed" || findings[0].Location != "substrate/validate/scope" {
		t.Fatalf("weakening findings: %+v", findings)
	}

	// One approval (grok's) while gemini is away: the item stays at review.
	c.expect(0, repo, "judge", weak)
	if st := station(t, c, repo, weak); st != "review" {
		t.Fatalf("one approval moved a weakening item to %s", st)
	}
	approval := lastGateResult(t, project, weak, "process-approve")
	if approval.Result != "wait" || passes(approval) != 1 {
		t.Fatalf("approval with one reviewer: %+v", approval)
	}

	// Gemini returns: the second approval, by another reviewer of another
	// family than the author's, lets the item go on.
	if err := os.Remove(away); err != nil {
		t.Fatal(err)
	}
	c.expect(0, repo, "judge", weak)
	if st := station(t, c, repo, weak); st != "land" {
		t.Fatalf("two approvals left the item at %s", st)
	}
	approval = lastGateResult(t, project, weak, "process-approve")
	families := map[string]bool{}
	for _, a := range approval.Reviews {
		if a.Result == "pass" {
			families[a.Family] = true
		}
	}
	if approval.Result != "pass" || passes(approval) != 2 || families["anthropic"] || len(families) != 2 {
		t.Fatalf("approval with two reviewers: %+v", approval)
	}
}

// lastGateResult is the last recorded result of gate for id.
func lastGateResult(t *testing.T, project, id, gate string) factory.CheckResult {
	t.Helper()
	var last factory.CheckResult
	for _, e := range eventsOf(snapshotOf(t, project), factory.OpGateResult, id) {
		var r factory.CheckResult
		if json.Unmarshal([]byte(e), &r) == nil && r.Gate == gate {
			last = r
		}
	}
	return last
}

// passes counts the distinct agents whose vote in r approved.
func passes(r factory.CheckResult) int {
	agents := map[string]bool{}
	for _, a := range r.Reviews {
		if a.Result == "pass" {
			agents[a.Agent] = true
		}
	}
	return len(agents)
}

// Story sto_74c26ae0 AC1, AC3, AC4: a process item that changes the
// factory's constitution is reported constitution-changed by the weakening
// check, naming the file, and its review station's approval needs a second
// reviewer of another family than the author's, as for a weakened gate:
// one approval does not advance it, the second does. The reviewers' prompts
// hold the applied constitution, not the proposed one. satelle validate
// --plan lists the constitution rule on the review station.
func TestConstitutionChangeNeedsASecondApproval(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	c := newCLI(t)
	t.Setenv("PATH", filepath.Dir(c.bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir := t.TempDir()
	grok, gemini, away := filepath.Join(dir, "grok"), filepath.Join(dir, "gemini"), filepath.Join(dir, "gemini-away")
	prompts := filepath.Join(dir, "prompts")
	writeExec := func(path, text string) {
		if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// grok keeps every prompt it is given.
	if err := os.Mkdir(prompts, 0o700); err != nil {
		t.Fatal(err)
	}
	writeExec(grok, fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$1\" > \"$(mktemp %q/prompt.XXXXXX)\"\nprintf '%%s\\n' APPROVED\n", prompts))
	writeExec(gemini, fmt.Sprintf("#!/bin/sh\nif [ -e %q ]; then echo 'SATELLE-WAIT quota'; exit 75; fi\nprintf '%%s\\n' APPROVED\n", away))
	writeExec(away, "")
	repo, project, root := substrateRepoWith(t, c, map[string]string{"grok": grok, "gemini": gemini}, func(project string) {
		writeFile(t, filepath.Join(project, "constitution.md"), "# Factory\n\nAPPLIED-RULE: the binary is mechanism.\n")
	})
	f, err := factory.Open(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}

	// AC4: the review station's plan line names the constitution rule.
	plan := c.expect(0, repo, "validate", "--plan")
	review := ""
	for _, line := range strings.Split(plan, "\n") {
		if strings.HasPrefix(line, "substrate/review ") {
			review = line
		}
	}
	if !strings.Contains(review, `second-approval=["process-approve"]`) || !strings.Contains(review, "a constitution file changed (constitution-changed)") {
		t.Fatalf("plan:\n%s", plan)
	}

	// AC1: a process item that changes the factory's constitution.
	id := raise(t, c, repo, "Reword the constitution", "substrate")
	c.expect(0, repo, "open", id, "--no-launch")
	wt := filepath.Join(root, id)
	writeFile(t, filepath.Join(wt, ".satelle", "constitution.md"), "# Factory\n\nPROPOSED-RULE: the binary is policy.\n")
	git(t, wt, "add", filepath.Join(".satelle", "constitution.md"))
	c.expect(0, wt, "commit", "-m", id)
	c.expect(0, wt, "push")
	c.expect(0, wt, "done")
	runPresented(t, c, f, repo, project, id, "validate")
	runPresented(t, c, f, repo, project, id, "review")
	s := snapshotOf(t, project)
	findings := s.WeakeningFindings(id, s.Items[id].Git.Pushed)
	if len(findings) != 1 || findings[0].ID != "constitution-changed" || findings[0].Location != ".satelle/constitution.md" {
		t.Fatalf("weakening findings: %+v", findings)
	}

	// One approval (grok's) while gemini is away: the item stays at review.
	c.expect(0, repo, "judge", id)
	if st := station(t, c, repo, id); st != "review" {
		t.Fatalf("one approval moved a constitution change to %s", st)
	}
	if approval := lastGateResult(t, project, id, "process-approve"); approval.Result != "wait" || passes(approval) != 1 {
		t.Fatalf("approval with one reviewer: %+v", approval)
	}

	// AC3: every prompt grok was given holds the applied constitution as
	// the one in force, and the approval's names the constitution change.
	files, err := filepath.Glob(filepath.Join(prompts, "prompt.*"))
	if err != nil || len(files) == 0 {
		t.Fatalf("grok was given no prompt (%v)", err)
	}
	var given []string
	for _, file := range files {
		given = append(given, read(t, file))
	}
	sawApproval := false
	for _, prompt := range given {
		_, inForce, ok := strings.Cut(prompt, "Constitution in force")
		inForce, _, _ = strings.Cut(inForce, "Review skill")
		inForce, _, _ = strings.Cut(inForce, "The weakening check reported")
		if !ok || !strings.Contains(inForce, "APPLIED-RULE") || strings.Contains(inForce, "PROPOSED-RULE") {
			t.Fatalf("prompt's constitution in force:\n%s", prompt)
		}
		if strings.Contains(prompt, "An approval is APPROVED") {
			sawApproval = true
			if !strings.Contains(prompt, "constitution-changed .satelle/constitution.md") {
				t.Fatalf("approval prompt lacks the finding:\n%s", prompt)
			}
		}
	}
	if !sawApproval {
		t.Fatalf("no approval prompt:\n%s", strings.Join(given, "=====\n"))
	}

	// Gemini returns: the second approval, of another family than the
	// author's, lets the item go on.
	if err := os.Remove(away); err != nil {
		t.Fatal(err)
	}
	c.expect(0, repo, "judge", id)
	if st := station(t, c, repo, id); st != "land" {
		t.Fatalf("two approvals left the item at %s", st)
	}
	approval := lastGateResult(t, project, id, "process-approve")
	families := map[string]bool{}
	for _, a := range approval.Reviews {
		if a.Result == "pass" {
			families[a.Family] = true
		}
	}
	if approval.Result != "pass" || passes(approval) != 2 || families["anthropic"] || len(families) != 2 {
		t.Fatalf("approval with two reviewers: %+v", approval)
	}
}
