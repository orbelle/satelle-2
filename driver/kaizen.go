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
		if !busy {
			d.improving[id] = true
		}
		d.mu.Unlock()
		if busy {
			continue
		}
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			if pending != nil {
				// The review ran and its reply is kept: only the record is
				// retried, never the review.
				d.recordImprovement(id, pending, retry)
			} else {
				d.improveOne(ctx, s, pol, k, id, retry)
			}
			d.mu.Lock()
			delete(d.improving, id)
			d.improveTried[id] = time.Now()
			d.mu.Unlock()
		}()
	}
}

// improvementRecord is a finished review whose record the ledger has not
// taken yet. The driver keeps it, and retries the record with back-off, so a
// refused record never runs the review again.
type improvementRecord struct {
	report factory.ImprovementReport
	// fail is set once the ledger refused the finding for good: the story
	// then leaves the kaizen queue with an improvement failure instead.
	fail  *factory.ImprovementFailure
	tries int
	next  time.Time
}

// maxImprovementBackoff caps the wait between two attempts at one record.
const maxImprovementBackoff = 30 * time.Minute

func (d *Driver) recordImprovement(id string, rec *improvementRecord, retry time.Duration) {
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
	wait := min(retry<<min(rec.tries-1, 16), maxImprovementBackoff)
	rec.next = time.Now().Add(wait)
	d.improveRecords[id] = rec
	d.mu.Unlock()
	d.logf("%s: improvement record retried in %s (the review is not run again): %v", id, wait.Round(time.Second), err)
}

func (d *Driver) tryImprovementRecord(id string, rec *improvementRecord) error {
	l := d.primaryLedger()
	if rec.fail == nil {
		out, err := l.RecordImprovement(id, rec.report)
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
// timeout or a rate limit). A transport error or a busy hub is retried.
func refusedForGood(err error) bool {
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

func (d *Driver) improveOne(ctx context.Context, s *factory.State, pol *policy.Policy, k kernel.KaizenSettings, id string, retry time.Duration) {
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
	d.recordImprovement(id, &improvementRecord{report: factory.ImprovementReport{Agent: agent, Family: family, Output: output, Reply: reply}}, retry)
}

func (d *Driver) improveWait(id, cause, why string) {
	if wrote, err := d.primaryLedger().RecordImprovementWait(id, cause, why); err != nil {
		d.logf("%s: improvement review wait: %v", id, err)
	} else if wrote {
		d.logf("%s: improvement review waits: %s", id, why)
	}
}

func (d *Driver) improveFail(id string, in factory.ImprovementFailure) {
	if err := d.primaryLedger().RecordImprovementFailure(id, in); err != nil {
		d.logf("%s: improvement review failure: %v", id, err)
		return
	}
	d.logf("%s: improvement review failed (%s): %s", id, in.Cause, in.Reason)
}
