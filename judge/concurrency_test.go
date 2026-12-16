package judge

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// overlapLauncher records how many reviewer sessions run at once, in all
// and per agent. A session waits up to hold for a peer to start beside it,
// so sessions that may overlap do; reply gives each agent's output.
type overlapLauncher struct {
	hold  time.Duration
	reply func(agent string) ([]byte, int)
	delay map[string]time.Duration // extra time an agent's session takes

	mu        sync.Mutex
	running   int
	agents    map[string]int
	peak      int
	peakAgent map[string]int
	order     []string // agents in the order their sessions ended
}

func (l *overlapLauncher) Launch(ctx context.Context, s Session) ([]byte, int, error) {
	l.mu.Lock()
	if l.agents == nil {
		l.agents, l.peakAgent = map[string]int{}, map[string]int{}
	}
	l.running++
	l.agents[s.Agent]++
	l.peak = max(l.peak, l.running)
	l.peakAgent[s.Agent] = max(l.peakAgent[s.Agent], l.agents[s.Agent])
	l.mu.Unlock()
	for deadline := time.Now().Add(l.hold); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		l.mu.Lock()
		n := l.running
		l.mu.Unlock()
		if n >= 2 {
			break
		}
	}
	// Not a wait on a condition: it is the fake session's own running time
	// (with an agent's delay, up to 120ms), so sessions overlap as real ones do.
	time.Sleep(20*time.Millisecond + l.delay[s.Agent])
	l.mu.Lock()
	l.running--
	l.agents[s.Agent]--
	l.order = append(l.order, s.Agent)
	l.mu.Unlock()
	out, exit := []byte("APPROVED"), 0
	if l.reply != nil {
		out, exit = l.reply(s.Agent)
	}
	return out, exit, ctx.Err()
}

// twoGates is a suite over a fresh repository with a station of two review
// gates, cold-review (a judge) and approve (an approval), in that order,
// each with its roster.
func twoGates(t *testing.T, l Launcher, sessions *Sessions, agents map[string]kernel.Agent, maxReviewers int, rosters ...[]string) (*suite, []review) {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-qm", "base")
	rev := git("rev-parse", "HEAD")
	x := &suite{Runner: Runner{Launcher: l, Sessions: sessions}, p: &policy.Policy{}, state: &factory.State{}, control: dir,
		f: &factory.Factory{Dir: t.TempDir()}, item: &factory.Item{ID: "sto_1", Member: "self"}, reset: map[string]time.Time{}}
	x.p.Agents = agents
	x.p.Driver.MaxReviewers = maxReviewers
	var reviews []review
	for i, gate := range []struct{ name, kind string }{{"cold-review", "judge"}, {"approve", "approval"}} {
		reviews = append(reviews, review{def: kernel.Gate{Kind: gate.kind}, roster: rosters[i], timeout: time.Minute,
			result: factory.CheckResult{Gate: gate.name, Kind: gate.kind, Round: 1, Base: rev, Revision: rev, Policy: rev}})
	}
	return x, reviews
}

func gateOrder(reviews []review) []string {
	var out []string
	for _, r := range reviews {
		out = append(out, r.result.Gate+"="+r.result.Result)
	}
	return out
}

