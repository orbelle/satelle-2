package integration

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

// S26: a reviewer launch that fails to exec for a reason retrying will not
// change is recorded once and held with its reason, not retried every
// sweep; it resumes when the executable appears. A transient unavailable
// judge is retried, but its wait is recorded once.

func countOps(s *factory.State, id, station, op string) int {
	n := 0
	for _, e := range s.Events {
		if e.Subject == id && e.Operation == op && (station == "" || e.Station == station) {
			n++
		}
	}
	return n
}

func TestAnUnlaunchableReviewerHoldsOnceWithItsReason(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	agy := filepath.Join(x.agentDir, "agy")
	path := filepath.Join(x.project, "agents.toml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reviewer := filepath.Join(x.agentDir, "reviewer.sh")
	agents := strings.Replace(string(b), "launch = ["+strconv.Quote(reviewer)+", \"{prompt}\"]", "launch = ["+strconv.Quote(agy)+", \"{prompt}\"]", 1)
	if agents == string(b) {
		t.Fatal("reviewer launch not found in agents.toml")
	}
	writeFile(t, path, agents)
	commit(t, x.repo, "a reviewer that is not installed")
	x.c.expect(0, x.repo, "policy", "apply", "main")

	id := x.story(t, "unlaunchable reviewer", "")
	writeFile(t, filepath.Join(x.agentDir, "review-"+id), "approve")
	held := func(s *factory.State) bool {
		h := s.Items[id].Hold
		return h != nil && h.Obligation == factory.LaunchFailed
	}
	s, log := x.until(t, 8, held)
	if !strings.Contains(log, "cannot be launched") || !strings.Contains(log, "[exec: ") {
		t.Fatalf("serve does not say why the judge is unavailable:\n%s", log)
	}
	unavailable, holds := countOps(s, id, "approval", factory.OpUnavailable), countOps(s, id, "approval", factory.OpHold)
	for range 3 {
		log += x.serve(t)
	}
	s = snapshotOf(t, x.project)
	if n := countOps(s, id, "approval", factory.OpUnavailable); n != unavailable || unavailable == 0 {
		t.Fatalf("judge.unavailable recorded %d times, then %d after three sweeps\n%s", unavailable, n, log)
	}
	if n := countOps(s, id, "approval", factory.OpHold); n != 1 || holds != 1 {
		t.Fatalf("held %d times\n%s", n, log)
	}
	it := s.Items[id]
	reason := frame.HoldReason(it.Hold)
	if !held(s) || it.Station != "approval" || !strings.Contains(reason, "cannot be launched") || !strings.Contains(reason, "no such file or directory") ||
		!strings.Contains(it.Hold.Recovery, "satelle unpark") {
		t.Fatalf("hold: %+v (%s)", it.Hold, reason)
	}
	if status := x.c.expect(0, x.repo, "status"); !strings.Contains(status, "held") || !strings.Contains(status, factory.LaunchFailed) {
		t.Fatalf("status does not show the hold:\n%s", status)
	}
	if show := x.c.expect(0, x.repo, "show", id); !strings.Contains(show, "cannot be launched") || !strings.Contains(show, "no such file or directory") {
		t.Fatalf("show does not give the hold's reason:\n%s", show)
	}
	if n := len(reviewCalls(x, id)); n != 0 {
		t.Fatalf("a reviewer ran: %d", n)
	}

	// Installing the executable releases the hold; the review then runs.
	b, err = os.ReadFile(reviewer)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeLocked(agy, b, 0o755); err != nil {
		t.Fatal(err)
	}
	s, log = x.until(t, 4, func(s *factory.State) bool { return s.Items[id].Done })
	if countOps(s, id, "approval", factory.OpHoldReleased) != 1 || !strings.Contains(log, "released") {
		t.Fatalf("not released once:\n%s", log)
	}
}

func TestABusyJudgeWaitIsRecordedOnce(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.story(t, "busy judge", "")
	writeFile(t, filepath.Join(x.agentDir, "review-"+id), "busy")
	s, log := x.until(t, 8, atJudge(id))
	if !strings.Contains(log, "[busy: SATELLE-WAIT busy]") {
		t.Fatalf("serve does not say why the judge waits:\n%s", log)
	}
	unavailable, results, calls := countOps(s, id, "approval", factory.OpUnavailable), countOps(s, id, "approval", factory.OpGateResult), len(reviewCalls(x, id))
	for range 3 {
		log += x.serve(t)
	}
	s = snapshotOf(t, x.project)
	if n := len(reviewCalls(x, id)); n <= calls {
		t.Fatalf("the busy judge was not retried (%d launches, was %d)\n%s", n, calls, log)
	}
	if countOps(s, id, "approval", factory.OpUnavailable) != unavailable || countOps(s, id, "approval", factory.OpGateResult) != results ||
		s.Items[id].Hold != nil || s.Items[id].CheckWait == nil || s.Items[id].CheckWait.Cause != "busy" {
		t.Fatalf("the same wait was recorded again: unavailable %d->%d, results %d->%d, item %+v\n%s", unavailable,
			countOps(s, id, "approval", factory.OpUnavailable), results, countOps(s, id, "approval", factory.OpGateResult), s.Items[id], log)
	}
}
