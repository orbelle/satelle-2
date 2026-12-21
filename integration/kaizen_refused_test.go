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
	mu                        sync.Mutex
	findings, failures, waits map[string][]error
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

func (l *refusingLedger) RecordImprovementWait(id, cause, reason string) (bool, error) {
	if err := l.next(l.waits, id); err != nil {
		return false, err
	}
	return l.Ledger.RecordImprovementWait(id, cause, reason)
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
	c := x.story(t, "unparsed reply, failure refused", "")
	w := x.story(t, "quota wait refused for good", "")
	e := x.story(t, "driver lease changed mid-review", "")
	for _, id := range []string{a, b, c, w, e} {
		writeFile(t, filepath.Join(x.agentDir, "review-"+id), "approve")
	}
	writeFile(t, filepath.Join(x.agentDir, "kaizen-"+c), "garbage")
	writeFile(t, filepath.Join(x.agentDir, "kaizen-"+w), "quota")
	p := x.inProcess(t, nil)
	p.d.Judge = nil
	p.d.RetryWait = 100 * time.Millisecond
	busy := pool.RemoteError{StatusCode: 503, Message: "the hub is busy"}
	stale := func(id string) error {
		return pool.RemoteError{StatusCode: 409, Message: "missing, expired or stale lease: " + id + " is at epoch 1, not 0"}
	}
	// F3: the driver lease changed mid-review; the next record is taken.
	moved := pool.RemoteError{StatusCode: 409, Message: "missing, expired or stale lease (driver epoch fenced): the driver lease is at epoch 3, held by driver on host b, not at epoch 2"}
	refusals := &refusingLedger{Ledger: p.d.Factory, findings: map[string][]error{a: {busy, busy}, e: {moved, moved}},
		failures: map[string][]error{b: {stale(b)}, c: {stale(c), busy}}, waits: map[string][]error{}}
	for range 50 {
		refusals.findings[b] = append(refusals.findings[b], stale(b))
		refusals.waits[w] = append(refusals.waits[w], stale(w))
	}
	p.d.Factory = refusals
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); p.d.Wait() }()
	settled := func(s *factory.State) bool {
		return strings.Join(improvementEvents(s, a), " ") == "improvement.due improvement.finding" &&
			strings.Join(improvementEvents(s, e), " ") == "improvement.due improvement.finding" &&
			strings.Join(improvementEvents(s, b), " ") == "improvement.due improvement.failed" &&
			strings.Join(improvementEvents(s, c), " ") == "improvement.due improvement.failed" &&
			strings.Join(improvementEvents(s, w), " ") == "improvement.due improvement.failed"
	}
	s := p.sweepUntil(t, ctx, "both reviews recorded", 120*time.Second, settled)
	// More sweeps, past every back-off: nothing runs again.
	// Not a poll: sweeping for a whole second is the window in which a
	// fourth review would run were the daily cap not held.
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if err := p.d.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{a, b, c, w, e} {
		if n := kaizenRuns(t, x, id); n != 1 {
			t.Fatalf("%s: the review ran %d times, not once\n%s", id, n, p.log.String())
		}
	}
	if !settled(s) {
		t.Fatalf("records %v %v %v %v", improvementEvents(s, a), improvementEvents(s, b), improvementEvents(s, c), improvementEvents(s, w))
	}
	for id, want := range map[string]string{c: `"cause":"reply"`, w: "the ledger refused the wait (quota"} {
		for _, e := range s.Events {
			if e.Subject == id && e.Operation == factory.OpImprovementFailed && !strings.Contains(e.Evidence, want) {
				t.Fatalf("%s: the failure does not carry %s: %s", id, want, e.Evidence)
			}
		}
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

// K5, F2: a review that keeps waiting (the agent's quota) is launched at
// most three times a day. The launches are counted, not the ledger's waits
// (the same quota wait is written once), and kept on disk, so a restarted
// driver does not launch it again.
func TestAStoryIsReviewedAtMostThreeTimesADay(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.setKaizen(t)
	q := x.story(t, "review out of quota", "")
	writeFile(t, filepath.Join(x.agentDir, "review-"+q), "approve")
	writeFile(t, filepath.Join(x.agentDir, "kaizen-"+q), "quota")
	p := x.inProcess(t, nil)
	p.d.Judge = nil
	p.d.RetryWait = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { cancel(); p.d.Wait() }()
	p.sweepUntil(t, ctx, "the daily cap", 120*time.Second, func(*factory.State) bool {
		return strings.Contains(p.log.String(), q+": improvement review waits a day")
	})
	// Not a poll: sweeping for a whole second is the window in which a
	// fourth review would run were the daily cap not held.
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if err := p.d.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	p.d.Wait()
	if n := kaizenRuns(t, x, q); n != 3 {
		t.Fatalf("the review ran %d times in a day, not 3\n%s", n, p.log.String())
	}
	s, err := p.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if got := improvementEvents(s, q); len(got) < 2 || got[0] != "improvement.due" || got[1] != "improvement.wait" {
		t.Fatalf("improvement events %v", got)
	}
	if strings.Count(p.log.String(), q+": improvement review waits a day") != 1 {
		t.Fatalf("the cap is logged more than once:\n%s", p.log.String())
	}
	if got := improvementEvents(s, q); strings.Count(strings.Join(got, " "), "improvement.wait") != 1 {
		t.Fatalf("the quota wait is not written once: %v", got)
	}
	restarted := x.inProcess(t, nil)
	restarted.d.Judge = nil
	restarted.d.RetryWait = 50 * time.Millisecond
	defer restarted.d.Wait()
	// Not a poll: sweeping for a whole second after the restart is the
	// window in which the cap, were it not kept on disk, would let it run.
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if err := restarted.d.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
	}
	restarted.d.Wait()
	if n := kaizenRuns(t, x, q); n != 3 {
		t.Fatalf("a restarted driver launched the capped review again: %d launches\n%s", n, restarted.log.String())
	}
	if !strings.Contains(restarted.log.String(), q+": improvement review waits a day") {
		t.Fatalf("the restarted driver does not hold the cap:\n%s", restarted.log.String())
	}
}