// AC4: with max_reviewers >= 2 and a roster that permits two sessions at
// once (two eligible agents, or one whose max_parallel is unset or >= 2;
// max_reviewers unset is the default, kernel.DefaultMaxReviewers = 2),
// the station's two review gates run their sessions concurrently, and the
// results keep the declared gate order even when the first gate's
// reviewer finishes last.
func TestStationReviewGatesRunConcurrently(t *testing.T) {
	for name, c := range map[string]struct {
		agents       map[string]kernel.Agent
		maxReviewers int
		rosters      [][]string
	}{
		"two agents": {map[string]kernel.Agent{"gemini": {Family: "G"}, "grok": {Family: "X"}}, 2,
			[][]string{{"gemini"}, {"grok"}}},
		"two agents, max_reviewers unset (default 2)": {map[string]kernel.Agent{"gemini": {Family: "G"}, "grok": {Family: "X"}}, 0,
			[][]string{{"gemini"}, {"grok"}}},
		"one agent, max_parallel unset": {map[string]kernel.Agent{"gemini": {Family: "G"}}, 2,
			[][]string{{"gemini"}, {"gemini"}}},
		"one agent, max_parallel 2": {map[string]kernel.Agent{"gemini": {Family: "G", MaxParallel: 2}}, 2,
			[][]string{{"gemini"}, {"gemini"}}},
	} {
		t.Run(name, func(t *testing.T) {
			l := &overlapLauncher{hold: 5 * time.Second, delay: map[string]time.Duration{}}
			if len(c.agents) == 2 {
				l.delay["gemini"] = 100 * time.Millisecond // the first gate's reviewer ends last
			}
			x, reviews := twoGates(t, l, &Sessions{}, c.agents, c.maxReviewers, c.rosters...)
			start := time.Now()
			if err := x.reviewAll(t.Context(), reviews, nil, 0, nil); err != nil {
				t.Fatal(err)
			}
			// Run one after the other, each session would wait out hold for a
			// peer (two holds in all) and the peak would be 1; the bound is
			// that, not a fixed figure a loaded host can miss.
			if l.peak != 2 || time.Since(start) >= 2*l.hold {
				t.Fatalf("AC4: the gates' sessions did not run concurrently (peak %d, %s)", l.peak, time.Since(start))
			}
			if got := strings.Join(gateOrder(reviews), " "); got != "cold-review=pass approve=pass" {
				t.Fatalf("AC4: results out of declared gate order: %s (sessions ended %v)", got, l.order)
			}
			if len(c.agents) == 2 && l.order[0] != "grok" {
				t.Fatalf("the approve gate's reviewer did not end first: %v", l.order)
			}
		})
	}
}

// AC5: one eligible agent with max_parallel = 1, or [driver]
// max_reviewers = 1, runs one reviewer session at a
// time across the station's gates.
func TestStationReviewGatesRespectReviewerLimits(t *testing.T) {
	for name, c := range map[string]struct {
		agents       map[string]kernel.Agent
		maxReviewers int
		rosters      [][]string
	}{
		"agent max_parallel 1": {map[string]kernel.Agent{"gemini": {Family: "G", MaxParallel: 1}}, 2,
			[][]string{{"gemini"}, {"gemini"}}},
		"max_reviewers 1": {map[string]kernel.Agent{"gemini": {Family: "G"}, "grok": {Family: "X"}}, 1,
			[][]string{{"gemini"}, {"grok"}}},
	} {
		t.Run(name, func(t *testing.T) {
			l := &overlapLauncher{hold: 300 * time.Millisecond}
			x, reviews := twoGates(t, l, &Sessions{}, c.agents, c.maxReviewers, c.rosters...)
			if err := x.reviewAll(t.Context(), reviews, nil, 0, nil); err != nil {
				t.Fatal(err)
			}
			if l.peak != 1 || len(l.order) != 2 {
				t.Fatalf("AC5: %d reviewer sessions ran at once (%v)", l.peak, l.order)
			}
			if got := strings.Join(gateOrder(reviews), " "); got != "cold-review=pass approve=pass" {
				t.Fatalf("AC5: %s", got)
			}
		})
	}
}

// AC6: concurrent gates where one reviewer reports quota with a reset
// (noted in the suite's shared reset times) while its sibling's session
// runs: no data race under -race, and the gates' results are the same
// and in declared order on every run.
func TestConcurrentGatesShareQuotaResetsSafely(t *testing.T) {
	reset := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	for range 5 {
		l := &overlapLauncher{hold: 200 * time.Millisecond, reply: func(agent string) ([]byte, int) {
			if agent == "limited" {
				return []byte("SATELLE-WAIT quota " + reset.Format(time.RFC3339)), 75
			}
			return []byte("APPROVED"), 0
		}}
		agents := map[string]kernel.Agent{"limited": {Family: "G"}, "steady": {Family: "X"}}
		x, reviews := twoGates(t, l, &Sessions{}, agents, 4, []string{"limited", "steady"}, []string{"limited", "steady"})
		if err := x.reviewAll(t.Context(), reviews, nil, 0, nil); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(gateOrder(reviews), " "); got != "cold-review=pass approve=pass" {
			t.Fatalf("AC6: %s", got)
		}
		if got := x.resetOf("limited"); !got.Equal(reset) {
			t.Fatalf("AC6: the quota reset was not shared: %s, want %s", got, reset)
		}
		for _, r := range reviews {
			last := r.result.Reviews[len(r.result.Reviews)-1]
			if last.Agent != "steady" || last.Result != "pass" {
				t.Fatalf("AC6: %s: %+v", r.result.Gate, r.result.Reviews)
			}
		}
	}
}

