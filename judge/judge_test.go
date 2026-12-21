package judge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/policy"
)

func TestFieldOnlyStoryUsesFrozenCriteria(t *testing.T) {
	item := &factory.Item{
		Fields:   map[string]string{"title": "example", "why": "reason", "checks": "- text from section"},
		Criteria: []factory.Criterion{{ID: "AC1", Text: "frozen text"}},
	}
	var b strings.Builder
	writeStory(&b, item)
	want := "Story sections:\n## checks\n- text from section\n## why\nreason\nFrozen criteria (cite these IDs):\nAC1: frozen text\n"
	if b.String() != want {
		t.Fatalf("story context: %q", b.String())
	}
}

func TestVerdictFormatAndRoundScope(t *testing.T) {
	for _, bad := range []string{"", " APPROVED", "APPROVED\nnotes", "APPROVED\n\n", "CHANGES_REQUESTED",
		"CHANGES_REQUESTED\nbug ../file:2 AC1 earlier reason", "CHANGES_REQUESTED\nbug file:0 AC1 earlier reason",
		"CHANGES_REQUESTED\nbug file:1 AC0 earlier reason", "CHANGES_REQUESTED\nbug file:1 earlier reason",
		"CHANGES_REQUESTED\nbug file:1 AC1 other reason", "CHANGES_REQUESTED\nbug file:1 AC1 introduced ",
		"CHANGES_REQUESTED\nbug file:1 AC1 earlier reason\nnotes"} {
		if _, err := parseVerdict([]byte(bad), nil); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	raw := "CHANGES_REQUESTED\r\nbug a.go:2 AC1,AC2 earlier not fixed\r\nnew b.go:3 AC1 introduced regression\r\nold c.go:1 AC2 unchanged pre-existing\r\n"
	fs, err := parseVerdict([]byte(raw), []string{"bug"})
	if err != nil || len(fs) != 3 || fs[0].Unclassified || !fs[1].Unclassified || !slices.Equal(fs[0].Criteria, []string{"AC1", "AC2"}) {
		t.Fatal(fs, err)
	}
	if b, d := scopeFindings(1, fs); len(b) != 3 || len(d) != 0 {
		t.Fatal(b, d)
	}
	if b, d := scopeFindings(3, fs); len(b) != 2 || len(d) != 1 || d[0].ID != "old" {
		t.Fatal(b, d)
	}
}

func approvalSkillRepo(t *testing.T) (string, string) {
	t.Helper()
	skill, err := os.ReadFile(filepath.Join("testdata", "approval.md"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".satelle", "skills"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".satelle", "skills", "approval.md"), skill, 0o600); err != nil {
		t.Fatal(err)
	}
	rev := ""
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-qm", "policy"}, {"rev-parse", "HEAD"}} {
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.org"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		rev = strings.TrimSpace(string(out))
	}
	return dir, rev
}

func TestReviewerMustBeIndependentAndApproverMustHaveRole(t *testing.T) {
	p := &policy.Policy{}
	p.Agents = map[string]kernel.Agent{"writer": {Family: "A"}, "clone": {Family: "A"}, "other": {Family: "B"}, "third": {Family: "C"}}
	p.Rosters = map[string][]string{"review": {"clone", "writer", "other", "third", "third"}}
	g := kernel.Gate{Kind: "approval", Role: "reviewer", Roster: "review"}
	flow := kernel.Flow{Stations: map[string]kernel.Station{"code": {Agent: "writer"}}}
	auth := kernel.Authority{"third": {Person: true, Roles: []string{"reviewer"}}, "other": {Roles: []string{"reviewer"}}}
	x := suite{p: p, item: &factory.Item{ID: "story"}, state: &factory.State{Authority: auth, Events: []factory.Event{
		{Operation: factory.OpClaim, Subject: "story", Station: "code", Actor: "agent:other", ActorKind: ledger.KindAgent},
	}}}
	x.control, p.Revision = approvalSkillRepo(t)
	families, err := x.performers(flow)
	if err != nil || !families["A"] || !families["B"] {
		t.Fatal(families, err)
	}
	for _, principal := range []kernel.Principal{auth["third"], {Roles: []string{"developer"}}} {
		auth["third"] = principal
		if _, err := x.prepare("approve", g, flow, kernel.Station{}, families); err == nil {
			t.Fatal("no legal reviewer", principal)
		}
	}
	auth["third"] = kernel.Principal{Roles: []string{"reviewer"}}
	r, err := x.prepare("approve", g, flow, kernel.Station{}, families)
	if err != nil || !slices.Equal(r.roster, []string{"third"}) {
		t.Fatal(r.roster, err)
	}
}

