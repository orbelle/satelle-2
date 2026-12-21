package integration

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/pool"
)

// refusingLedger refuses a story's improvement records with the errors
// queued for it, one per call, then passes them to the ledger.
type refusingLedger struct {
	driver.Ledger
	mu                 sync.Mutex
	findings, failures map[string][]error
}

func (l *refusingLedger) next(queue map[string][]error, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(queue[id]) == 0 {
		return nil
	}
	err := queue[id][0]
	queue[id] = queue[id][1:]
	return err
}

func (l *refusingLedger) RecordImprovement(id string, rep factory.ImprovementReport) (factory.ImprovementOutcome, error) {
	if err := l.next(l.findings, id); err != nil {
		return factory.ImprovementOutcome{}, err
	}
	return l.Ledger.RecordImprovement(id, rep)
}

func (l *refusingLedger) RecordImprovementFailure(id string, in factory.ImprovementFailure) error {
	if err := l.next(l.failures, id); err != nil {
		return err
	}
	return l.Ledger.RecordImprovementFailure(id, in)
}

func kaizenRuns(t *testing.T, x *driverFixture, id string) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(x.agentDir, "kaizen-runs-"+id))
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), "run\n")
}

// A review whose record the ledger refuses runs its agent once: the driver
// keeps the reply and retries only the record, with back-off. A refusal
// that will not change (the hub's 409 on a stale lease) settles the story
// with an improvement failure, so it leaves the kaizen queue (hotfix: 789
// reviews in 90 minutes, each refused and run again a minute later).
func TestARefusedImprovementRecordNeverRunsTheReviewAgain(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.setKaizen(t)
	a := x.story(t, "record refused for a while", "")
	b := x.story(t, "record refused for good", "")
	for _, id := range []string{a, b} {
		writeFile(t, filepath.Join(x.agentDir, "review-"+id), "approve")
	}
	p := x.inProcess(t, nil)
	p.d.Judge = nil
	p.d.RetryWait = 100 * time.Millisecond
	busy := pool.RemoteError{StatusCode: 503, Message: "the hub is busy"}
	stale := func(id string) error {
		return pool.RemoteError{StatusCode: 409, Message: "missing, expired or stale lease: " + id + " is at epoch 1, not 0"}
	}
	refusals := &refusingLedger{Ledger: p.d.Factory, findings: map[string][]error{a: {busy, busy}}, failures: map[string][]error{b: {stale(b)}}}
	for range 50 {
		refusals.findings[b] = append(refusals.findings[b], stale(b))
	}
	p.d.Factory = refusals
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); p.d.Wait() }()
	settled := func(s *factory.State) bool {
		return strings.Join(improvementEvents(s, a), " ") == "improvement.due improvement.finding" &&
			strings.Join(improvementEvents(s, b), " ") == "improvement.due improvement.failed"
	}
	s := p.sweepUntil(t, ctx, "both reviews recorded", 120*time.Second, settled)
	// More sweeps, past every back-off: nothing runs again.
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if err := p.d.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{a, b} {
		if n := kaizenRuns(t, x, id); n != 1 {
			t.Fatalf("%s: the review ran %d times, not once\n%s", id, n, p.log.String())
		}
	}
	if !settled(s) {
		t.Fatalf("records %v %v", improvementEvents(s, a), improvementEvents(s, b))
	}
	var failed factory.Event
	for _, e := range s.Events {
		if e.Subject == b && e.Operation == factory.OpImprovementFailed {
			failed = e
		}
	}
	if !strings.Contains(failed.Evidence, `"cause":"record"`) || !strings.Contains(failed.Evidence, "is at epoch 1, not 0") {
		t.Fatalf("the failure does not name the refusal: %s", failed.Evidence)
	}
	if log := p.log.String(); !strings.Contains(log, a+": improvement record retried in") || !strings.Contains(log, "the review is not run again") {
		t.Fatalf("the retries are not logged:\n%s", log)
	}
}
