package driver

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/judge"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	remote "github.com/orbelle/satelle/v2/pool"
)

func (d *Driver) improve(ctx context.Context, s *factory.State, pol *policy.Policy) {
	k := pol.KaizenSettings()
	if k.Skill == "" {
		return
	}
	limit := pol.Driver.ReviewLimit()
	retry := cmp.Or(d.RetryWait, time.Minute)
	due := s.ImprovementsDue()
	d.mu.Lock()
	for id := range d.improveRecords {
		if !slices.Contains(due, id) && !d.improving[id] {
			delete(d.improveRecords, id) // settled elsewhere
		}
	}
	d.mu.Unlock()
	for _, id := range due {
		if d.halted(ctx) {
			return
		}
		d.mu.Lock()
		if d.improving == nil {
			d.improving, d.improveTried = map[string]bool{}, map[string]time.Time{}
		}
		pending := d.improveRecords[id]
		wait := time.Since(d.improveTried[id]) < retry
		if pending != nil {
			wait = time.Now().Before(pending.next)
		}
		busy := d.improving[id] || len(d.reviewing)+len(d.improving) >= limit || wait
		capped, note := false, ""
		if !busy && pending == nil {
			capped, note = d.improveCappedLocked(id)
		}
		if !busy && !capped {
			d.improving[id] = true
		}
		d.mu.Unlock()
		if note != "" {
			d.logf("%s", note)
		}
		if busy || capped {
			continue
		}
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			if pending != nil {
				// The review ran and its reply is kept: only the record is
				// retried, never the review.
				d.recordImprovement(id, pending)
			} else {
				d.improveOne(ctx, s, pol, k, id)
			}
			d.mu.Lock()
			delete(d.improving, id)
			d.improveTried[id] = time.Now()
			d.mu.Unlock()
		}()
	}
}

// improvementRecord is a review's record the ledger has not taken yet: a
// finding, a failure or a wait. The driver keeps it and retries the record
// with back-off, so a refused record never runs the review again.
type improvementRecord struct {
	report *factory.ImprovementReport
	wait   *improvementWait
	// fail is the failure to record, or the one a finding or a wait
	// becomes once the ledger refused it for good: the story then leaves
	// the kaizen queue.
	fail  *factory.ImprovementFailure
	tries int
	next  time.Time
}

type improvementWait struct{ cause, reason string }

// maxImprovementBackoff caps the wait between two attempts at one record.
const maxImprovementBackoff = 30 * time.Minute

// improvementsPerDay caps the review launches of one story in 24 hours on
// this host. The launch times are kept in the driver's runtime directory
// (kaizenLaunchesFile), so the cap holds across a restart.
const improvementsPerDay = 3

// kaizenLaunchesFile keeps this host's improvement review launch times per
// story for the last day. driver.json is rewritten whole at each start, so
// they are kept beside it.
func (d *Driver) kaizenLaunchesFile() string {
	return filepath.Join(d.runtime(), "kaizen-launches.json")
}

// improveRunsLocked loads the launch times once and drops those older than a
// day; d.mu is held.
func (d *Driver) improveRunsLocked(now time.Time) {
	if d.improveRuns == nil {
		d.improveRuns = map[string][]time.Time{}
		var saved map[string][]time.Time
		if data, err := os.ReadFile(d.kaizenLaunchesFile()); err == nil && json.Unmarshal(data, &saved) == nil {
			d.improveRuns = saved
		}
	}
	for id, runs := range d.improveRuns {
		runs = slices.DeleteFunc(runs, func(at time.Time) bool { return now.Sub(at) >= 24*time.Hour })
		if len(runs) == 0 {
			delete(d.improveRuns, id)
		} else {
			d.improveRuns[id] = runs
		}
	}
}

// launchImprovement records a review launch of id and keeps it on disk.
func (d *Driver) launchImprovement(id string) {
	now := time.Now()
	d.mu.Lock()
	d.improveRunsLocked(now)
	d.improveRuns[id] = append(d.improveRuns[id], now)
	err := writeJSON(d.kaizenLaunchesFile(), d.improveRuns)
	d.mu.Unlock()
	if err != nil {
		d.logf("%s: improvement review launch not kept: %v", id, err)
	}
}

