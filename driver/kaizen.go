package driver

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/judge"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func (d *Driver) improve(ctx context.Context, s *factory.State, pol *policy.Policy) {
	k := pol.KaizenSettings()
	if k.Skill == "" {
		return
	}
	limit := pol.Driver.ReviewLimit()
	retry := cmp.Or(d.RetryWait, time.Minute)
	for _, id := range s.ImprovementsDue() {
		if d.halted(ctx) {
			return
		}
		d.mu.Lock()
		if d.improving == nil {
			d.improving, d.improveTried = map[string]bool{}, map[string]time.Time{}
		}
		busy := d.improving[id] || len(d.reviewing)+len(d.improving) >= limit || time.Since(d.improveTried[id]) < retry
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
			d.improveOne(ctx, s, pol, k, id)
			d.mu.Lock()
			delete(d.improving, id)
			d.improveTried[id] = time.Now()
			d.mu.Unlock()
		}()
	}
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
	out, err := d.primaryLedger().RecordImprovement(id, factory.ImprovementReport{Agent: agent, Family: family, Output: output, Reply: reply})
	if err != nil {
		d.logf("%s: improvement finding: %v", id, err)
		return
	}
	d.logf("%s: improvement finding by %s: %s %s %s", id, agent, out.Outcome, out.Story, out.Reason)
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
