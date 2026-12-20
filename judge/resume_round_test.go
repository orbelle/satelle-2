package judge

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func gateResult(t *testing.T, station string, r factory.CheckResult) factory.Event {
	t.Helper()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return factory.Event{Operation: factory.OpGateResult, Subject: "story", Station: station, Evidence: string(data)}
}

func resumed(t *testing.T, station, to string) factory.Event {
	t.Helper()
	data, err := json.Marshal(map[string]any{"station": station, "to": to, "cause": factory.ResumeAbandoned})
	if err != nil {
		t.Fatal(err)
	}
	return factory.Event{Operation: factory.OpResume, Subject: "story", Station: to, Evidence: string(data)}
}

func TestAC1AResumeAtCodeKeepsTheApprovalStationsPreviousReview(t *testing.T) {
	x := suite{state: &factory.State{}, item: &factory.Item{ID: "story", Station: "approval"}}
	first := factory.CheckResult{Gate: "approve", Round: 1, Presented: 3, Revision: "r1",
		Reviews: []factory.ReviewAttempt{{Agent: "approver", Result: "reject"}}}
	x.state.Events = []factory.Event{gateResult(t, "approval", first), resumed(t, "code", "code")}
	next := factory.CheckResult{Gate: "approve", Round: 2, Presented: 9, Revision: "r2"}
	if previous, _ := x.history(&next); previous.Revision != "r1" {
		t.Fatalf("AC1: a resume at code dropped approval's round 1 review: %+v", previous)
	}
	x.state.Events = append(x.state.Events, resumed(t, "approval", "code"))
	if previous, _ := x.history(&next); previous.Revision != "" {
		t.Fatalf("a resume that restarts approval's rounds kept its earlier review: %+v", previous)
	}
}

func TestAC2ARoundAboveOneWithNoPreviousReviewReviewsTheWholeDiff(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.org"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("commit", "--allow-empty", "-qm", "base")
	base := git("rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(dir, "feature"), []byte("WHOLE-DIFF\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "feature")
	git("commit", "-qm", "feature")
	rev := git("rev-parse", "HEAD")
	fake := &fakeLauncher{}
	x := suite{Runner: Runner{Launcher: fake}, p: &policy.Policy{}, state: &factory.State{}, control: dir,
		f: &factory.Factory{Dir: t.TempDir()}, item: &factory.Item{ID: "story", Member: "self", Station: "approval"}, reset: map[string]time.Time{}}
	x.p.Agents = map[string]kernel.Agent{"first": {Family: "B"}}
	r := review{def: kernel.Gate{Panel: 1}, roster: []string{"first"}, timeout: time.Minute,
		result: factory.CheckResult{Gate: "approve", Round: 2, Base: base, Revision: rev, Policy: rev}}
	if err := x.panel(t.Context(), &r, nil); err != nil {
		t.Fatal(err)
	}
	if r.result.Result != "reject" && r.result.Result != "pass" {
		t.Fatalf("AC2: round 2 with no previous review did not record a result: %+v", r.result)
	}
	if len(fake.calls) == 0 || !strings.Contains(fake.calls[0].Prompt, "WHOLE-DIFF") || !strings.Contains(fake.calls[0].Prompt, "the whole diff above is unreviewed") {
		t.Fatalf("AC2: the reviewer was not given the whole diff: %d calls", len(fake.calls))
	}
}
