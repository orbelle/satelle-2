package integration

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
)

func TestAC1AC2EveryStoryThatBreaksTheCandidateAloneIsExtractedAndTheRestLand(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 3, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	tr := x.train(x.f, "satelle", x.repo)
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	b := x.approve(x.f, "Break it", map[string]string{"broken": "x\n"})
	c := x.approve(x.f, "Crack it", map[string]string{"cracked": "x\n"})
	var cnd *factory.Item
	for range 4 {
		x.sweep(tr)
		if cs := candidates(x.state(x.f)); len(cs) == 1 && cs[0].Done {
			cnd = cs[0]
			break
		}
	}
	if cnd == nil {
		t.Fatalf("AC2: the candidate did not land\n%s", x.logged())
	}
	s := x.state(x.f)
	x.landedOnce(s, cnd, a)
	if !slices.Equal(cnd.Train.Extracted, []string{b, c}) {
		t.Fatalf("AC1: extracted %v, want %s and %s\n%s", cnd.Train.Extracted, b, c, x.logged())
	}
	for story, own := range map[string][2]string{b: {"broken-file", "cracked-file"}, c: {"cracked-file", "broken-file"}} {
		if it := s.Items[story]; it.Station != "code" || it.Done {
			t.Fatalf("AC1: %s at %s, not returned to code", story, it.Station)
		}
		ret := events(s, story, factory.OpReturn)
		if len(ret) != 1 || !strings.Contains(ret[0].Evidence, own[0]+" fails with "+story+" alone") || strings.Contains(ret[0].Evidence, own[1]) {
			t.Fatalf("AC1: %s's return does not name its own failing test %s alone: %+v", story, own[0], ret)
		}
	}
	tree := git(t, x.repo, "ls-tree", "-r", "--name-only", x.remoteMain())
	if strings.Contains(tree, "broken") || strings.Contains(tree, "cracked") || !strings.Contains(tree, "a.txt") {
		t.Fatalf("AC2: main holds %s", tree)
	}
	if cnd.Rejections["integration-tests"] != 1 {
		t.Fatalf("AC1: the extractions of one isolation counted %d rounds, want 1", cnd.Rejections["integration-tests"])
	}
}

func TestAC3AC4AFailureEveryRebuildAloneShowsHoldsTheCandidateNamingTheBase(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 2, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	tr := x.train(x.f, "satelle", x.repo)
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	b := x.approve(x.f, "Add b", map[string]string{"b.txt": "b\n"})
	writeFile(t, filepath.Join(x.repo, "broken"), "x\n")
	git(t, x.repo, "add", "broken")
	git(t, x.repo, "commit", "-q", "-m", "break main")
	git(t, x.repo, "push", "-q", "origin", "HEAD:refs/heads/main")
	var cnd *factory.Item
	for range 4 {
		x.sweep(tr)
		if cs := candidates(x.state(x.f)); len(cs) == 1 && cs[0].Hold != nil {
			cnd = cs[0]
			break
		}
	}
	if cnd == nil {
		t.Fatalf("AC3: no held candidate\n%s", x.logged())
	}
	if cnd.Hold.Obligation != "base" || !strings.Contains(cnd.Hold.Evidence, "base "+cnd.Train.Base[:7]) || !strings.Contains(cnd.Hold.Evidence, "broken-file") {
		t.Fatalf("AC3: the hold does not name the base: %+v\n%s", cnd.Hold, x.logged())
	}
	if !slices.Equal(cnd.Train.Stories, []string{a, b}) || len(cnd.Train.Extracted) != 0 {
		t.Fatalf("AC3: a story left for the base's failure: %+v", cnd.Train)
	}
	out := newCLI(t).run(x.repo, true, "", "show", cnd.ID)
	for _, want := range []string{"probed:    without " + a + ": reject", "probed:    without " + b + ": reject",
		"probed:    " + a + " alone: reject", "probed:    " + b + " alone: reject"} {
		i := strings.Index(out, want)
		if i < 0 {
			t.Fatalf("AC4: show lacks %q:\n%s", want, out)
		}
		if line := strings.SplitN(out[i:], "\n", 3); len(line) < 2 || strings.TrimSpace(line[1]) != "failing: broken-file" {
			t.Fatalf("AC4: the probe %q lists no failing tests:\n%s", want, out)
		}
	}
}

func TestAC4AnExtractingCandidateShowsTheTestsEachProbeFailed(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 3, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	b := x.approve(x.f, "Break it", map[string]string{"broken": "x\n"})
	c := x.approve(x.f, "Crack it", map[string]string{"cracked": "x\n"})
	k := &killAt{TrainLedger: x.f}
	k.after = func(st factory.TrainStep) {
		if st.Step == factory.StepExtract {
			k.dead.Store(true)
		}
	}
	tr := x.train(k, "satelle", x.repo)
	if err := tr.Sweep(gate.WithSlotDir(t.Context(), x.slots)); err != nil {
		t.Logf("the killed sweep: %v", err)
	}
	var cnd *factory.Item
	if cs := candidates(x.state(x.f)); len(cs) == 1 {
		cnd = cs[0]
	}
	if cnd == nil || !slices.Equal(cnd.Train.Extracted, []string{b}) || !slices.Equal(cnd.Train.Stories, []string{a, c}) || cnd.Train.Failed == "" {
		t.Fatalf("AC4: no candidate extracting between its stories failing alone: %+v\n%s", cnd, x.logged())
	}
	out := newCLI(t).run(x.repo, true, "", "show", cnd.ID)
	for want, failing := range map[string]string{
		"probed:    " + a + " alone: pass":     "",
		"probed:    " + b + " alone: reject":   "broken-file",
		"probed:    " + c + " alone: reject":   "cracked-file",
		"probed:    without " + c + ": reject": "broken-file",
	} {
		i := strings.Index(out, want)
		if i < 0 {
			t.Fatalf("AC4: show lacks %q:\n%s", want, out)
		}
		next := strings.TrimSpace(strings.SplitN(out[i:], "\n", 3)[1])
		if failing == "" && strings.HasPrefix(next, "failing:") || failing != "" && next != "failing: "+failing {
			t.Fatalf("AC4: the probe %q lists %q, want failing %q:\n%s", want, next, failing, out)
		}
	}
}