func TestAC2AClaimAJoinedDriverDispatchedCountsTheAgentItWasForAsThePerformer(t *testing.T) {
	p := &policy.Policy{}
	p.Agents = map[string]kernel.Agent{"claude": {Family: "anthropic"}}
	x := suite{p: p, item: &factory.Item{ID: "story"}, state: &factory.State{Events: []factory.Event{
		{Operation: factory.OpClaim, Subject: "story", Station: "code", Actor: "driver-machine-b", ActorKind: ledger.KindSatelle,
			Evidence: `{"epoch":1,"for":"agent:claude","dispatcher":"driver-machine-b","host":"machine-b"}`},
	}}}
	families, err := x.performers(kernel.Flow{Stations: map[string]kernel.Station{"code": {}}})
	if err != nil || len(families) != 1 || !families["anthropic"] {
		t.Fatalf("AC2: the performers of a dispatched claim: %v %v", families, err)
	}
}

func TestClaudeReviewSettings(t *testing.T) {
	for _, flags := range [][]string{nil, {"--settings", "{settings}"}, {"--settings={settings}"}} {
		s := Session{Launch: append(append([]string{"claude", "-p"}, flags...), "--", "{prompt}")}
		want := []string{"claude", "--setting-sources", "user", "--settings", "{settings}", "-p", "--", "{prompt}"}
		if err := s.claudeSettings("inline"); err != nil || !slices.Equal(s.Launch, want) || s.Settings != "inline" {
			t.Fatalf("unexpected review settings: %+v %v", s, err)
		}
	}
	for _, flags := range [][]string{
		{"--settings", "local.json"}, {"--settings=local.json"},
		{"--setting-sources", "project"}, {"--setting-sources=user,local"},
	} {
		s := Session{Launch: append([]string{"claude", "--settings", "{settings}"}, flags...)}
		if s.claudeSettings("inline") == nil {
			t.Errorf("accepted conflicting settings: %v", flags)
		}
	}
}

func TestHeadlessRefusesVerdictPlaceholder(t *testing.T) {
	for _, argv := range [][]string{{"{verdict}"}, {"reviewer", "{verdict}"}, {"reviewer", "--out={verdict}"}} {
		_, exit, err := (Headless{}).Launch(t.Context(), Session{Launch: argv})
		if exit != -1 || !errors.Is(err, errVerdictFile) {
			t.Errorf("launch %q: exit %d, error %v", argv, exit, err)
		}
	}
}

type fakeLauncher struct{ calls []Session }

func (f *fakeLauncher) Launch(_ context.Context, s Session) ([]byte, int, error) {
	f.calls = append(f.calls, s)
	switch s.Agent {
	case "missing":
		return nil, -1, errors.New("not installed")
	case "writer":
		if err := os.Chmod(s.Dir, 0700); err != nil {
			return nil, -1, err
		}
		return []byte("APPROVED"), 0, os.WriteFile(filepath.Join(s.Dir, "unexpected"), nil, 0600)
	case "first":
		return []byte("CHANGES_REQUESTED\nbug x:1 AC1 introduced regression"), 0, nil
	case "second":
		if len(f.calls) == 3 {
			return []byte("invalid"), 0, nil
		}
		return []byte("APPROVED"), 0, nil
	}
	return nil, -1, errors.New("unexpected agent")
}

