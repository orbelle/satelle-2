package driver

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/policy"
)

func (d *Driver) applyPending(pol *policy.Policy) bool {
	f := d.Factory
	s, err := f.Snapshot()
	if err != nil || s.Pending == nil {
		return false
	}
	p := s.Pending
	blockers := s.ApplyBlockers()
	if len(blockers) != 0 || d.reviews() != 0 || d.checksRunning() != 0 {
		d.keepWaiting(p, pol, cmpOrList(blockers, "the driver's gate runs and reviews"))
		return false
	}
	if d.ApplySource == nil {
		d.logf("policy %s: the pending apply is clear, but this driver has no policy source to apply it with", short(p.Revision))
		d.keepWaiting(p, pol, "a policy source to apply it with")
		return false
	}
	rep, err := f.ApplyPending(d.ApplySource(p.Revision))
	if errors.Is(err, factory.ErrNoPendingApply) {
		return false
	}
	if err != nil && !errors.Is(err, factory.ErrPendingRefused) {
		d.logf("policy %s: the pending apply keeps waiting: %v", short(p.Revision), err)
		d.keepWaiting(p, pol, err.Error())
		return false
	}
	if err != nil {
		why := "refused: " + err.Error()
		if errors.Is(err, factory.ErrPolicyUnchanged) {
			why = "already applied"
		}
		if derr := f.DropPendingApply(p.Seq, why); derr != nil {
			d.logf("policy %s: the pending apply was refused (%v) and could not be dropped: %v", short(p.Revision), err, derr)
		} else {
			d.logf("policy %s: the pending apply was dropped, %s; gate runs resume", short(p.Revision), why)
		}
		return false
	}
	via := ""
	if rep.Via != "" {
		via = " via " + rep.Via
	}
	d.logf("applied policy %s (previous: %s)%s after waiting %s for %s; gate runs resume",
		short(rep.Revision), short(rep.Previous), via, time.Duration(rep.WaitedMS)*time.Millisecond, cmpOrList(p.Waits, "nothing"))
	if d.Applied != nil {
		d.Applied(rep)
	}
	return true
}

func (d *Driver) checksRunning() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.checking)
}

func (d *Driver) keepWaiting(p *factory.PendingApply, pol *policy.Policy, on string) {
	f := d.Factory
	limit := pol.Driver.ApplyLimit()
	wrote, err := f.RecordApplyOverdue(p.Seq, limit, on)
	if err != nil {
		d.logf("policy %s: pending apply andon: %v", short(p.Revision), err)
		return
	}
	if wrote {
		d.logf("policy %s: andon: the pending apply has waited %s, past its limit of %s, for %s; it keeps waiting (an owner may cancel it: satelle policy apply --cancel)",
			short(p.Revision), p.Waited(f.Now()), limit, on)
	}
}

func (d *Driver) pausedForApply(s *factory.State, blockers []string, it *factory.Item) bool {
	if s.Pending == nil || slices.Contains(blockers, it.ID) {
		return false
	}
	d.wait(it, PausedCause(s.Pending))
	return true
}

func PausedCause(p *factory.PendingApply) string {
	return fmt.Sprintf("new gate runs are paused until the pending policy apply of %s is applied", short(p.Revision))
}

func cmpOrList(list []string, none string) string {
	if len(list) == 0 {
		return none
	}
	return strings.Join(list, ", ")
}