// AC5 and AC6: when the sibling gate waits in acquire for an agent held
// at max_parallel = 1 and that agent's session reports quota, the reset
// is noted before the place is released, so the woken sibling skips the
// exhausted agent for the next in its roster rather than launching a
// redundant session on it.
func TestWaitingSiblingSkipsAgentThatMetQuota(t *testing.T) {
	reset := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	for range 10 {
		l := &overlapLauncher{hold: 20 * time.Millisecond, reply: func(agent string) ([]byte, int) {
			if agent == "limited" {
				return []byte("SATELLE-WAIT quota " + reset.Format(time.RFC3339)), 75
			}
			return []byte("APPROVED"), 0
		}}
		agents := map[string]kernel.Agent{"limited": {Family: "G", MaxParallel: 1}, "steady": {Family: "X"}}
		var x *suite
		var unnoted []string // places limited gave back before its reset was noted
		sessions := &Sessions{released: func(agent string) {
			if agent == "limited" && !x.resetOf(agent).Equal(reset) {
				unnoted = append(unnoted, agent)
			}
		}}
		x, reviews := twoGates(t, l, sessions, agents, 4, []string{"limited", "steady"}, []string{"limited", "steady"})
		if err := x.reviewAll(t.Context(), reviews, nil, 0, nil); err != nil {
			t.Fatal(err)
		}
		if len(unnoted) > 0 {
			t.Fatal("AC6: limited's place was released before its quota reset was noted, so a waiting sibling could launch it again")
		}
		if l.peakAgent["limited"] != 1 {
			t.Fatalf("AC5: limited ran %d sessions at once under max_parallel 1", l.peakAgent["limited"])
		}
		launched := 0
		for _, a := range l.order {
			if a == "limited" {
				launched++
			}
		}
		if launched != 1 {
			t.Fatalf("AC6: limited launched %d sessions after meeting its quota (sessions %v)", launched, l.order)
		}
		if got := strings.Join(gateOrder(reviews), " "); got != "cold-review=pass approve=pass" {
			for _, r := range reviews {
				for _, a := range r.result.Reviews {
					out, _ := x.f.Blob(a.Output)
					t.Logf("%s: %s %s (%s): %q", r.result.Gate, a.Agent, a.Result, a.Cause, out)
				}
			}
			t.Fatalf("AC6: %s", got)
		}
		approve := reviews[1].result
		if _, ok := approve.Excluded["limited"]; !ok {
			t.Fatalf("AC6: the waiting gate did not skip limited for its reset: %+v", approve.Reviews)
		}
		for _, a := range approve.Reviews {
			if a.Agent == "limited" {
				t.Fatalf("AC6: the waiting gate ran limited: %+v", approve.Reviews)
			}
		}
	}
}

// AC2 and AC5: one Sessions shared by every run (as the driver shares
// one) bounds the reviewer sessions in all and per agent, whatever the
// runs; a waiting session gives up when its context ends.
func TestSessionsBoundReviewersAcrossRuns(t *testing.T) {
	var s Sessions
	var mu sync.Mutex
	running, peak, perAgent, peakAgent := 0, 0, map[string]int{}, 0
	var wg sync.WaitGroup
	for i := range 12 {
		agent := []string{"gemini", "grok", "codex"}[i%3]
		perAgentLimit := map[string]int{"gemini": 1}[agent]
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, err := s.Acquire(t.Context(), agent, 2, perAgentLimit)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			running++
			perAgent[agent]++
			peak = max(peak, running)
			if agent == "gemini" {
				peakAgent = max(peakAgent, perAgent[agent])
			}
			mu.Unlock()
			time.Sleep(10 * time.Millisecond)
			mu.Lock()
			running--
			perAgent[agent]--
			mu.Unlock()
			release()
			release() // a second release is a no-op
		}()
	}
	wg.Wait()
	if peak != 2 || peakAgent != 1 || s.Running() != 0 {
		t.Fatalf("AC2: peak %d (limit 2), gemini peak %d (max_parallel 1), still running %d", peak, peakAgent, s.Running())
	}
	release, err := s.Acquire(t.Context(), "grok", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := s.Acquire(ctx, "codex", 1, 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("AC2: a session over max_reviewers started: %v", err)
	}
}
