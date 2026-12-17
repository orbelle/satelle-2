package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// Story sto_8fa51eb5 (SPEC 22.3 decision 2): a launch that fails for
// quota, expiry or a missing program is the agent being unavailable, for
// performers as for judges: recorded as agent.unavailable, the agent
// cools, and the item is not held as abandoned.

// declare rewrites agents.toml with edit, commits and applies it.
func (x *driverFixture) declare(t *testing.T, edit func(string) string) {
	t.Helper()
	path := filepath.Join(x.project, "agents.toml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	agents := edit(string(b))
	if agents == string(b) {
		t.Fatal("agents.toml unchanged")
	}
	writeFile(t, path, agents)
	commit(t, x.repo, "agents: unavailable declarations")
	x.c.expect(0, x.repo, "policy", "apply", "main")
}

// claudeUnavailable declares [agents.claude.unavailable] with body.
func claudeUnavailable(body string) func(string) string {
	return func(s string) string {
		return strings.Replace(s, "\n[agents.pricey]", "\n[agents.claude.unavailable]\n"+body+"\n\n[agents.pricey]", 1)
	}
}

func lapseEvidence(t *testing.T, s *factory.State, id string) []map[string]any {
	return evidenceOf[map[string]any](t, s, factory.OpLapse, id)
}

func unavailableOf(t *testing.T, s *factory.State, id string) []factory.Unavailable {
	return evidenceOf[factory.Unavailable](t, s, factory.OpUnavailable, id)
}

// AC1, AC5, AC7: a performer whose launch exits 75 printing the first line
// SATELLE-WAIT quota RESET is recorded unavailable (agent, cause, reset,
// output as a blob) and its lapse has cause unavailable, the item's
// abandonment count and rounds unchanged. While the agent cools, with no
// other agent eligible the item waits (driver.wait cause quota); once
// another is, agent.selected lists the cooling one dropped as
// "unavailable until T (quota)".
func TestAPerformerOutOfQuotaIsUnavailableNotAbandoned(t *testing.T) {
	x := driverRepo(t, false)
	reset := "2026-12-17T07:00:00Z"
	if at, _ := time.Parse(time.RFC3339, reset); !time.Now().Before(at) {
		reset = time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339) // the AC's reset has passed: one still ahead
	}
	id := x.story(t, "out of quota", "quota")
	writeFile(t, filepath.Join(x.agentDir, "reset-"+id), reset)
	s, log := x.until(t, 4, func(s *factory.State) bool { return len(unavailableOf(t, s, id)) > 0 })
	u := unavailableOf(t, s, id)
	if len(u) != 1 || u[0].Agent != "claude" || u[0].Cause != "quota" || u[0].Reset != reset || u[0].Until != reset || u[0].Exit != 75 ||
		u[0].Role != "performer" || u[0].Scope != factory.ScopeFactory || u[0].Host == "" {
		t.Fatalf("agent.unavailable: %+v\n%s", u, log)
	}
	f, err := factory.Open(filepath.Join(x.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := f.Blob(u[0].Output)
	if err != nil || !strings.HasPrefix(string(out), "SATELLE-WAIT quota "+reset) {
		t.Fatalf("output blob: %q %v", out, err)
	}
	lapses := lapseEvidence(t, s, id)
	it := s.Items[id]
	if len(lapses) != 1 || lapses[0]["cause"] != factory.LapseUnavailable || s.Lapses(id) != 0 || it.Hold != nil || len(it.Rejections) != 0 || it.Lease != nil {
		t.Fatalf("lapse %+v, lapses %d, item %+v", lapses, s.Lapses(id), it)
	}
	// AC7: claude cools and pricey has no principal: the item waits.
	launches := len(evidenceOf[launchRecord](t, s, factory.OpLaunch, id))
	log = x.serve(t) + x.serve(t)
	s = snapshotOf(t, x.project)
	if w := s.Items[id].CheckWait; w == nil || w.Cause != "quota" || w.Reset != reset || len(evidenceOf[launchRecord](t, s, factory.OpLaunch, id)) != launches {
		t.Fatalf("no wait while claude cools: %+v\n%s", w, log)
	}
	waits := evidenceOf[map[string]string](t, s, factory.OpDriverWait, id)
	if len(waits) != 1 || waits[0]["cause"] != "quota" || !strings.Contains(waits[0]["why"], "claude: unavailable until "+reset+" (quota)") {
		t.Fatalf("driver.wait: %+v", waits)
	}
	// AC5: another eligible agent is selected; claude is listed dropped.
	x.c.expect(0, x.repo, "principal", "add", "pricey", "--kind", "agent", "--roles", "developer")
	writeFile(t, filepath.Join(x.agentDir, "behaviour-"+id), "work")
	s, log = x.until(t, 4, func(s *factory.State) bool { return s.Items[id].Station != "code" })
	type selection struct {
		Chosen     string
		Candidates []driver.Candidate
	}
	sels := evidenceOf[selection](t, s, factory.OpSelected, id)
	last := sels[len(sels)-1]
	dropped := ""
	for _, c := range last.Candidates {
		if c.Agent == "claude" {
			dropped = c.Dropped
		}
	}
	if last.Chosen != "pricey" || dropped != "unavailable until "+reset+" (quota)" {
		t.Fatalf("selection: %+v\n%s", last, log)
	}
	if launches := evidenceOf[launchRecord](t, s, factory.OpLaunch, id); launches[len(launches)-1].Situation != "resume" {
		t.Fatalf("the session after an unavailable lapse does not resume: %+v", launches)
	}
}

// AC2: a session that exits 1 before it binds, printing what the agent's
// [agents.X.unavailable] output patterns match, is unavailable with the
// cause the pattern names, and the agent cools for the default 30m.
func TestAnExpiredSessionMatchedByItsPatternCools(t *testing.T) {
	x := driverRepo(t, false)
	x.declare(t, claudeUnavailable(`output = ["(?i)session (has )?expired"]`))
	id := x.story(t, "expired session", "expired")
	before := time.Now()
	s, log := x.until(t, 4, func(s *factory.State) bool { return len(unavailableOf(t, s, id)) > 0 })
	u := unavailableOf(t, s, id)
	until, err := time.Parse(time.RFC3339, u[0].Until)
	if len(u) != 1 || u[0].Cause != "expired" || u[0].Exit != 1 || u[0].Cooldown != "30m0s" || u[0].Consecutive != 1 || u[0].Scope != factory.ScopeHost ||
		err != nil || until.Before(before.Add(30*time.Minute).Truncate(time.Second)) || until.After(time.Now().Add(30*time.Minute)) {
		t.Fatalf("agent.unavailable: %+v\n%s", u, log)
	}
	if l := lapseEvidence(t, s, id); len(l) != 1 || l[0]["cause"] != factory.LapseUnavailable {
		t.Fatalf("lapse: %+v", l)
	}
	log = x.serve(t)
	if w := snapshotOf(t, x.project).Items[id].CheckWait; w == nil || w.Cause != "quota" || w.Reset != u[0].Until {
		t.Fatalf("not waiting for the cooldown: %+v\n%s", w, log)
	}
}

// AC3: a session that exits before binding with output matching no
// pattern and no SATELLE-WAIT line is an ordinary lapse: dispatched once
// more, then held as abandoned.
func TestAnUnmatchedFailureIsStillAnOrdinaryLapse(t *testing.T) {
	x := driverRepo(t, false)
	x.declare(t, claudeUnavailable(`output = ["(?i)session (has )?expired"]`))
	id := x.story(t, "dies", "die")
	s, log := x.until(t, 6, func(s *factory.State) bool { return s.Items[id].Hold != nil })
	l := lapseEvidence(t, s, id)
	if len(l) != 2 || l[0]["cause"] != factory.LapseEnded || l[1]["cause"] != factory.LapseEnded || s.Items[id].Hold.Obligation != "abandoned" ||
		len(unavailableOf(t, s, id)) != 0 {
		t.Fatalf("lapses %+v, hold %+v\n%s", l, s.Items[id].Hold, log)
	}
}

// AC4: a session that bound and committed and then exits 75 lapses with
// cause unavailable; the worktree (and the commit) is kept and the next
// session starts in situation resume.
func TestABoundSessionOutOfQuotaResumesInItsWorktree(t *testing.T) {
	x := driverRepo(t, false)
	x.declare(t, claudeUnavailable(`cooldown = "1s"`))
	id := x.story(t, "bound then quota", "bind-quota-once")
	s, log := x.until(t, 4, func(s *factory.State) bool { return len(unavailableOf(t, s, id)) > 0 })
	binds := evidenceOf[map[string]any](t, s, factory.OpBind, id)
	l := lapseEvidence(t, s, id)
	if len(binds) != 1 || len(l) != 1 || l[0]["cause"] != factory.LapseUnavailable || unavailableOf(t, s, id)[0].Cause != "quota" {
		hook, _ := os.ReadFile(filepath.Join(x.agentDir, "hook-"+id+".out"))
		t.Fatalf("binds %+v, lapses %+v\nhook: %s\n%s", binds, l, hook, log)
	}
	tree := filepath.Join(x.wtRoot, id)
	if _, err := os.Stat(filepath.Join(tree, "partial-"+id+".txt")); err != nil {
		t.Fatalf("the worktree was not kept: %v", err)
	}
	// A fixed wait, not a poll: the agent's 1s cooldown runs on the wall
	// clock and until counts sweeps, which can all fall inside it.
	time.Sleep(1100 * time.Millisecond)
	s, log = x.until(t, 6, func(s *factory.State) bool { return s.Items[id].Station != "code" })
	launches := evidenceOf[launchRecord](t, s, factory.OpLaunch, id)
	if len(launches) != 2 || launches[1].Situation != "resume" || launches[1].Worktree != tree || !strings.Contains(x.prompt(t, id, 2), "## Resume") {
		t.Fatalf("launches: %+v\n%s", launches, log)
	}
	if s.Lapses(id) != 0 || s.Items[id].Hold != nil {
		t.Fatalf("lapses %d, hold %+v", s.Lapses(id), s.Items[id].Hold)
	}
	if out := git(t, tree, "log", "--format=%s"); !strings.Contains(out, "partial work on "+id) {
		t.Fatalf("the partial commit is gone:\n%s", out)
	}
}

// AC7: a launch whose program cannot be found (here its interpreter) is
// unavailable with cause launch; the agent cools and, no other agent being
// eligible, the item waits (driver.wait cause quota).
func TestALaunchWhoseProgramIsNotFoundCoolsTheAgent(t *testing.T) {
	x := driverRepo(t, false)
	broken := filepath.Join(x.agentDir, "broken.sh")
	writeFile(t, broken, "#!/nonexistent/interpreter\necho never\n")
	if err := os.Chmod(broken, 0o755); err != nil {
		t.Fatal(err)
	}
	agent := filepath.Join(x.agentDir, "agent.sh")
	x.declare(t, func(s string) string {
		return strings.Replace(s, `launch = ["`+agent+`", "{prompt}"]`+"\n\n[agents.pricey]", `launch = ["`+broken+`", "{prompt}"]`+"\n\n[agents.pricey]", 1)
	})
	id := x.story(t, "not found", "")
	s, log := x.until(t, 4, func(s *factory.State) bool { return len(unavailableOf(t, s, id)) > 0 })
	u := unavailableOf(t, s, id)
	if len(u) != 1 || u[0].Cause != kernel.CauseLaunch || u[0].Agent != "claude" || u[0].Scope != factory.ScopeHost || u[0].Cooldown != "30m0s" {
		t.Fatalf("agent.unavailable: %+v\n%s", u, log)
	}
	log = x.serve(t)
	s = snapshotOf(t, x.project)
	if w := s.Items[id].CheckWait; w == nil || w.Cause != "quota" || s.Items[id].Hold != nil || s.Lapses(id) != 0 {
		t.Fatalf("wait %+v, hold %+v\n%s", w, s.Items[id].Hold, log)
	}
}

// AC6: a judge whose launch is unavailable is recorded as agent.unavailable
// (not judge.unavailable), the roster moves on as SPEC 12.2 says (the
// gate waits here: the roster has no other legal entry), and a performer
// station selecting that agent sees it cooling too.
func TestAnUnavailableJudgeCoolsForPerformersToo(t *testing.T) {
	x := driverRepo(t, false)
	id := x.story(t, "judge out of quota", "")
	s, log := x.until(t, 6, atJudge(id))
	u := unavailableOf(t, s, id)
	if len(u) == 0 || u[0].Agent != "grok" || u[0].Role != "judge" || u[0].Cause != "quota" || u[0].Reset != "2099-01-01T00:00:00Z" ||
		u[0].Until != "2099-01-01T00:00:00Z" || u[0].Gate == "" || u[0].Attempt == nil || u[0].Attempt.Prompt == "" {
		t.Fatalf("agent.unavailable: %+v\n%s", u, log)
	}
	if n := countOps(s, id, "", factory.OpJudgeUnavailable); n != 0 {
		t.Fatalf("judge.unavailable recorded %d times", n)
	}
	pol, err := policy.Load(x.repo, s.Policy.Revision)
	if err != nil {
		t.Fatal(err)
	}
	sel := driver.Select(&pol.Process, s, "triage", kernel.Station{Task: "review", Role: "reviewer"}, nil, func([]string) bool { return true })
	if sel.Chosen != "" || len(sel.Candidates) == 0 {
		t.Fatalf("selection: %+v", sel)
	}
	for _, c := range sel.Candidates {
		if c.Agent == "grok" && c.Dropped != "unavailable until 2099-01-01T00:00:00Z (quota)" {
			t.Fatalf("grok: %+v", c)
		}
	}
}

// AC9: an [agents.X.unavailable] output pattern that is not a valid
// regular expression, or a cooldown that is not a duration, fails satelle
// validate with the file, the agent and the repair.
func TestValidateRefusesBadUnavailableDeclarations(t *testing.T) {
	x := driverRepo(t, false)
	path := filepath.Join(x.project, "agents.toml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, claudeUnavailable(`output = ["(?i)session (has expired"]`+"\n"+`cooldown = "half an hour"`)(string(b)))
	code, stdout, stderr := x.c.exec(x.repo, "", nil, "validate")
	out := stdout + stderr
	if code == 0 {
		t.Fatalf("validate passed:\n%s", out)
	}
	for _, want := range []string{".satelle/agents.toml", "agents.claude.unavailable.output[0]", `agent "claude"`, "not a valid regular expression",
		"fix the pattern", "agents.claude.unavailable.cooldown", "not a positive duration", `use a duration such as "30m"`} {
		if !strings.Contains(out, want) {
			t.Errorf("validate does not say %q:\n%s", want, out)
		}
	}
}
