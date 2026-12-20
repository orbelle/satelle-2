package driver

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/policy"
)

func (d *Driver) applyPending(pol *policy.Policy) bool {
	f := d.primaryLedger()
	s, err := f.Snapshot()
	if err != nil {
		return false
	}
	p := s.Pending
	if p == nil {
		d.forgetStalls(0)
		return false
	}
	stall, stalled := d.stallOf(p.Seq)
	refusal, unread := d.probeHub(f)
	if refusal != nil {
		d.stall(p, pol, ApplyStall{Cause: refusal.Error(), Repair: hubUpgradeRepair(refusal), Hub: true})
		return false
	}
	if unread != nil && stalled && stall.Hub {
		d.logf("policy %s: the pending apply stays stalled: the hub's command set cannot be read: %v", short(p.Revision), unread)
		return false
	}
	if stalled && stall.Hub {
		d.unstall(p, "the hub accepts "+hub.OpApplyPending)
		stalled = false
	}
	if running := d.touchedRunsInFlight(s); len(running) != 0 {
		if !stalled {
			d.keepWaiting(p, pol, "the gate runs in flight of "+strings.Join(running, ", "))
		}
		return false
	}
	if unaware := s.HostsUnaware(slices.DeleteFunc(touchedGateHosts(pol, s), func(h string) bool { return h == d.host() }), d.Factory.Now().UnixMilli()); len(unaware) != 0 {
		if !stalled {
			d.keepWaiting(p, pol, "gate host "+strings.Join(unaware, ", ")+" to report the gate runs it has in flight")
		}
		return false
	}
	if running := s.HostRunsInFlight(d.Factory.Now().UnixMilli()); len(running) != 0 {
		if !stalled {
			d.keepWaiting(p, pol, "the gate runs in flight on gate hosts of "+strings.Join(running, ", "))
		}
		return false
	}
	if d.ApplySource == nil {
		d.logf("policy %s: the pending apply is clear, but this driver has no policy source to apply it with", short(p.Revision))
		d.keepWaiting(p, pol, "a policy source to apply it with")
		return false
	}
	missing := d.fetchPending(p)
	rep, err := f.ApplyPending(d.ApplySource(p.Revision))
	if errors.Is(err, factory.ErrNoPendingApply) {
		d.forgetStalls(0)
		return false
	}
	if errors.Is(err, hub.ErrHubUpgrade) {
		d.stall(p, pol, ApplyStall{Cause: err.Error(), Repair: hubUpgradeRepair(err), Hub: true})
		return false
	}
	if err != nil && (errors.Is(err, hub.ErrUnreachable) || hub.Busy(err)) {
		d.logf("policy %s: the pending apply keeps waiting: %v", short(p.Revision), err)
		if !stalled {
			d.keepWaiting(p, pol, err.Error())
		}
		return false
	}
	if err != nil && !errors.Is(err, factory.ErrPendingRefused) {
		d.stall(p, pol, ApplyStall{Cause: cmp.Or(missing, err.Error()), Repair: "remove that cause so the driver's next attempt, made once no gate run it changes is in flight, applies it; or an owner cancels it: satelle policy apply --cancel"})
		return false
	}
	d.forgetStalls(0)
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

func (d *Driver) fetchPending(p *factory.PendingApply) string {
	branch := cmp.Or(p.Branch, factory.DefaultBranch)
	if _, err := gitx.GitDir(d.Control); err != nil || gitx.HasCommit(d.Control, p.Revision) && slices.Contains(policy.MainTips(d.Control, branch), p.Revision) {
		return ""
	}
	if err := fetchRevision(d.Control, p.Revision); err != nil {
		missing := fmt.Sprintf("the revision %s, which the control checkout lacks and cannot fetch from %s", p.Revision, controlRemote)
		d.logf("policy %s: the pending apply needs %s: %v", short(p.Revision), missing, err)
		return missing
	}
	d.logf("policy %s: fetched the pending revision from %s", short(p.Revision), controlRemote)
	return ""
}

func (d *Driver) touchedRunsInFlight(s *factory.State) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for _, running := range []map[string]bool{d.checking, d.reviewing} {
		for id := range running {
			it := s.Items[id]
			if it == nil || s.PendingTouches(it) {
				out = append(out, id)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (d *Driver) checkingIDs() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Sorted(maps.Keys(d.checking))
}

func touchedGateHosts(pol *policy.Policy, s *factory.State) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(pol.Workflows)) {
		flow := pol.Workflows[name]
		for _, station := range slices.Sorted(maps.Keys(flow.Stations)) {
			if !s.Pending.Touches(name, station) {
				continue
			}
			if hosts, named := pol.Process.StationGateHosts(flow.Stations[station]); named {
				out = append(out, hosts...)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (d *Driver) keepWaiting(p *factory.PendingApply, pol *policy.Policy, on string) {
	f := d.primaryLedger()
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

func (d *Driver) pausedForApply(s *factory.State, it *factory.Item) bool {
	if !s.Pending.Touches(it.Workflow, it.Station) || d.applyStalled(s) {
		return false
	}
	d.wait(it, PausedCause(s.Pending, it.Station))
	return true
}

func PausedCause(p *factory.PendingApply, station string) string {
	return fmt.Sprintf("its gate run at %s is paused until the pending policy apply of %s, which changes it, is applied", station, short(p.Revision))
}

func cmpOrList(list []string, none string) string {
	if len(list) == 0 {
		return none
	}
	return strings.Join(list, ", ")
}

type ApplyStall struct {
	Cause    string
	Repair   string
	Hub      bool
	Unraised string
}

const hubProbeFresh = 30 * time.Second

type hubProbe struct {
	at      time.Time
	refusal error
}

type AskLedger interface {
	Ask(actor string, ask factory.AskFile) (factory.Result, error)
}

type HubAcceptance interface {
	HubAccepts(op string) error
}

func (d *Driver) probeHub(f Ledger) (refusal, unread error) {
	probe, ok := f.(HubAcceptance)
	if !ok {
		return nil, nil
	}
	err := probe.HubAccepts(hub.OpApplyPending)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hubProbe.at = d.Factory.Now()
	if err != nil && !errors.Is(err, hub.ErrHubUpgrade) {
		return nil, err
	}
	d.hubProbe.refusal = err
	return err, nil
}

func (d *Driver) hubRefusal() error {
	d.mu.Lock()
	last := d.hubProbe
	d.mu.Unlock()
	if last.at.IsZero() || d.Factory.Now().Sub(last.at) >= hubProbeFresh {
		d.probeHub(d.primaryLedger())
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.hubProbe.refusal
}

func hubUpgradeRepair(err error) string {
	needs := hub.Needs(hub.OpApplyPending)
	var u hub.UpgradeError
	if errors.As(err, &u) {
		needs = u.Needs
	}
	return fmt.Sprintf("upgrade the hub to a build that serves command set %d or later; the driver's next sweep then applies it, pausing the gate runs it changes, or an owner cancels it: satelle policy apply --cancel", needs)
}

func (d *Driver) stallOf(seq uint64) (ApplyStall, bool) {
	d.forgetStalls(seq)
	d.mu.Lock()
	defer d.mu.Unlock()
	st, ok := d.stalls[seq]
	return st, ok
}

func (d *Driver) applyStalled(s *factory.State) bool {
	p := s.Pending
	if p == nil {
		return false
	}
	d.mu.Lock()
	_, ok := d.stalls[p.Seq]
	d.mu.Unlock()
	if ok {
		return true
	}
	if id, onHub := s.ApplyStalledRequestOn(p.Seq); id != "" && !onHub {
		return true
	}
	return d.hubRefusal() != nil
}

func (d *Driver) pendingApplyWait(s *factory.State) string {
	p := s.Pending
	d.mu.Lock()
	st, stalled := d.stalls[p.Seq]
	d.mu.Unlock()
	if stalled {
		wait := fmt.Sprintf("its policy apply of %s cannot complete: %s; it waits until that clears (repair: %s)", short(p.Revision), st.Cause, st.Repair)
		if st.Unraised != "" {
			wait += fmt.Sprintf("; the andon request naming it could not be raised: %s", st.Unraised)
		}
		return wait
	}
	if refusal := d.hubRefusal(); refusal != nil {
		return fmt.Sprintf("its policy apply of %s cannot complete: %v; it waits until that clears (repair: %s)", short(p.Revision), refusal, hubUpgradeRepair(refusal))
	}
	if id, onHub := s.ApplyStalledRequestOn(p.Seq); id != "" && !onHub {
		return fmt.Sprintf("its policy apply of %s cannot complete, as andon %s names with its repair; it waits until that clears", short(p.Revision), id)
	}
	return fmt.Sprintf("its policy apply of %s is pending; the driver applies it once no gate run it changes is in flight", short(p.Revision))
}

func (d *Driver) forgetStalls(keep uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for seq := range d.stalls {
		if seq != keep {
			delete(d.stalls, seq)
		}
	}
}

func (d *Driver) stall(p *factory.PendingApply, pol *policy.Policy, st ApplyStall) {
	d.mu.Lock()
	was, known := d.stalls[p.Seq]
	if d.stalls == nil {
		d.stalls = map[uint64]ApplyStall{}
	}
	st.Unraised = was.Unraised
	d.stalls[p.Seq] = st
	d.mu.Unlock()
	if !known || was.Cause != st.Cause || was.Repair != st.Repair {
		d.logf("policy %s: the pending apply keeps waiting: %s; it cannot complete, so it pauses no gate run until that clears; repair: %s", short(p.Revision), st.Cause, st.Repair)
	}
	id, err := d.raiseApplyStalled(st)
	unraised := ""
	if err != nil {
		unraised = err.Error()
	}
	if unraised != st.Unraised {
		if err != nil {
			d.logf("policy %s: andon for the stalled apply could not be raised: %v", short(p.Revision), err)
		}
		d.mu.Lock()
		if cur, ok := d.stalls[p.Seq]; ok {
			cur.Unraised = unraised
			d.stalls[p.Seq] = cur
		}
		d.mu.Unlock()
	}
	if id != "" {
		d.logf("policy %s: andon %s names why the pending apply cannot complete and its repair", short(p.Revision), id)
	}
	d.keepWaiting(p, pol, st.Cause)
}

type ApplyStalledRaiser interface {
	RaiseApplyStalled(st factory.StalledApply) (string, bool, error)
}

func (d *Driver) raiseApplyStalled(st ApplyStall) (string, error) {
	f := d.primaryLedger()
	stalled := factory.StalledApply{Cause: st.Cause, Repair: st.Repair, Hub: st.Hub}
	s, err := f.Snapshot()
	if err != nil || s.Pending == nil || s.ApplyStallRaised(stalled) != "" {
		return "", err
	}
	if r, ok := f.(ApplyStalledRaiser); ok {
		id, wrote, err := r.RaiseApplyStalled(stalled)
		if !errors.Is(err, hub.ErrHubUpgrade) {
			if !wrote {
				id = ""
			}
			return id, err
		}
	}
	l, ok := f.(AskLedger)
	if !ok {
		return "", nil
	}
	ask, err := s.ApplyStalledAsk(stalled)
	if err != nil {
		return "", err
	}
	r, err := l.Ask(d.actor(), ask)
	return r.ID, err
}

func (d *Driver) unstall(p *factory.PendingApply, why string) {
	d.mu.Lock()
	delete(d.stalls, p.Seq)
	d.mu.Unlock()
	d.logf("policy %s: %s; the pending apply proceeds and pauses the gate runs it changes", short(p.Revision), why)
}