func (d *Driver) improveRetry() time.Duration { return cmp.Or(d.RetryWait, time.Minute) }

// improveCappedLocked is whether id has had its review launches for the
// day, and a line to log when it first is; d.mu is held.
func (d *Driver) improveCappedLocked(id string) (bool, string) {
	d.improveRunsLocked(time.Now())
	n := len(d.improveRuns[id])
	capped := n >= improvementsPerDay
	if d.improveCapped == nil {
		d.improveCapped = map[string]bool{}
	}
	note := ""
	if capped && !d.improveCapped[id] {
		note = fmt.Sprintf("%s: improvement review waits a day: %d review launches in 24 hours (at most %d)", id, n, improvementsPerDay)
	}
	d.improveCapped[id] = capped
	return capped, note
}

func (d *Driver) recordImprovement(id string, rec *improvementRecord) {
	err := d.tryImprovementRecord(id, rec)
	d.mu.Lock()
	if d.improveRecords == nil {
		d.improveRecords = map[string]*improvementRecord{}
	}
	if err == nil {
		delete(d.improveRecords, id)
		d.mu.Unlock()
		return
	}
	rec.tries++
	wait := min(d.improveRetry()<<min(rec.tries-1, 16), maxImprovementBackoff)
	rec.next = time.Now().Add(wait)
	d.improveRecords[id] = rec
	d.mu.Unlock()
	d.logf("%s: improvement record retried in %s (the review is not run again): %v", id, wait.Round(time.Second), err)
}

func (d *Driver) tryImprovementRecord(id string, rec *improvementRecord) error {
	l := d.primaryLedger()
	switch {
	case rec.fail != nil:
	case rec.report != nil:
		out, err := l.RecordImprovement(id, *rec.report)
		switch {
		case err == nil:
			d.logf("%s: improvement finding by %s: %s %s %s", id, rec.report.Agent, out.Outcome, out.Story, out.Reason)
			return nil
		case errors.Is(err, factory.ErrNoImprovementDue):
			d.logf("%s: improvement finding not needed: %v", id, err)
			return nil
		case !refusedForGood(err):
			return fmt.Errorf("improvement finding: %w", err)
		}
		d.logf("%s: improvement finding refused: %v; recording an improvement failure", id, err)
		rec.fail = &factory.ImprovementFailure{Agent: rec.report.Agent, Family: rec.report.Family, Cause: "record",
			Reason: "the ledger refused the finding: " + err.Error(), Output: rec.report.Output}
	case rec.wait != nil:
		wrote, err := l.RecordImprovementWait(id, rec.wait.cause, rec.wait.reason)
		switch {
		case err == nil:
			if wrote {
				d.logf("%s: improvement review waits: %s", id, rec.wait.reason)
			}
			return nil
		case errors.Is(err, factory.ErrNoImprovementDue):
			return nil
		case !refusedForGood(err):
			return fmt.Errorf("improvement wait: %w", err)
		}
		d.logf("%s: improvement wait refused: %v; recording an improvement failure", id, err)
		rec.fail = &factory.ImprovementFailure{Cause: "record",
			Reason: fmt.Sprintf("the ledger refused the wait (%s: %s): %v", rec.wait.cause, rec.wait.reason, err)}
	default:
		return nil
	}
	err := l.RecordImprovementFailure(id, *rec.fail)
	switch {
	case err == nil:
		d.logf("%s: improvement review failed (%s): %s", id, rec.fail.Cause, rec.fail.Reason)
		return nil
	case errors.Is(err, factory.ErrNoImprovementDue):
		return nil
	}
	return fmt.Errorf("improvement failure: %w", err)
}

// refusedForGood is a refusal that retrying the same record will not change:
// a fenced lease or a request the authority rejects (4xx other than a
// timeout or a rate limit). A transport error, a busy hub or a fenced driver
// epoch is retried.
func refusedForGood(err error) bool {
	if factory.DriverFenced(err) {
		// The driver lease changed mid-review: the next lease holder's
		// record may be taken, so it is retried, not settled as a failure.
		return false
	}
	if errors.Is(err, factory.ErrFenced) {
		return true
	}
	var re remote.RemoteError
	if errors.As(err, &re) {
		return re.StatusCode >= 400 && re.StatusCode < 500 && re.StatusCode != 408 && re.StatusCode != 429
	}
	return false
}

