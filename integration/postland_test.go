package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

// postLandRepo is the release-train fixture whose release station is
// followed by a post-land station, rebuild (action run, command rebuild,
// rounds), declared as generic substrate: a member command and a workflow
// station, nothing compiled in.
func postLandRepo(t *testing.T, rounds int, rebuild string) *trainFixture {
	t.Helper()
	commands := fmt.Sprintf("rebuild = %q\n", rebuild)
	return trainRepoWith(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}", commands, func(release string) string {
		const land = `rounds = 2, next = "done", category = "release" }`
		if !strings.Contains(release, land) {
			t.Fatalf("the pack's release station changed: %s", release)
		}
		return strings.Replace(release, land, `rounds = 2, next = "rebuild", category = "release" }`+"\n"+
			fmt.Sprintf(`rebuild = { action = "run", command = "rebuild", rounds = %d, next = "done", category = "release" }`, rounds), 1)
	}, nil)
}

// trainSteps decodes the candidate's train.step events.
func trainSteps(s *factory.State, id string) []map[string]any {
	var out []map[string]any
	for _, e := range events(s, id, factory.OpTrainStep) {
		var step map[string]any
		if json.Unmarshal([]byte(e.Evidence), &step) == nil {
			out = append(out, step)
		}
	}
	return out
}

// AC2: a candidate whose land station succeeded moves to its post-land
// station with its stories already done at the landed revision; the train
// runs the member's declared command in the member checkout with the land
// command's placeholders ({sha} {main} {remote} {base} {item} {branch}
// {scripts}) and SATELLE_* environment, stores its output as an evidence
// blob, advances the candidate to done on exit 0 and cleans up there.
func TestTrainRunsThePostLandCommandAfterTheLanding(t *testing.T) {
	t.Parallel()
	out := filepath.Join(t.TempDir(), "postland.out")
	rebuild := "printf '%s|%s|%s|%s|%s|%s\\n' {sha} {main} {remote} {base} {item} {branch} > " + out +
		" && pwd >> " + out + " && env | grep '^SATELLE_' | sort >> " + out +
		" && test -f {scripts}/land.sh && echo rebuilt the landed build"
	x := postLandRepo(t, 0, rebuild)
	tr := x.train(x.f, "satelle", x.repo)
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	x.sweep(tr)
	s := x.state(x.f)
	cs := candidates(s)
	if len(cs) != 1 {
		t.Fatalf("%d candidates\n%s", len(cs), x.logged())
	}
	c := cs[0]
	x.landedOnce(s, c, a) // done, main at the landed revision, cleaned up
	if c.Station != "done" {
		t.Fatalf("candidate at %s, not done\n%s", c.Station, x.logged())
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("the post-land command did not run: %v\n%s", err, x.logged())
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := strings.Join([]string{c.Train.Landed, "main", "origin", c.Train.Base, c.ID, c.Train.Branch}, "|")
	if lines[0] != want {
		t.Fatalf("placeholders %q, want %q", lines[0], want)
	}
	if real, _ := filepath.EvalSymlinks(x.repo); lines[1] != x.repo && lines[1] != real {
		t.Fatalf("ran in %s, not the member checkout %s", lines[1], x.repo)
	}
	for _, env := range []string{"SATELLE_SHA=" + c.Train.Landed, "SATELLE_MAIN=main", "SATELLE_REMOTE=origin",
		"SATELLE_BASE=" + c.Train.Base, "SATELLE_ITEM=" + c.ID, "SATELLE_BRANCH=" + c.Train.Branch} {
		if !strings.Contains(string(data), env+"\n") {
			t.Errorf("environment lacks %s:\n%s", env, data)
		}
	}
	// The stories were recorded done at the landing, before the command ran.
	var landedAt, ranAt uint64
	for _, e := range s.Events {
		switch {
		case e.Subject == a && e.Operation == factory.OpAdvance && e.Station == "done":
			landedAt = e.Sequence
		case e.Subject == c.ID && e.Operation == factory.OpTrainStep && strings.Contains(e.Evidence, `"step":"ran"`):
			ranAt = e.Sequence
		}
	}
	if landedAt == 0 || ranAt == 0 || landedAt > ranAt {
		t.Fatalf("story done at event %d, post-land ran at %d", landedAt, ranAt)
	}
	steps := trainSteps(s, c.ID)
	last := steps[len(steps)-1]
	if last["step"] != factory.StepRan {
		t.Fatalf("last step %v", last)
	}
	blob, err := x.f.Blob(fmt.Sprint(last["evidence"]))
	if err != nil || !strings.Contains(string(blob), "rebuilt the landed build") {
		t.Fatalf("the command's output is not the ran step's evidence: %q %v", blob, err)
	}
}

// AC2: a post-land command that exits non-zero records the failure with
// its output as evidence and is retried on a later sweep; past its rounds
// the candidate holds at the post-land station. Main stays at the landed
// revision and the stories stay done: nothing is reverted or un-landed.
func TestAFailingPostLandCommandHoldsWithoutUnlanding(t *testing.T) {
	t.Parallel()
	x := postLandRepo(t, 2, "echo the build broke; exit 3")
	tr := x.train(x.f, "satelle", x.repo)
	tr.RetryWait = time.Hour // one attempt per sweep: the retry waits for a later one
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	x.sweep(tr)
	s := x.state(x.f)
	c := candidates(s)[0]
	if c.Hold != nil || c.Station != "rebuild" || c.Rejections["rebuild"] != 1 || c.Train.Landed == "" {
		t.Fatalf("after one failure: at %s hold %+v rejections %v\n%s", c.Station, c.Hold, c.Rejections, x.logged())
	}
	landed := c.Train.Landed
	tr.RetryWait = time.Nanosecond
	x.sweep(tr) // the retry fails again: rounds 2 spent
	s = x.state(x.f)
	c = s.Items[c.ID]
	if c.Hold == nil || c.Hold.Station != "rebuild" || !strings.Contains(c.Hold.Obligation, "post-land") {
		t.Fatalf("past its rounds: at %s hold %+v\n%s", c.Station, c.Hold, x.logged())
	}
	if story := s.Items[a]; !story.Done || story.Revision != landed || x.remoteMain() != landed || c.Train.Landed != landed {
		t.Fatalf("the failure un-landed: story done %v at %s, origin main %s, landed %s", story.Done, story.Revision, x.remoteMain(), landed)
	}
	failures := 0
	for _, step := range trainSteps(s, c.ID) {
		if step["step"] != factory.StepFailed {
			continue
		}
		failures++
		if blob, err := x.f.Blob(fmt.Sprint(step["evidence"])); err != nil || !strings.Contains(string(blob), "the build broke") {
			t.Fatalf("failed step evidence %q %v", blob, err)
		}
	}
	if failures != 2 {
		t.Fatalf("%d failed steps, want 2", failures)
	}
}
