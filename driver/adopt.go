package driver

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/worktree"
)

// adoptLeft takes over the sessions an earlier driver process on this host
// left running when it stopped (satelle serve restarted for maintenance or
// an upgrade), so a restart never wastes a performer session nor lets its
// lease lapse. A candidate is an item with a live dispatched lease that no
// session of this driver supervises, whose last session (Item.Run) is of
// the lease's epoch, was recorded by a driver on this host, and whose
// driver process is gone. Its session is probed where it was launched, a
// child session by its agent (its process group's leader):
//
//   - live: adopted (take): its lease is renewed at once and from then on
//     by its recorded holder and epoch, it counts against max_parallel
//     (it is in d.own), and it is supervised until it presents with
//     satelle done or its agent exits, as if this driver had started it;
//   - absent: it died while no driver supervised it, so what it left
//     running is ended (reapSession), it is recorded stopped with those
//     processes named, its lease is settled at once (Lapse, cause ended)
//     instead of after the rest of its term, and the story is dispatched
//     again;
//   - unknown: left alone; it is never stopped or dispatched twice, and
//     its lease, once expired, is settled by the lapse and reconcile path.
//
// Another host's session, one whose driver still runs (or cannot be
// told), an interactive one and an expired lease are never adopted.
func (d *Driver) adoptLeft(ctx context.Context, s *factory.State, pol *policy.Policy, now int64) {
	me := d.id()
	for _, it := range items(s) {
		if ctx.Err() != nil {
			return
		}
		l, r := it.Lease, it.Run
		if l == nil || l.Interactive || l.Train || l.Until <= now || r == nil || r.Interactive || r.Epoch != l.Epoch ||
			r.Driver == "" || r.Driver == me || d.foreign(r.Driver) || d.supervising(it.ID) {
			continue
		}
		if d.starter(r.Driver) != absent {
			continue // its driver still runs (or cannot be told): the session is its
		}
		if !r.Unresolved() {
			// Confirmed stopped, yet its lease was never settled: its driver
			// stopped in between.
			d.settleGone(pol, it, "its session had stopped when the driver that supervised it stopped")
			continue
		}
		if r.State == factory.RunStopping {
			continue // its driver was stopping it; the expired lease is reconciled
		}
		switch d.leftState(ctx, r) {
		case live:
			d.take(ctx, s, pol, it)
		case absent:
			if d.endLeft(ctx, it) {
				d.settleGone(pol, it, "the session ended while no satelle serve supervised it")
			}
		}
	}
}

func (d *Driver) leftState(ctx context.Context, r *factory.Run) state {
	if r.Group != 0 {
		return leaderState(r.Group)
	}
	return d.probeRun(ctx, r)
}

func (d *Driver) endLeft(ctx context.Context, it *factory.Item) bool {
	r := it.Run
	if r.Group == 0 {
		d.setRun(it.ID, r.Epoch, factory.RunStopped, 0, "gone while no driver supervised it")
		return true
	}
	st, ended := reapSession(ctx, r.Group)
	if len(ended) > 0 {
		d.logf("%s: session %s left %d processes running; ended them: %s", it.ID, r.Session, len(ended), strings.Join(ended, ", "))
	}
	if st != absent {
		d.logf("%s: session %s's agent exited while no driver supervised it, and what it left running is %s after it was signalled", it.ID, r.Session, st)
		return false
	}
	d.endRun(it.ID, r.Epoch, "its agent exited while no driver supervised it", ended)
	return true
}

// settleGone settles at once the live lease of a session that is gone.
func (d *Driver) settleGone(pol *policy.Policy, it *factory.Item, why string) {
	d.abandoner(it.ID, it.Lease.Epoch, cmp.Or(pol.Driver.Redispatch, 1))(factory.LapseEnded, why, map[string]any{"session": absent.String(), "session_name": it.Run.Session})
}

// take adopts a live session left by a driver that is gone: the ledger
// names this driver as its supervisor, its lease is renewed at once and
// kept renewed under its holder and epoch, and it is supervised by its
// process group or its launcher's probe until it ends.
func (d *Driver) take(ctx context.Context, s *factory.State, pol *policy.Policy, it *factory.Item) {
	id, l, r := it.ID, it.Lease, it.Run
	epoch := l.Epoch
	why := fmt.Sprintf("adopted after satelle serve restarted: the driver that launched it (%s) is gone", r.Driver)
	if err := d.Factory.AdoptRun(id, epoch, d.id(), why); err != nil {
		d.logf("%s: adoption of session %s (epoch %d): %v", id, r.Session, epoch, err)
		return
	}
	proc := adoptedProcess(r)
	redispatch := cmp.Or(pol.Driver.Redispatch, 1)
	o := &owned{epoch: epoch, agent: launchedAgent(s, id, epoch, l.Owner), principal: l.Owner, session: r.Session,
		redispatch: redispatch, proc: proc}
	d.mu.Lock()
	if d.own == nil {
		d.own = map[string]*owned{}
	}
	d.own[id] = o
	d.mu.Unlock()
	how := fmt.Sprintf("process group %d", r.Group)
	if proc.detached() {
		how = fmt.Sprintf("launcher %s's probe", r.Launcher)
	}
	d.logf("%s: adopted session %s (epoch %d, agent %s) left running by %s; renewing its lease as %s and supervising it by its %s",
		id, r.Session, epoch, o.agent, r.Driver, l.Owner, how)
	k := d.keeping(ctx, l.Owner, id, epoch, true)
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		defer func() {
			k.stop()
			d.mu.Lock()
			if d.own[id] == o {
				delete(d.own, id)
			}
			d.mu.Unlock()
		}()
		d.supervise(ctx, proc, k, worktree.Lease{Item: id, Epoch: epoch}, r.Session, d.abandoner(id, epoch, redispatch))
	}()
}

// launchedAgent is the agent the session of epoch was launched for (its
// session.launch evidence); else the lease holder's name.
func launchedAgent(s *factory.State, id string, epoch uint64, holder string) string {
	events := s.ItemEvents(id)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Subject != id || e.Operation != factory.OpLaunch || e.Epoch != epoch {
			continue
		}
		var rec launched
		if json.Unmarshal([]byte(e.Evidence), &rec) == nil && rec.Agent != "" {
			return rec.Agent
		}
		break
	}
	return strings.TrimPrefix(holder, "agent:")
}