func (d *Driver) improveAgent(s *factory.State, pol *policy.Policy, roster string) (string, string) {
	host, _ := os.Hostname()
	cooling := s.Cooling(host, d.Factory.Now())
	var why []string
	for _, name := range pol.Rosters[roster] {
		a, ok := pol.Agents[name]
		switch {
		case !ok:
			why = append(why, name+" is not declared")
		case !d.installed(a.Launch):
			why = append(why, name+" is not installed here")
		case cooling[name].Cause != "":
			why = append(why, fmt.Sprintf("%s cools until %s (%s)", name, cooling[name].Until, cooling[name].Cause))
		default:
			return name, ""
		}
	}
	if len(why) == 0 {
		why = append(why, "the roster names no agent")
	}
	return "", fmt.Sprintf("no agent of roster %s can review: %s", roster, strings.Join(why, "; "))
}

func (d *Driver) improveOne(ctx context.Context, s *factory.State, pol *policy.Policy, k kernel.KaizenSettings, id string) {
	agent, why := d.improveAgent(s, pol, k.Roster)
	if agent == "" {
		d.improveWait(id, "unavailable", why)
		return
	}
	skill, err := pol.Skill(d.Control, k.Skill)
	if err != nil {
		d.improveFail(id, factory.ImprovementFailure{Agent: agent, Cause: "skill", Reason: err.Error()})
		return
	}
	rec, err := s.ImprovementRecord(id)
	if err != nil {
		d.improveFail(id, factory.ImprovementFailure{Agent: agent, Cause: "record", Reason: err.Error()})
		return
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		d.improveFail(id, factory.ImprovementFailure{Agent: agent, Cause: "record", Reason: err.Error()})
		return
	}
	parent, err := os.MkdirTemp(filepath.Join(d.runtime()), "kaizen-")
	if err != nil {
		d.improveWait(id, "runtime", err.Error())
		return
	}
	defer os.RemoveAll(parent)
	dir := filepath.Join(parent, "review")
	if err := os.Mkdir(dir, 0o700); err != nil {
		d.improveWait(id, "runtime", err.Error())
		return
	}
	d.launchImprovement(id)
	d.logf("%s: improvement review by %s", id, agent)
	run := judge.Improvement{Policy: pol, Launcher: reviewLauncher{d: d, pol: pol}, Agent: agent, Story: id,
		Skill: skill, Record: data, Dir: dir, Timeout: factory.DefaultGateTimeout}.Run(ctx)
	if ctx.Err() != nil {
		return
	}
	output, _ := d.Factory.PutBlob(run.Output)
	family := pol.Agents[agent].Family
	if run.Cause != "" {
		reason := d.reason(output)
		if factory.Cools(run.Cause) || run.Cause == "timeout" {
			d.improveWait(id, run.Cause, fmt.Sprintf("%s: %s", agent, reason))
			return
		}
		d.improveFail(id, factory.ImprovementFailure{Agent: agent, Family: family, Cause: run.Cause, Reason: reason, Output: output})
		return
	}
	reply, err := factory.ParseImprovementReply(run.Output)
	if err != nil {
		d.improveFail(id, factory.ImprovementFailure{Agent: agent, Family: family, Cause: "reply", Reason: err.Error(), Output: output})
		return
	}
	d.recordImprovement(id, &improvementRecord{report: &factory.ImprovementReport{Agent: agent, Family: family, Output: output, Reply: reply}})
}

// improveWait and improveFail record through the kept-record path: a refused
// record is retried with back-off and never runs the review again.
func (d *Driver) improveWait(id, cause, why string) {
	d.recordImprovement(id, &improvementRecord{wait: &improvementWait{cause: cause, reason: why}})
}

func (d *Driver) improveFail(id string, in factory.ImprovementFailure) {
	d.recordImprovement(id, &improvementRecord{fail: &in})
}
