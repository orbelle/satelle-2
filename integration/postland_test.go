package integration

import (
	"encoding/json"
	"errors"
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
	return postLandRepoWith(t, rounds, "", rebuild)
}

func postLandRepoWith(t *testing.T, rounds int, member, rebuild string) *trainFixture {
	t.Helper()
	commands := fmt.Sprintf("rebuild = %q\n", rebuild)
	return trainRepoWithMember(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}", member, commands, func(release string) string {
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

func TestAC1AC3TrainRunsThePostLandCommandAfterTheLandingAtTheLandedRevisionWithTheMembersEnvironment(t *testing.T) {
	t.Parallel()
	out := filepath.Join(t.TempDir(), "postland.out")
	rebuild := "printf '%s|%s|%s|%s|%s|%s\\n' {sha} {main} {remote} {base} {item} {branch} > " + out +
		" && pwd >> " + out + " && git rev-parse HEAD >> " + out + " && env | grep '^SATELLE_\\|^DEPLOY_TARGET=' | sort >> " + out +
		" && test -f {scripts}/land.sh && echo built > build.out && echo rebuilt the landed build"
	x := postLandRepoWith(t, 0, "needs = [\"sh\", \"git\"]\n[members.self.env]\nDEPLOY_TARGET = \"staging\"\n", rebuild)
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
	dir := filepath.Join(x.wt, c.ID)
	if real, _ := filepath.EvalSymlinks(dir); lines[1] != dir && lines[1] != real {
		t.Fatalf("AC1: ran in %s, not a checkout of the member at %s", lines[1], dir)
	}
	if lines[2] != c.Train.Landed {
		t.Fatalf("AC1: ran at %s, not the landed revision %s", lines[2], c.Train.Landed)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the checkout the post-land command ran in, with its output, is left at %s: %v", dir, err)
	}
	if head := strings.TrimSpace(git(t, x.repo, "rev-parse", "HEAD")); head == c.Train.Landed {
		t.Fatalf("the fixture's member checkout is already at the landed revision %s, so it shows nothing", head)
	}
	for _, env := range []string{"SATELLE_SHA=" + c.Train.Landed, "SATELLE_MAIN=main", "SATELLE_REMOTE=origin",
		"SATELLE_BASE=" + c.Train.Base, "SATELLE_ITEM=" + c.ID, "SATELLE_BRANCH=" + c.Train.Branch,
		"SATELLE_CHECKOUT=" + x.repo, "DEPLOY_TARGET=staging"} {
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

func TestAC2AFailingPostLandCommandHoldsWithItsLastLinesWithoutUnlanding(t *testing.T) {
	t.Parallel()
	x := postLandRepo(t, 2, "seq 1 40; echo the build broke; exit 3")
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
	if c.Hold == nil || c.Hold.Station != "rebuild" || c.Station != "rebuild" || !strings.Contains(c.Hold.Obligation, "post-land") {
		t.Fatalf("AC2: past its rounds: at %s hold %+v\n%s", c.Station, c.Hold, x.logged())
	}
	var held struct{ Why string }
	if err := json.Unmarshal([]byte(c.Hold.Evidence), &held); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(held.Why, "last lines:\n22\n") || !strings.HasSuffix(held.Why, "40\nthe build broke") || strings.Contains(held.Why, "\n21\n") {
		t.Fatalf("AC2: the hold's evidence is not the output's last lines: %q", held.Why)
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

func TestAC4AHostThatLacksAProgramTheMemberNeedsDoesNotRunThePostLandCommand(t *testing.T) {
	t.Parallel()
	ran := filepath.Join(t.TempDir(), "ran")
	x := postLandRepoWith(t, 2, "needs = [\"sh\", \"satelle-no-such-program\"]\n", "touch "+ran)
	tr := x.train(x.f, "satelle", x.repo)
	x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	x.sweep(tr)
	s := x.state(x.f)
	c := candidates(s)[0]
	if _, err := os.Stat(ran); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("AC4: the post-land command ran on a host that lacks a program the member needs: %v", err)
	}
	if c.Station != "rebuild" || c.Hold != nil || c.Rejections["rebuild"] != 0 || c.Train.Landed == "" {
		t.Fatalf("AC4: at %s hold %+v rejections %v\n%s", c.Station, c.Hold, c.Rejections, x.logged())
	}
	if c.CheckWait == nil || c.CheckWait.Cause != "programs" {
		t.Fatalf("AC4: the candidate does not wait for a host with the programs: %+v\n%s", c.CheckWait, x.logged())
	}
	for _, step := range trainSteps(s, c.ID) {
		if step["step"] == factory.StepRan || step["step"] == factory.StepFailed {
			t.Fatalf("AC4: a step %v was recorded", step)
		}
	}
}