func TestPanelFallbackColdRetryAndAllVotes(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-qm", "base")
	rev := git("rev-parse", "HEAD")
	fake := &fakeLauncher{}
	x := suite{Runner: Runner{Launcher: fake}, p: &policy.Policy{}, state: &factory.State{}, control: dir,
		f: &factory.Factory{Dir: t.TempDir()}, item: &factory.Item{Member: "self"}, reset: map[string]time.Time{}}
	x.p.Agents = map[string]kernel.Agent{"missing": {Family: "A"}, "first": {Family: "B"}, "second": {Family: "C"}}
	r := review{def: kernel.Gate{Panel: 2}, roster: []string{"missing", "first", "second"}, timeout: time.Minute,
		result: factory.CheckResult{Round: 1, Base: rev, Revision: rev, Policy: rev}}
	if err := x.panel(t.Context(), &r, nil); err != nil {
		t.Fatal(err)
	}
	if r.result.Result != "reject" || len(fake.calls) != 4 || len(r.result.Findings) != 1 || r.result.Reviews[0].Cause != "launch" {
		t.Fatal(r.result)
	}
	seen := map[string]bool{}
	for i, s := range fake.calls {
		if _, err := os.Stat(s.Dir); !os.IsNotExist(err) || seen[s.Name] || seen[s.Dir] || r.result.Reviews[i].Prompt != factory.BlobDigest([]byte(s.Prompt)) {
			t.Fatalf("session or checkout reused or not cleaned up: %s", s.Name)
		}
		seen[s.Name], seen[s.Dir] = true, true
		if _, err := os.Stat(filepath.Dir(s.Dir)); !os.IsNotExist(err) {
			t.Fatal("leaked checkout directory")
		}
	}
	v, err := x.attempt(t.Context(), dir, "writer", "read-only", &r, 0)
	if err != nil || v.Result != "wait" || v.Cause != "launch" {
		t.Fatalf("accepted a modified checkout: %+v %v", v, err)
	}
}

func TestVotesSurviveSiblingWaitButNotNewPresentation(t *testing.T) {
	x := suite{state: &factory.State{}, item: &factory.Item{ID: "story", Station: "review"}}
	r := factory.CheckResult{Gate: "judge", Round: 1, Presented: 5, GateDigest: "abc", Reviews: []factory.ReviewAttempt{
		{Agent: "busy", Result: "wait"}, {Agent: "first", Result: "reject"},
	}}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	x.state.Events = []factory.Event{{Operation: factory.OpGateResult, Subject: "story", Station: "review", Evidence: string(data)}}
	if _, votes := x.history(&r); len(votes) != 1 || !votes["first"].Reused {
		t.Fatal(votes)
	}
	r.Presented++
	if _, votes := x.history(&r); len(votes) != 0 {
		t.Fatal(votes)
	}
}

func TestResumeAC1ReviewsAfreshWithoutReusingEarlierVotes(t *testing.T) {
	x := suite{state: &factory.State{}, item: &factory.Item{ID: "story", Station: "review"}}
	r := factory.CheckResult{Gate: "judge", Round: 1, Presented: 5, GateDigest: "abc", Revision: "r1", Reviews: []factory.ReviewAttempt{
		{Agent: "first", Result: "reject"},
	}}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	x.state.Events = []factory.Event{
		{Operation: factory.OpGateResult, Subject: "story", Station: "review", Evidence: string(data)},
		{Operation: factory.OpResume, Subject: "other", Station: "review"},
	}
	if _, votes := x.history(&r); len(votes) != 1 {
		t.Fatalf("another item's resume discarded this item's votes: %v", votes)
	}
	x.state.Events = append(x.state.Events, factory.Event{Operation: factory.OpResume, Subject: "story", Station: "review"})
	if previous, votes := x.history(&r); len(votes) != 0 || previous.Revision != "" {
		t.Fatalf("AC1: a resumed story reused votes from before its resume: %v %+v", votes, previous)
	}
	again := r
	again.Reviews = []factory.ReviewAttempt{{Agent: "second", Result: "pass"}}
	data, err = json.Marshal(again)
	if err != nil {
		t.Fatal(err)
	}
	x.state.Events = append(x.state.Events, factory.Event{Operation: factory.OpGateResult, Subject: "story", Station: "review", Evidence: string(data)})
	if _, votes := x.history(&r); len(votes) != 1 || votes["second"].Result != "pass" {
		t.Fatalf("AC1: a vote after the resume is not reused: %v", votes)
	}
}

