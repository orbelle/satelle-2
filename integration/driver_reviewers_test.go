package integration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

// Reviewer concurrency apart from performer max_parallel: through the
// fixture's real Git, policy, fake agent and fake reviewer, driven by an
// in-process driver with the built-in judge runner.

// setReviewers declares [driver] max_reviewers = n beside max_parallel
// (before any story is in flight).
func (x *driverFixture) setReviewers(t *testing.T, n int) {
	t.Helper()
	path := filepath.Join(x.project, "satelle.toml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, strings.Replace(string(b), "[driver]\n", fmt.Sprintf("[driver]\nmax_reviewers = %d\n", n), 1))
	commit(t, x.repo, "reviewer limit")
	x.c.expect(0, x.repo, "policy", "apply", "main")
}

// toApproval drives the stories to the approval station with the stand-in
// judge (it only waits), so no review runs yet, then lets each story's
// reviewer hold until release-<item> exists.
func (x *driverFixture) toApproval(t *testing.T, ids ...string) {
	t.Helper()
	p := x.inProcess(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	p.sweepUntil(t, ctx, "the stories at approval", 90*time.Second, func(s *factory.State) bool {
		for _, id := range ids {
			if !atJudge(id)(s) {
				return false
			}
		}
		return true
	})
	cancel()
	p.d.Wait()
	for _, id := range ids {
		writeFile(t, filepath.Join(x.agentDir, "review-"+id), "hold")
	}
}

func (x *driverFixture) release(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		writeFile(t, filepath.Join(x.agentDir, "release-"+id), "")
	}
}

func launched(s *factory.State, id string) bool {
	for _, e := range s.Events {
		if e.Operation == factory.OpLaunch && e.Subject == id {
			return true
		}
	}
	return false
}

// reviewGates is the order the approval station's review gates' verdicts
// were recorded in for id (the stand-in judge's earlier wait is not one).
func reviewGates(t *testing.T, s *factory.State, id string) []string {
	t.Helper()
	var out []string
	for _, r := range evidenceOf[factory.CheckResult](t, s, factory.OpGateResult, id) {
		if (r.Gate == "review" || r.Gate == "approve") && r.Result != "wait" {
			out = append(out, r.Gate)
		}
	}
	return out
}

// AC1: with max_parallel = 2 and two stories reviewing, two stories ready
// at code are dispatched at once: reviewers take no performer slot, with
// max_reviewers declared and with its default (2). AC2/AC4 (through the
// driver): with max_reviewers = 2 two reviewer sessions run at once across
// the reviews (a station's gates run concurrently, one roster agent
// without max_parallel), never more, and the results are recorded in the
// station's declared gate order.
func TestReviewersTakeNoPerformerSlot(t *testing.T) {
	t.Parallel()
	for _, reviewers := range []int{2, 0} {
		t.Run(map[int]string{2: "declared", 0: "default"}[reviewers], func(t *testing.T) {
			x := driverRepo(t, false)
			if reviewers > 0 {
				x.setReviewers(t, reviewers)
			}
			a := x.story(t, "first in review", "")
			b := x.story(t, "second in review", "")
			x.toApproval(t, a, b)

			p := x.inProcess(t, nil)
			p.d.Judge = nil
			p.d.RetryWait = 100 * time.Millisecond
			ctx, cancel := context.WithCancel(context.Background())
			defer func() { x.release(t, a, b); cancel(); p.d.Wait() }()
			reviewing := func(id string) bool { return strings.Contains(p.log.String(), id+": reviewing at approval") }
			want := []string{a, b}
			p.sweepUntil(t, ctx, "the reviews", 30*time.Second, func(*factory.State) bool {
				for _, id := range want {
					if !reviewing(id) {
						return false
					}
				}
				return true
			})
			c := x.story(t, "first at code", "hang")
			d := x.story(t, "second at code", "hang")
			p.sweepUntil(t, ctx, "both code stories dispatched beside the reviews", 30*time.Second, func(s *factory.State) bool {
				return launched(s, c) && launched(s, d)
			})
			for _, id := range []string{c, d} {
				pid := filepath.Join(x.agentDir, "pid-"+id+"-1")
				waitFor(t, "the session of "+id, p.log.String, func() bool { return exists(pid) })
				killAll(t, pid)
			}
			if log := p.log.String(); strings.Contains(log, "reviewed at approval") {
				t.Fatalf("a review ended before the code stories were dispatched\n%s", log)
			}
			// AC2/AC4: two reviewer sessions run at once across both
			// reviews, and no more: max_reviewers bounds sessions too.
			calls := func() int { return len(reviewCalls(x, a)) + len(reviewCalls(x, b)) }
			waitFor(t, "the review sessions", p.log.String, func() bool { return calls() == 2*2 })
			// A fixed window, not a poll: the assertion is that no THIRD
			// session starts, which no condition can signal.
			time.Sleep(300 * time.Millisecond)
			if n := calls(); n != 2*2 {
				t.Fatalf("%d reviewer sessions ran at once, want 2\n%s", n/2, p.log.String())
			}

			x.release(t, a, b)
			s := p.sweepUntil(t, ctx, "both reviews to pass", 60*time.Second, func(s *factory.State) bool {
				return s.Items[a].Done && s.Items[b].Done
			})
			for _, id := range []string{a, b} {
				if got := reviewGates(t, s, id); !slices.Equal(got, []string{"review", "approve"}) {
					t.Fatalf("%s: gates recorded as %v\n%s", id, got, p.log.String())
				}
			}
		})
	}
}

// AC2: with max_reviewers = 1 (and max_parallel = 1), one review runs at a
// time across the driver: the second story at a review station waits, its
// gates' sessions one at a time, and neither review takes the performer
// slot (a story at code is dispatched beside them).
func TestMaxReviewersBoundsReviewsAcrossTheDriver(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.setParallel(t, 1)
	x.setReviewers(t, 1)
	a := x.story(t, "first in review", "")
	b := x.story(t, "second in review", "")
	x.toApproval(t, a, b)

	p := x.inProcess(t, nil)
	p.d.Judge = nil
	p.d.RetryWait = 100 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { x.release(t, a, b); cancel(); p.d.Wait() }()
	reviewing := func(id string) bool { return strings.Contains(p.log.String(), id+": reviewing at approval") }
	p.sweepUntil(t, ctx, "the first review", 30*time.Second, func(*factory.State) bool { return reviewing(a) })
	c := x.story(t, "at code", "hang")
	p.sweepUntil(t, ctx, "the code story dispatched beside the review", 30*time.Second, func(s *factory.State) bool { return launched(s, c) })
	pid := filepath.Join(x.agentDir, "pid-"+c+"-1")
	waitFor(t, "the session of "+c, p.log.String, func() bool { return exists(pid) })
	killAll(t, pid)
	waitFor(t, "the first review session", p.log.String, func() bool { return len(reviewCalls(x, a)) == 2 })
	for range 5 {
		if err := p.d.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		// A fixed window, not a poll: the assertion is that b's review does
		// NOT start over five sweeps, which no condition can signal.
		time.Sleep(100 * time.Millisecond)
	}
	if reviewing(b) || len(reviewCalls(x, a)) != 2 {
		t.Fatalf("more than one reviewer session ran at once (%v)\n%s", reviewCalls(x, a), p.log.String())
	}

	x.release(t, a, b)
	s := p.sweepUntil(t, ctx, "both reviews to pass", 60*time.Second, func(s *factory.State) bool {
		return s.Items[a].Done && s.Items[b].Done
	})
	log := p.log.String()
	if first, second := strings.Index(log, a+": reviewed at approval"), strings.Index(log, b+": reviewing at approval"); first < 0 || second < first {
		t.Fatalf("the second review started before the first ended\n%s", log)
	}
	for _, id := range []string{a, b} {
		if got := reviewGates(t, s, id); !slices.Equal(got, []string{"review", "approve"}) {
			t.Fatalf("%s: gates recorded as %v\n%s", id, got, log)
		}
	}
}

// AC2 (sto_b1a7c304): an in-process driver takes its review slots in its
// test's own slot directory (Driver.SlotDir), not the process's, so the
// parallel tests' in-process drivers never queue on one another's reviews.
// With the process scope's only review slot held for the whole run, the
// driver's review (max_reviewers = 1) still starts and passes: in the
// process scope it would wait out gate.QueueWait (a minute) and record a
// queue wait, never launching the reviewer.
func TestAnInProcessDriverReviewsInItsOwnSlots(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	x.setReviewers(t, 1)
	a := x.story(t, "reviewed beside a held process slot", "")
	x.toApproval(t, a)

	held, err := gate.AcquireReviewWithin(t.Context(), 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	p := x.inProcess(t, nil)
	p.d.Judge = nil
	p.d.RetryWait = 100 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer func() { x.release(t, a); cancel(); p.d.Wait() }()
	p.sweepUntil(t, ctx, "the review session", 30*time.Second, func(*factory.State) bool { return len(reviewCalls(x, a)) >= 1 })
	x.release(t, a)
	p.sweepUntil(t, ctx, "the review to pass", 60*time.Second, func(s *factory.State) bool { return s.Items[a].Done })
}

// AC3: satelle validate fails on a negative [driver] max_reviewers and
// names driver.max_reviewers.
func TestValidateRefusesANegativeMaxReviewers(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo := testutil.TempDir(t)
	git(t, repo, "init", "-q")
	c.expect(0, repo, "init")
	path := filepath.Join(repo, ".satelle", "satelle.toml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if strings.Contains(text, "[driver]\n") {
		text = strings.Replace(text, "[driver]\n", "[driver]\nmax_reviewers = -1\n", 1)
	} else {
		text += "\n[driver]\nmax_reviewers = -1\n"
	}
	writeFile(t, path, text)
	if out := c.expect(2, repo, "validate"); !strings.Contains(out, "driver.max_reviewers") {
		t.Fatalf("validate did not name driver.max_reviewers:\n%s", out)
	}
}
