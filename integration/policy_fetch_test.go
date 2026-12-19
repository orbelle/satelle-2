package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
)

type checkoutState struct{ branch, head, status string }

func checkoutOf(t *testing.T, dir string) checkoutState {
	t.Helper()
	return checkoutState{branch: gitx.Branch(dir), head: strings.TrimSpace(git(t, dir, "rev-parse", "HEAD")), status: git(t, dir, "status", "--porcelain", "--untracked-files=all")}
}

func appliedElsewhere(t *testing.T, j *joinedHub) string {
	t.Helper()
	j.x.setParallel(t, 1)
	rev := j.state(t).Policy.Revision
	if head := strings.TrimSpace(git(t, j.x.repo, "rev-parse", "HEAD")); rev != head {
		t.Fatalf("the hub applied %s, not the primary clone's HEAD %s", rev, head)
	}
	return rev
}

func TestAC1AC3AJoinedServeOnAnotherCloneLoadsAPolicyAppliedFromTheFirstWithoutAPull(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	m := j.machine(t, "machine-b")
	before := checkoutOf(t, m.dir)
	rev := appliedElsewhere(t, j)
	git(t, j.x.repo, "push", "-q", "origin", "main")
	if gitx.HasCommit(m.dir, rev) {
		t.Fatal("the second clone already holds the applied revision")
	}
	id := j.x.story(t, "after the apply", "work")

	m.sweep(t, t.Context())
	if !gitx.HasCommit(m.dir, rev) || !strings.Contains(m.log.String(), "policy: fetched the applied revision "+rev[:12]) {
		t.Fatalf("AC1: the first sweep did not fetch the applied revision %s\n%s", rev, m.log.String())
	}
	if strings.Contains(m.log.String(), "waiting for the applied revision") {
		t.Fatalf("AC1: the sweep waited after fetching\n%s", m.log.String())
	}
	if after := checkoutOf(t, m.dir); after != before {
		t.Fatalf("AC1: the checkout changed from %+v to %+v", before, after)
	}
	j.sweepUntil(t, m, id+" presented under the fetched policy", presentedAt(id, 1))
	if after := checkoutOf(t, m.dir); after != before {
		t.Fatalf("AC3: the checkout changed from %+v to %+v", before, after)
	}
	if n := strings.Count(m.log.String(), "policy: fetched the applied revision"); n != 1 {
		t.Fatalf("AC1: fetched %d times\n%s", n, m.log.String())
	}
}

func TestAC2AJoinedServeThatCannotFetchTheAppliedRevisionWaitsOnceStartsNothingAndRetries(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	m := j.machine(t, "machine-b")
	origin := filepath.Join(filepath.Dir(j.x.repo), "origin.git")
	rev := appliedElsewhere(t, j)
	id := j.x.story(t, "while the policy is out of reach", "work")
	away := origin + ".away"
	if err := os.Rename(origin, away); err != nil {
		t.Fatal(err)
	}

	m.d.RetryWait = time.Second
	m.sweep(t, t.Context())
	for range 2 {
		next := m.d.Next()
		if next.IsZero() || next.After(time.Now().Add(10*time.Second)) {
			t.Fatalf("AC2: serve schedules no retry of the fetch (next sweep at %v)\n%s", next, m.log.String())
		}
		time.Sleep(time.Until(next))
		m.sweep(t, t.Context())
	}
	log := m.log.String()
	if n := strings.Count(log, "waiting for the applied revision "+rev); n != 1 {
		t.Fatalf("AC2: %d waits naming %s, want one\n%s", n, rev, log)
	}
	if !strings.Contains(log, "cannot be fetched from origin: git fetch") || !strings.Contains(log, "origin.git") {
		t.Fatalf("AC2: the wait does not name the fetch error\n%s", log)
	}
	s := j.state(t)
	if claimsOf(s, id) != 0 || len(hubEvents(s, id, factory.OpLaunch)) != 0 || strings.Contains(log, "launched") {
		t.Fatalf("AC2: work started while the applied policy was out of reach\n%s", log)
	}

	if err := os.Rename(away, origin); err != nil {
		t.Fatal(err)
	}
	git(t, j.x.repo, "push", "-q", "origin", "main")
	j.sweepUntil(t, m, id+" presented once the revision is fetched", presentedAt(id, 1))
	if !strings.Contains(m.log.String(), "policy: fetched the applied revision "+rev[:12]) {
		t.Fatalf("AC2: a later sweep did not retry the fetch\n%s", m.log.String())
	}
}