func TestApprovalInputCarriesTheCheckEvidence(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q", "-b", "main")
	run("-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-qm", "base")
	rev := run("rev-parse", "HEAD")
	f := &factory.Factory{Dir: t.TempDir()}
	out, err := f.PutBlob([]byte("ok  example/unit 0.1s\nUNIT-EVIDENCE\n"))
	if err != nil {
		t.Fatal(err)
	}
	x := suite{p: &policy.Policy{}, state: &factory.State{}, control: dir, f: f,
		item: &factory.Item{ID: "sto_1", Member: "self", Fields: map[string]string{"title": "t"}}, reset: map[string]time.Time{}}
	checks := []factory.CheckResult{{Gate: "unit", Result: "pass", Output: out}}
	for _, kind := range []string{"judge", "approval"} {
		r := review{def: kernel.Gate{Kind: kind}, result: factory.CheckResult{Gate: kind, Kind: kind, Round: 1, Base: rev, Revision: rev}}
		input, err := x.inputs(t.Context(), dir, &r, factory.CheckResult{}, checks)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(input, "UNIT-EVIDENCE") {
			t.Fatalf("%s input lacks the check output:\n%s", kind, input)
		}
		if strings.Contains(input, "You are the approver") {
			t.Fatalf("%s input carries the binary's approver framing:\n%s", kind, input)
		}
	}
}

// Story sto_74c26ae0 AC3: a constitution-review skill
// keeps contradicts-constitution in its rubric, and the judge's prompt
// holds the constitution in force (the applied policy's), never the one the
// diff proposes.
func TestConstitutionReviewJudgesByTheAppliedConstitution(t *testing.T) {
	skill, err := os.ReadFile(filepath.Join("testdata", "constitution-review.md"))
	if err != nil {
		t.Fatal(err)
	}
	rubric, err := rubricIDs(string(skill))
	if err != nil || !slices.Contains(rubric, "contradicts-constitution") {
		t.Fatalf("rubric %v %v", rubric, err)
	}

	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.org"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	write := func(text string) {
		if err := os.MkdirAll(filepath.Join(dir, ".satelle"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".satelle", "constitution.md"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		run("add", "-A")
	}
	run("init", "-q", "-b", "main")
	applied := "# Factory\n\nAPPLIED-RULE: the binary is mechanism.\n"
	write(applied)
	run("commit", "-qm", "base")
	base := run("rev-parse", "HEAD")
	write("# Factory\n\nPROPOSED-RULE: the binary is policy.\n")
	run("commit", "-qm", "revision")
	rev := run("rev-parse", "HEAD")

	p := &policy.Policy{Revision: base}
	p.Constitutions = map[string]kernel.Constitution{"constitution.md": policy.ParseConstitution("constitution.md", []byte(applied))}
	x := suite{p: p, state: &factory.State{}, control: dir, f: &factory.Factory{Dir: t.TempDir()},
		item: &factory.Item{ID: "sto_1", Member: "self", Fields: map[string]string{"title": "t"}}, reset: map[string]time.Time{}}
	for _, kind := range []string{"judge", "approval"} {
		r := review{def: kernel.Gate{Kind: kind, Skill: "constitution-review"}, skill: string(skill),
			result: factory.CheckResult{Gate: kind, Kind: kind, Round: 1, Base: base, Revision: rev}}
		input, err := x.inputs(t.Context(), dir, &r, factory.CheckResult{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, inForce, ok := strings.Cut(input, "Constitution in force (applied policy "+base)
		inForce, _, _ = strings.Cut(inForce, "Review skill")
		inForce, _, _ = strings.Cut(inForce, "The weakening check reported")
		if !ok || !strings.Contains(inForce, "APPLIED-RULE") || strings.Contains(inForce, "PROPOSED-RULE") {
			t.Fatalf("%s input's constitution in force:\n%s", kind, input)
		}
	}
	// No constitution in the applied policy: no section.
	x.p = &policy.Policy{Revision: base}
	r := review{def: kernel.Gate{Kind: "judge"}, result: factory.CheckResult{Gate: "judge", Kind: "judge", Round: 1, Base: base, Revision: rev}}
	if input, err := x.inputs(t.Context(), dir, &r, factory.CheckResult{}, nil); err != nil || strings.Contains(input, "Constitution in force") {
		t.Fatalf("without a constitution: %v\n%s", err, input)
	}
}
