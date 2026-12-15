package integration

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/judge"
)

// AC2, AC3, AC1, AC6: a review station (scope builtin check plus a judge)
// never takes the host check slot. With gate.lock held elsewhere the scope
// check runs without queueing and the judge proceeds under its own review
// slot; with every review slot of [driver] max_reviewers held, the review
// queues while the host check slot stays free.
func TestReviewRunLeavesHostCheckSlot(t *testing.T) {
	x := reviewRepoProject(t, true, nil, func(project string) {
		path := filepath.Join(project, "satelle.toml")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, string(data)+"\n[driver]\nmax_reviewers = 1\n")
	})
	x.present(t, "slots", true)
	t.Setenv("REPLY", "APPROVED")
	prev := gate.QueueWait
	gate.QueueWait = 300 * time.Millisecond
	t.Cleanup(func() { gate.QueueWait = prev })

	// AC3: the single declared review slot is busy, so the review queues;
	// checks on the host check slot are not obstructed meanwhile.
	review, err := gate.AcquireReviewWithin(t.Context(), 1, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	host, err := gate.AcquireWithin(t.Context(), 100*time.Millisecond)
	if err != nil {
		t.Fatalf("AC3: host check slot obstructed by a held review slot: %v", err)
	}
	host.Close()
	out, err := judge.Run(t.Context(), x.f, x.repo, x.id)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Gates) != 2 || out.Result != "wait" || out.Gates[1].Cause != "queue" || out.Gates[0].Result != "pass" || out.Gates[0].QueuedMS != 0 {
		t.Fatalf("AC3: review over max_reviewers = 1: %+v", out)
	}
	review.Close()

	// AC2: another holder keeps gate.lock; the review neither acquires nor
	// waits on it, and the scope builtin check records no queue delay (AC1, AC6).
	host, err = gate.AcquireWithin(t.Context(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	out, err = judge.Run(t.Context(), x.f, x.repo, x.id)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Gates) != 2 || out.Result != "pass" || out.Gates[0].Gate != "scope" || out.Gates[0].QueuedMS != 0 ||
		out.Gates[1].Result != "pass" || out.Gates[1].QueuedMS >= gate.QueueWait.Milliseconds() {
		t.Fatalf("AC2: review under a held host check slot: %+v", out)
	}
}
