package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

// x02 B7: the owner closes a parked story whose work reached the member's
// main outside the factory, and cancels or supersedes a story, through the
// CLI; every refusal exits 2 and records nothing.
func TestStoryCloseAndCancel(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	c := x.c
	landed := x.story(t, "merged by a pull request", "")
	viaOrigin := x.story(t, "merged at origin only", "")
	obsolete := x.story(t, "obsolete", "")
	successor := x.story(t, "the successor", "")
	byOperator := x.story(t, "cancelled by an operator", "")
	for _, id := range []string{landed, viaOrigin, successor} {
		c.expect(0, x.repo, "park", id, "--why", "worked outside the factory")
	}
	c.expect(0, x.repo, "principal", "add", "ann", "--kind", "person", "--roles", "intake,operator")

	// A commit on main, one on origin/main only, and one on no main.
	writeFile(t, filepath.Join(x.repo, "landed.txt"), "landed\n")
	onMain := commit(t, x.repo, "landed by a pull request")
	git(t, x.repo, "checkout", "-q", "-b", "side")
	writeFile(t, filepath.Join(x.repo, "origin.txt"), "origin\n")
	onOrigin := commit(t, x.repo, "merged at origin")
	git(t, x.repo, "push", "-q", "origin", "side:main")
	git(t, x.repo, "fetch", "-q", "origin")
	writeFile(t, filepath.Join(x.repo, "stray.txt"), "stray\n")
	stray := commit(t, x.repo, "never merged")
	git(t, x.repo, "checkout", "-q", "main")
	if err := os.Remove(filepath.Join(x.repo, "stray.txt")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}

	unchanged := func(what string, run func()) {
		t.Helper()
		before := snapshotOf(t, x.project).Sequence
		run()
		if after := snapshotOf(t, x.project).Sequence; after != before {
			t.Fatalf("%s recorded %d events", what, after-before)
		}
	}

	// AC2: a commit on no main, or none at all, is refused with exit 2.
	unchanged("AC2", func() {
		c.expect(2, x.repo, "story", "close", landed, "--landed", stray[:12], "--why", "merged")
		c.expect(2, x.repo, "story", "close", landed, "--landed", "0000000", "--why", "merged")
		c.expect(2, x.repo, "story", "close", landed, "--landed", "no-such-ref", "--why", "merged")
	})

	// AC3: an agent, a person without role owner, a run under SATELLE_ITEM,
	// a live lease or a missing --why is refused with exit 2, for both.
	unchanged("AC3", func() {
		c.expect(2, x.repo, "-actor", "claude", "story", "close", landed, "--landed", onMain, "--why", "merged")
		c.expect(2, x.repo, "-actor", "ann", "story", "close", landed, "--landed", onMain, "--why", "merged")
		c.expect(2, x.repo, "story", "close", landed, "--landed", onMain)
		c.expect(2, x.repo, "story", "close", landed, "--landed", onMain, "--why", "  ")
		c.expect(2, x.repo, "-actor", "claude", "story", "cancel", obsolete, "--why", "obsolete")
		c.expect(2, x.repo, "story", "cancel", obsolete)
		for _, args := range [][]string{
			{"story", "close", landed, "--landed", onMain, "--why", "merged"},
			{"story", "cancel", obsolete, "--why", "obsolete"},
		} {
			if code, out, errOut := c.exec(x.repo, "", []string{"SATELLE_ITEM=" + obsolete}, args...); code != 2 {
				t.Fatalf("under SATELLE_ITEM %v: exit %d %s%s", args, code, out, errOut)
			}
		}
	})
	// A story under a live lease is refused too.
	f, err := factory.Open(filepath.Join(x.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	held, err := f.Claim("claude", factory.Claim{Item: obsolete})
	if err != nil {
		t.Fatal(err)
	}
	unchanged("AC3 lease", func() {
		c.expect(2, x.repo, "story", "cancel", obsolete, "--why", "obsolete")
	})
	if err := f.Release("claude", obsolete, held.Lease.Epoch); err != nil {
		t.Fatal(err)
	}

	// AC1: a commit on main, given abbreviated, closes the parked story at
	// its full ID; a commit only on origin/main closes too.
	out := c.expect(0, x.repo, "story", "close", landed, "--landed", onMain[:10], "--why", "merged by PR #7")
	if !strings.Contains(out, landed+" closed as done at "+onMain) {
		t.Fatalf("close: %s", out)
	}
	c.expect(0, x.repo, "story", "close", viaOrigin, "--landed", onOrigin, "--why", "merged at origin")
	s := snapshotOf(t, x.project)
	for id, rev := range map[string]string{landed: onMain, viaOrigin: onOrigin} {
		it := s.Items[id]
		if !it.Done || it.Revision != rev || it.Hold != nil || it.CheckWait != nil || len(it.Route) == 0 {
			t.Fatalf("closed %s: %+v", id, it)
		}
		ev := evidenceOf[map[string]string](t, s, factory.OpStoryClose, id)
		if len(ev) != 1 || ev[0]["revision"] != rev || ev[0]["why"] == "" {
			t.Fatalf("story.close for %s: %v", id, ev)
		}
	}
	done := c.expect(0, x.repo, "story", "list", "--state", "done")
	if !strings.Contains(done, landed) || !strings.Contains(done, viaOrigin) {
		t.Fatalf("story list --state done: %s", done)
	}
	c.expect(2, x.repo, "story", "close", landed, "--landed", onMain, "--why", "again")

	// AC5: an unknown story or the story itself as --superseded-by is refused.
	unchanged("AC5", func() {
		c.expect(2, x.repo, "story", "cancel", obsolete, "--why", "replaced", "--superseded-by", "sto_00000000")
		c.expect(2, x.repo, "story", "cancel", obsolete, "--why", "replaced", "--superseded-by", obsolete)
	})

	// AC4: the active story is cancelled, superseded by another; the
	// successor, parked, is cancelled without one.
	out = c.expect(0, x.repo, "story", "cancel", obsolete, "--why", "replaced", "--superseded-by", successor)
	if !strings.Contains(out, obsolete+" cancelled, superseded by "+successor) {
		t.Fatalf("cancel: %s", out)
	}
	c.expect(0, x.repo, "story", "cancel", successor, "--why", "dropped")
	out = c.expect(0, x.repo, "-actor", "ann", "story", "cancel", byOperator, "--why", "obsolete")
	if !strings.Contains(out, byOperator+" cancelled") {
		t.Fatalf("operator cancel: %s", out)
	}
	s = snapshotOf(t, x.project)
	if ev := evidenceOf[map[string]string](t, s, factory.OpStoryCancel, byOperator); len(ev) != 1 || ev[0]["why"] != "obsolete" {
		t.Fatalf("operator story.cancel: %v", ev)
	}
	for i := len(s.Events) - 1; i >= 0; i-- {
		if e := s.Events[i]; e.Operation == factory.OpStoryCancel {
			if e.Actor != "ann" {
				t.Fatalf("operator story.cancel recorded by %s", e.Actor)
			}
			break
		}
	}
	if ev := evidenceOf[map[string]string](t, s, factory.OpStoryCancel, obsolete); len(ev) != 1 || ev[0]["why"] != "replaced" || ev[0]["superseded_by"] != successor {
		t.Fatalf("story.cancel: %v", ev)
	}
	if ev := evidenceOf[map[string]string](t, s, factory.OpStoryCancel, successor); len(ev) != 1 || ev[0]["superseded_by"] != "" {
		t.Fatalf("story.cancel without superseded_by: %v", ev)
	}
	for _, id := range []string{obsolete, successor, byOperator} {
		if it := s.Items[id]; !it.Cancelled || it.Hold != nil {
			t.Fatalf("cancelled %s: %+v", id, it)
		}
	}
	var rows []struct{ ID, State string }
	if err := json.Unmarshal([]byte(c.expect(0, x.repo, "story", "list", "--state", "cancelled", "--json")), &rows); err != nil || len(rows) != 3 {
		t.Fatalf("story list --state cancelled: %+v %v", rows, err)
	}
	claims := claimsOf(s, obsolete)
	x.serve(t)
	if s := snapshotOf(t, x.project); claimsOf(s, obsolete) != claims || claimsOf(s, successor) != 0 {
		t.Fatalf("serve worked a cancelled story: %+v", s.Items[obsolete])
	}
}

func TestAC1AC2AC3OrchestratorCancelsADuplicateLandedOnMain(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	c := x.c
	duplicate := x.story(t, "landed on the second host", "")
	plain := x.story(t, "still wanted", "")
	c.expect(0, x.repo, "park", duplicate, "--why", "moved to the second host")
	c.expect(0, x.repo, "principal", "add", "orc", "--kind", "agent", "--roles", "orchestrator")
	orc := []string{"SATELLE_PRINCIPAL=orc", "SATELLE_ROLE=orchestrator", "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=close-orc"}

	writeFile(t, filepath.Join(x.repo, "landed.txt"), "landed\n")
	onMain := commit(t, x.repo, "landed elsewhere")
	git(t, x.repo, "checkout", "-q", "-b", "side")
	writeFile(t, filepath.Join(x.repo, "stray.txt"), "stray\n")
	stray := commit(t, x.repo, "never merged")
	git(t, x.repo, "checkout", "-q", "main")

	run := func(want int, args ...string) string {
		t.Helper()
		code, out, errOut := c.exec(x.repo, "", orc, args...)
		if code != want {
			t.Fatalf("satelle %v as orc: exit %d, want %d\n%s%s", args, code, want, out, errOut)
		}
		return out + errOut
	}
	unchanged := func(what string, fn func()) {
		t.Helper()
		before := snapshotOf(t, x.project).Sequence
		fn()
		if after := snapshotOf(t, x.project).Sequence; after != before {
			t.Fatalf("%s recorded %d events", what, after-before)
		}
	}

	opened := snapshotOf(t, x.project).Sequence
	if out := run(2, "story", "cancel", duplicate, "--why", "landed", "--landed-at", stray); !strings.Contains(out, "has not reached") {
		t.Fatalf("AC2 refusal: %s", out)
	}
	var session string
	for _, e := range snapshotOf(t, x.project).Events {
		if e.Sequence <= opened {
			continue
		}
		if e.Operation != factory.OpOrchestratorOpen || !factory.IsOrchestratorSession(e.Subject) || e.Session != "close-orc" {
			t.Fatalf("AC2 refused cancel recorded %s %s in session %s", e.Operation, e.Subject, e.Session)
		}
		session = e.Subject
	}
	if session == "" {
		t.Fatal("the orchestrator command opened no hub-issued orchestrator session")
	}
	unchanged("AC2", func() {
		run(2, "story", "cancel", duplicate, "--why", "landed", "--landed-at", stray)
		run(2, "story", "cancel", duplicate, "--why", "landed", "--landed-at", "no-such-ref")
		run(2, "story", "cancel", duplicate, "--why", "landed", "--landed-at", onMain, "--superseded-by", plain)
	})
	unchanged("AC3", func() {
		run(2, "story", "cancel", plain, "--why", "  ")
	})
	if s := snapshotOf(t, x.project); s.Items[duplicate].Cancelled || s.Items[plain].Cancelled {
		t.Fatal("a refused cancel cancelled a story")
	}

	out := run(0, "story", "cancel", duplicate, "--why", "landed on the second host as b49f240", "--landed-at", onMain[:10])
	if !strings.Contains(out, duplicate+" cancelled, landed at "+onMain) {
		t.Fatalf("AC1 cancel: %s", out)
	}
	s := snapshotOf(t, x.project)
	if it := s.Items[duplicate]; !it.Cancelled || it.Done || it.Hold != nil {
		t.Fatalf("AC1 cancelled story: %+v", it)
	}
	ev := evidenceOf[map[string]string](t, s, factory.OpStoryCancel, duplicate)
	if len(ev) != 1 || ev[0]["landed_at"] != onMain || ev[0]["why"] != "landed on the second host as b49f240" {
		t.Fatalf("AC1 story.cancel: %v", ev)
	}
	for i := len(s.Events) - 1; i >= 0; i-- {
		if e := s.Events[i]; e.Operation == factory.OpStoryCancel {
			if e.Actor != session {
				t.Fatalf("AC1 story.cancel recorded by %s (%s)", e.Actor, e.ActorKind)
			}
			break
		}
	}
	if s.Items[plain].Cancelled {
		t.Fatal("AC1 cancelled the other story")
	}
	if out := run(0, "story", "cancel", plain, "--why", "not wanted"); !strings.Contains(out, plain+" cancelled") {
		t.Fatalf("orchestrator cancel without --landed-at: %s", out)
	}
	if !snapshotOf(t, x.project).Items[plain].Cancelled {
		t.Fatal("the orchestrator's cancel left the story active")
	}
}
