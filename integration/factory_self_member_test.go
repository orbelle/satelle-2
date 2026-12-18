package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

const selfDefault = "default_workflow = \"delivery\"\n"

func routeSelfByCategory(s string) string {
	return strings.Replace(s, selfDefault, "[members.self.workflows]\nprocess = \"delivery\"\n", 1)
}

func noWorkflowOnSelf(s string) string {
	return strings.Replace(s, selfDefault, "", 1)
}

func TestAC1FactoryDoctorFailsWhenAWorkflowRunsOnSelfWithNoWorktreeRoot(t *testing.T) {
	for _, tc := range []struct {
		name  string
		route func(string) string
	}{
		{"default workflow", nil},
		{"category route", routeSelfByCategory},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHostFixture(t)
			f.selfRoute = tc.route
			f.substrateHost()
			checkout := f.freshHost("nuc")
			c := f.doctorJSON(checkout, 1).find("member", "self")
			if len(c) != 1 || c[0].Status != "fail" || !strings.Contains(c[0].Detail, "no worktree root") ||
				!strings.Contains(c[0].Detail, "workflow delivery runs on member self") ||
				!strings.Contains(c[0].Fix, "satelle member add self --checkout "+checkout+" --worktrees "+checkout+"-wt") {
				t.Fatalf("member self: %+v", c)
			}
			_, text := f.satelle(checkout, "factory", "doctor")
			if !strings.Contains(text, "fail  member    self: no worktree root") || !strings.Contains(text, "satelle member add self") {
				t.Fatalf("doctor text:\n%s", text)
			}
		})
	}
}

func TestAC2FactorySetupRegistersSelfWithTheControlCheckoutAndARootBesideIt(t *testing.T) {
	f := newHostFixture(t)
	f.selfRoute = routeSelfByCategory
	f.substrateHost()
	checkout := f.freshHost("nuc")
	f.git(checkout, "config", "user.name", "Ada Lovelace")
	wt := checkout + "-wt"
	got, out := f.satelle(checkout, "factory", "setup")
	if got != 0 && got != 2 {
		t.Fatalf("factory setup: exit %d\n%s", got, out)
	}
	if !strings.Contains(out, "member self: done: workflow delivery runs on member self: checkout "+checkout+", worktrees under "+wt+" (created)") {
		t.Fatalf("setup does not register member self:\n%s", out)
	}
	if info, err := os.Stat(wt); err != nil || !info.IsDir() {
		t.Fatalf("worktree root not created: %v", err)
	}
	local := read(t, filepath.Join(checkout, ".satelle", "members.local.toml"))
	if !strings.Contains(local, "[members.self]") || !strings.Contains(local, "checkout = '"+checkout+"'") || !strings.Contains(local, "worktrees = '"+wt+"'") {
		t.Fatalf("members.local.toml:\n%s", local)
	}
	if c := f.doctorJSON(checkout, 0).find("member", "self"); len(c) != 1 || c[0].Status != "pass" || !strings.Contains(c[0].Detail, "worktrees under "+wt) {
		t.Fatalf("member self after setup: %+v", c)
	}
	again := f.expect(0, checkout, "factory", "setup")
	if !strings.Contains(again, "member self: already done: ") {
		t.Fatalf("a second setup:\n%s", again)
	}
}

func TestAC3NoWorkflowOnSelfIsNeitherCheckedNorRegistered(t *testing.T) {
	f := newHostFixture(t)
	f.selfRoute = noWorkflowOnSelf
	f.substrateHost()
	checkout := f.freshHost("nuc")
	f.git(checkout, "config", "user.name", "Ada Lovelace")
	if c := f.doctorJSON(checkout, 1).find("member", "self"); len(c) != 0 {
		t.Fatalf("doctor checked member self: %+v", c)
	}
	_, out := f.satelle(checkout, "factory", "setup")
	if strings.Contains(out, "member self") {
		t.Fatalf("setup registered member self:\n%s", out)
	}
	if local, err := os.ReadFile(filepath.Join(checkout, ".satelle", "members.local.toml")); err == nil && strings.Contains(string(local), "members.self") {
		t.Fatalf("members.local.toml has member self:\n%s", local)
	}
	_, report := f.satelle(checkout, "factory", "doctor")
	if strings.Contains(report, "member    self") {
		t.Fatalf("doctor after setup reports member self:\n%s", report)
	}
}

func TestAC4AStoryWhoseWorktreeCannotBePreparedIsHeldAtOnce(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	if err := os.Remove(filepath.Join(x.project, "members.local.toml")); err != nil {
		t.Fatal(err)
	}
	id := x.story(t, "unplaced member", "")
	held := func(s *factory.State) bool {
		h := s.Items[id].Hold
		return h != nil && h.Obligation == factory.LaunchFailed
	}
	s, log := x.until(t, 4, held)
	it := s.Items[id]
	reason := frame.HoldReason(it.Hold)
	if it.Station != "code" || !strings.Contains(reason, "the worktree cannot be prepared: member self has no checkout or worktree root on this host") ||
		!strings.Contains(reason, "satelle member add self --checkout "+x.repo+" --worktrees "+x.repo+"-wt") {
		t.Fatalf("hold: %+v (%s)\n%s", it.Hold, reason, log)
	}
	if n := countOps(s, id, "", factory.OpLapse); n != 0 {
		t.Fatalf("%d lapses before the hold\n%s", n, log)
	}
	if n := countOps(s, id, "", factory.OpLaunch); n != 0 {
		t.Fatalf("%d launches before the hold\n%s", n, log)
	}
	for range 2 {
		log += x.serve(t)
	}
	s = snapshotOf(t, x.project)
	if n := countOps(s, id, "code", factory.OpHold); n != 1 || countOps(s, id, "", factory.OpLapse) != 0 {
		t.Fatalf("held %d times\n%s", n, log)
	}
	x.c.expect(0, x.repo, "member", "add", "self", "--checkout", x.repo, "--worktrees", x.wtRoot)
	s, log = x.until(t, 4, func(s *factory.State) bool { return countOps(s, id, "", factory.OpLaunch) > 0 })
	if countOps(s, id, "code", factory.OpHoldReleased) != 1 || !strings.Contains(log, "released") {
		t.Fatalf("not released once:\n%s", log)
	}
}
