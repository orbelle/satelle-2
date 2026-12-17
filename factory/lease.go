package factory

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// Kernel leases (SPEC 7, 8): a claim on a placed item, fenced by its epoch,
// held for LeaseSeconds and renewed at a third of that. They reuse the v2
// lease record (Item.Lease), its epoch and fence; what is new is that the
// item is a policy-placed kernel item, the lease carries the harness session
// it is bound to, and the hub records the story branch: its base, the tip
// it last recorded (push) and the revision presented (done).

// LeaseSeconds is the kernel lease length (decision 7: 300s by default).
const LeaseSeconds = 300

// Operations of the lease and story-branch commands.
const (
	OpClaim    = "claim"
	OpRenew    = "renew"
	OpRelease  = "release"
	OpWorktree = "worktree"
	OpBind     = "lease.bind"
	OpPush     = "push"
	OpPushed   = "push.confirm"
	OpFault    = "fault"
	OpPresent  = "present"
	// OpTripwire is a tripwire hit recorded by an after-action hook (SPEC 9.4).
	OpTripwire = "tripwire"
	// OpSeal marks the ledger's snapshot as bound to the chain (SPEC 9.4).
	OpSeal = "store.seal"
)

// Errors a caller can tell apart.
var (
	ErrLeased       = errors.New("item is leased")
	ErrBoundSession = errors.New("lease is bound to another session")
	ErrFenced       = errors.New("missing, expired or stale lease")
)

// StoryGit is what the hub records of an item's story branch. Code never
// moves through the hub; it records revisions (SPEC 7).
type StoryGit struct {
	Branch string
	// Base is the commit on the member's main the branch started from.
	Base string `json:",omitempty"`
	// Pushed is the tip of the last push the hub confirmed: the next
	// push's --force-with-lease expectation.
	Pushed string `json:",omitempty"`
	// Pending is a push the hub accepted and whose git push is unconfirmed.
	Pending string `json:",omitempty"`
	Deliver string `json:",omitempty"`
	// Presented is the revision satelle done presented at a station, until
	// the gates of that station take it (stage 5).
	Presented *Presentation `json:",omitempty"`
	Origin    uint64        `json:",omitempty"`
}

// Presentation is a revision presented by satelle done: the revision, at
// which station, on which base and under which applied policy.
type Presentation struct {
	Station, Revision, Base, Policy string
	// By is the principal that presented and Epoch the lease it held.
	By    string
	Epoch uint64
	// Seq is the sequence of the present event.
	Seq uint64
}

// PresentedRevision is the revision a gate runner checks (SPEC 12.1): the
// revision satelle done presented for item id at its current station, with
// the base and policy recorded then. ok is false when the item is unknown,
// not a kernel item, or has nothing presented at the station it is at (a
// presentation made at another station does not count). The presentation
// stays until the gates of the station record their result and move the
// item on; while it stands the item cannot be claimed again.
func (s *State) PresentedRevision(id string) (Presentation, bool) {
	it := s.Items[id]
	if it == nil || it.Kind == "" || it.Git == nil || it.Git.Presented == nil || it.Git.Presented.Station != it.Station || !active(it) {
		return Presentation{}, false
	}
	return *it.Git.Presented, true
}

// Now is the factory's clock (the hub clock leases are read against).
func (f *Factory) Now() time.Time { return f.now() }

func (f *Factory) now() time.Time {
	if f.Clock != nil {
		return f.Clock()
	}
	return time.Now()
}

// Claim is a request for a kernel lease. Item names one item; with no item
// the eligible item least often dispatched is chosen, optionally only of
// Member and at Station. Interactive marks a lease for a person steering a
// session (satelle open), whose hooks renew it.
type Claim struct {
	Item, Member, Station string
	Interactive           bool
	// Selection, when set, is the driver's agent.selected evidence (JSON),
	// recorded in the claim's transaction just before the claim.
	Selection string
	// For names the agent principal a driver principal claims for: the
	// claimant must hold role driver, For must be able to claim the item
	// (its station's role), and the lease records For as its owner and the
	// claimant as its dispatcher (SPEC 22.5 decision 3).
	For string
}

// stationOf returns an item's current station in the applied policy.
func (s *State) stationOf(it *Item) (kernel.Station, bool) {
	flow, ok := s.Policy.Workflow(it.Workflow)
	if !ok {
		return kernel.Station{}, false
	}
	st, ok := flow.Stations[it.Station]
	return st, ok
}

// claimable explains why actor cannot take a lease on it now ("" when it can).
func (s *State) claimable(actor string, it *Item, interactive bool, now int64) string {
	host := s.origin.Host
	switch {
	case it == nil:
		return "no such item"
	case it.Kind == "":
		return fmt.Sprintf("%s is not a kernel item", it.ID)
	case it.Cancelled:
		return fmt.Sprintf("%s is cancelled", it.ID)
	case it.Done:
		return fmt.Sprintf("%s is done", it.ID)
	case it.Station == "":
		return fmt.Sprintf("%s is unplaced: no applied workflow carries it yet", it.ID)
	case it.Hold != nil:
		return fmt.Sprintf("%s is held at %s", it.ID, it.Hold.Station)
	case it.Lease != nil && it.Lease.Until > now:
		return fmt.Sprintf("%s is leased by %s (epoch %d) until %s", it.ID, it.Lease.Owner, it.Lease.Epoch,
			time.UnixMilli(it.Lease.Until).UTC().Format(time.RFC3339))
	case it.Run.Unresolved() && !it.Run.supersedable(host):
		// A launched session is confirmed stopped before anyone reuses its
		// tree, an operator's open as much as the driver's claim.
		return fmt.Sprintf("%s's session %s (epoch %d) is %s; its tree is reused once it is confirmed stopped", it.ID, it.Run.Session, it.Run.Epoch, it.Run.State)
	case it.supersededOn(host) != nil:
		r := it.supersededOn(host)
		return fmt.Sprintf("%s's session %s (epoch %d) on host %s was superseded by another host's claim and is %s; this host claims %s again once it confirms that session stopped", it.ID, r.Session, r.Epoch, r.Host(), r.State, it.ID)
	case it.Lease != nil && it.Lease.Dispatched:
		// A dispatched epoch is settled with exactly one lapse (Lapse) before
		// anything replaces it: its session may still run in the tree.
		return fmt.Sprintf("%s's dispatched lease (epoch %d) expired unsettled; the driver records its lapse before the item is claimed again", it.ID, it.Lease.Epoch)
	}
	if _, ok := s.PresentedRevision(it.ID); ok {
		return fmt.Sprintf("%s presented %s at %s and waits for its gates", it.ID, short(it.Git.Presented.Revision), it.Station)
	}
	st, ok := s.stationOf(it)
	switch {
	case !ok:
		return fmt.Sprintf("%s is at %s/%s, which the applied policy does not declare", it.ID, it.Workflow, it.Station)
	case st.Terminal || st.Next == "":
		return fmt.Sprintf("%s is at terminal station %s", it.ID, it.Station)
	case !st.Performed():
		// A station with no agent is the driver's (a role alone names who may
		// approve or answer there, not who works it).
		return fmt.Sprintf("station %s has no agent: the driver performs it", it.Station)
	}
	p, ok := s.Authority[actor]
	switch {
	case !ok:
		return fmt.Sprintf("principal %q is not declared", actor)
	case p.Person && !interactive:
		return "a person does not claim work; satelle open ITEM starts an interactive session under a lease"
	case p.Person && !slices.Contains(p.Roles, "operator"):
		return fmt.Sprintf("principal %q lacks role operator, which satelle open needs", actor)
	case !p.Person && interactive:
		return fmt.Sprintf("satelle open is an operator's act; agent %q claims through dispatch", actor)
	case !p.Person && st.Role != "" && !slices.Contains(p.Roles, st.Role):
		return fmt.Sprintf("principal %q lacks role %s, which station %s needs", actor, st.Role, it.Station)
	}
	return ""
}

// Claim takes a lease: under the store's exclusive lock it picks the item,
// increments its epoch and records the lease, so two claimants never hold
// the same item; the second sees it leased (SPEC 7).
func (f *Factory) Claim(actor string, c Claim) (*Item, error) {
	var out *Item
	err := f.update(func(s *State) error {
		out = nil                  // a stale-head retry starts over (transact)
		now := f.now().UnixMilli() // the hub clock, read under the lock (SPEC 7)
		if !s.Blank || s.Policy == nil {
			return errors.New("claims need a ledger created by satelle init with an applied policy")
		}
		owner, dispatcher := actor, ""
		if c.For != "" {
			if c.Interactive {
				return errors.New("an interactive lease is the operator's own; nobody claims one for another")
			}
			if err := s.dispatcher(actor); err != nil {
				return err
			}
			owner, dispatcher = c.For, actor
		}
		var it *Item
		if c.Item != "" {
			it = s.Items[c.Item]
			if why := s.claimable(owner, it, c.Interactive, now); why != "" {
				if it != nil && it.Lease != nil && it.Lease.Until > now {
					return fmt.Errorf("%w: %s", ErrLeased, why)
				}
				return errors.New(why)
			}
		} else {
			for _, id := range slices.Sorted(maps.Keys(s.Items)) {
				cand := s.Items[id]
				if c.Member != "" && cand.Member != c.Member || c.Station != "" && cand.Station != c.Station ||
					s.claimable(owner, cand, c.Interactive, now) != "" {
					continue
				}
				if it == nil || cand.Epoch < it.Epoch {
					it = cand
				}
			}
			if it == nil {
				return ErrIdle
			}
		}
		if c.Selection != "" {
			s.record("satelle", OpSelected, it.ID, it.Station, c.Selection)
		}
		it.CheckWait = nil // a driver wait (no agent yet) ends with the claim
		if r := it.Run; r.Unresolved() {
			s.recordEpoch("satelle", OpSuperseded, it.ID, it.Station, r.Epoch, mustJSON(map[string]any{
				"session": r.Session, "epoch": r.Epoch, "state": r.State, "host": r.Host(), "driver": r.Driver, "by": s.origin.Host}))
			it.Superseded = append(it.Superseded, *r)
			it.Run = nil
		}
		it.Epoch++
		it.Lease = &Lease{Owner: owner, Epoch: it.Epoch, Until: now + 1000*LeaseSeconds, Interactive: c.Interactive,
			Dispatched: c.Selection != "", Dispatcher: dispatcher}
		if dispatcher != "" {
			it.Lease.Host = s.origin.Host
		}
		if it.Git == nil {
			it.Git = &StoryGit{Branch: "story/" + it.ID}
		}
		it.Git.Pending, it.Git.Deliver = "", ""
		claim := map[string]any{
			"epoch": it.Epoch, "until": it.Lease.Until, "interactive": c.Interactive,
			"policy": s.Policy.Revision, "from": it.Git.Pushed, "base": it.Git.Base}
		if dispatcher != "" {
			claim["for"] = owner
			claim["dispatcher"], claim["host"] = dispatcher, it.Lease.Host
		}
		s.record(actor, OpClaim, it.ID, it.Station, mustJSON(claim))
		out = cloneItem(it)
		return nil
	})
	return out, err
}

// dispatcher refuses a claimant that may not claim for another principal:
// only an agent principal holding role driver dispatches (SPEC 22.5
// decision 3).
func (s *State) dispatcher(actor string) error {
	p, ok := s.Authority[actor]
	switch {
	case !ok:
		return fmt.Errorf("principal %q is not declared", actor)
	case p.Person:
		return errors.New("a person does not claim for another principal; the driver dispatches")
	case !slices.Contains(p.Roles, DriverRole):
		return fmt.Errorf("principal %q lacks role %s, which claiming for another principal needs", actor, DriverRole)
	}
	return nil
}

func cloneItem(it *Item) *Item {
	c := *it
	if it.Lease != nil {
		l := *it.Lease
		c.Lease = &l
	}
	if it.Git != nil {
		g := *it.Git
		if g.Presented != nil {
			p := *g.Presented
			g.Presented = &p
		}
		c.Git = &g
	}
	if it.Run != nil {
		r := *it.Run
		c.Run = &r
	}
	c.Superseded = slices.Clone(it.Superseded)
	c.Fields = maps.Clone(it.Fields)
	c.Train = it.Train.clone()
	return &c
}

// treeStation refuses Git writes at a station that declares no worktree: a
// non-writing station (a plan, a review) gets no writable story branch.
func (s *State) treeStation(it *Item) error {
	st, ok := s.stationOf(it)
	if !ok {
		return fmt.Errorf("%s is at %s/%s, which the applied policy does not declare", it.ID, it.Workflow, it.Station)
	}
	if !st.Worktree {
		return fmt.Errorf("station %s declares no worktree: its work does not write the tree, so it has no story branch to prepare, push or present", it.Station)
	}
	return nil
}

// held checks the caller's lease on a kernel item: the owner, the epoch and
// the expiry, against the hub's clock (the v2 fence).
func (s *State) held(actor, id string, epoch uint64, now int64) (*Item, error) {
	it := s.Items[id]
	if it == nil || it.Kind == "" {
		return nil, fmt.Errorf("no kernel item %s", id)
	}
	if epoch == 0 {
		return nil, fmt.Errorf("%w: %s needs the lease epoch", ErrFenced, id)
	}
	if err := fence(it, actor, epoch, now); err != nil {
		return nil, fmt.Errorf("%w: %s epoch %d: %v", ErrFenced, id, epoch, err)
	}
	return it, nil
}

func (s *State) heldOrDispatched(actor, id string, epoch uint64, now int64) (*Item, error) {
	if it := s.Items[id]; it != nil && it.Lease != nil && it.Lease.Dispatcher != "" && it.Lease.Dispatcher == actor {
		return s.held(it.Lease.Owner, id, epoch, now)
	}
	return s.held(actor, id, epoch, now)
}

func (s *State) Fenced(actor, id string, epoch uint64, now time.Time) error {
	_, err := s.heldOrDispatched(actor, id, epoch, now.UnixMilli())
	return err
}

// CheckCachedLease rejects a known fence or expiry without contacting the hub.
// Only a hub transaction can establish current authority to push or present.
func (s *State) CheckCachedLease(actor, id string, epoch uint64, now time.Time) error {
	_, err := s.held(actor, id, epoch, now.UnixMilli())
	return err
}

// CheckLease reports whether actor holds the live lease of epoch on id, by
// the hub's clock, without writing (a no-op push still proves its lease).
func (f *Factory) CheckLease(actor, id string, epoch uint64) (*Item, error) {
	var out *Item
	err := f.read(func(s *State) error {
		it, err := s.held(actor, id, epoch, f.now().UnixMilli())
		if err != nil {
			return err
		}
		out = cloneItem(it)
		return nil
	})
	return out, err
}

// Renew extends a live lease by LeaseSeconds; a fenced holder cannot.
func (f *Factory) Renew(actor, id string, epoch uint64) (*Item, error) {
	var out *Item
	err := f.update(func(s *State) error {
		out = nil                  // a stale-head retry starts over (transact)
		now := f.now().UnixMilli() // the hub clock, read under the lock (SPEC 7)
		it, err := s.heldOrDispatched(actor, id, epoch, now)
		if err != nil {
			return err
		}
		if it.Lease.Train {
			if err := s.trainDriver(actor); err != nil {
				return err // a revoked driver role ends the train lease's renewal
			}
		}
		it.Lease.Until = now + 1000*LeaseSeconds
		s.record(actor, OpRenew, it.ID, it.Station, fmt.Sprint(it.Epoch))
		out = cloneItem(it)
		return nil
	})
	return out, err
}

// RenewBound is the renewal an interactive session's hook makes once a third
// of the lease has passed (SPEC 7): only for an interactive lease, only from
// the session bound to it, recorded as Satelle's act for the holder.
func (f *Factory) RenewBound(id string, epoch uint64, session string) (*Item, error) {
	var out *Item
	err := f.update(func(s *State) error {
		out = nil                  // a stale-head retry starts over (transact)
		now := f.now().UnixMilli() // the hub clock, read under the lock (SPEC 7)
		it := s.Items[id]
		if it == nil || it.Lease == nil || it.Lease.Epoch != epoch || it.Lease.Until <= now {
			return fmt.Errorf("%w: %s epoch %d", ErrFenced, id, epoch)
		}
		if !it.Lease.Interactive || session == "" || it.Lease.Session != session {
			return fmt.Errorf("only the session bound to an interactive lease renews it from a hook")
		}
		it.Lease.Until = now + 1000*LeaseSeconds
		s.record("satelle", OpRenew, it.ID, it.Station, mustJSON(map[string]any{
			"epoch": epoch, "holder": it.Lease.Owner, "by": "hook"}))
		out = cloneItem(it)
		return nil
	})
	return out, err
}

// Release ends a lease early (the session ended without presenting).
func (f *Factory) Release(actor, id string, epoch uint64) error {
	return f.update(func(s *State) error {
		now := f.now().UnixMilli() // the hub clock, read under the lock (SPEC 7)
		it, err := s.heldOrDispatched(actor, id, epoch, now)
		if err != nil {
			return err
		}
		it.Lease = nil
		s.recordEpoch(actor, OpRelease, it.ID, it.Station, epoch, fmt.Sprint(epoch))
		return nil
	})
}

// RecordWorktree records that the holder prepared the item's worktree on its
// story branch, and the base the branch started from (kept from the first
// worktree: a later holder continues the same branch).
func (f *Factory) RecordWorktree(actor, id string, epoch uint64, branch, base string) error {
	return f.update(func(s *State) error {
		now := f.now().UnixMilli() // the hub clock, read under the lock (SPEC 7)
		it, err := s.heldOrDispatched(actor, id, epoch, now)
		if err != nil {
			return err
		}
		if err := s.treeStation(it); err != nil {
			return err
		}
		if want := "story/" + it.ID; branch != want {
			return fmt.Errorf("the story branch of %s is %s, not %s", it.ID, want, branch)
		}
		if it.Git.Base == "" {
			if !revisionShape.MatchString(base) {
				return fmt.Errorf("the worktree of %s has no base commit on its member's main (got %q)", it.ID, base)
			}
			it.Git.Base = base
		}
		s.record(actor, OpWorktree, it.ID, it.Station, mustJSON(map[string]string{
			"branch": branch, "base": it.Git.Base}))
		return nil
	})
}

// Bind records the harness session of the first hook event from the lease's
// worktree during the lease (SPEC 8.2). Binding again from the same session
// is a no-op; another session gets ErrBoundSession and the lease's session.
func (f *Factory) Bind(id string, epoch uint64, session string) (*Item, error) {
	if strings.TrimSpace(session) == "" {
		return nil, errors.New("binding needs a session")
	}
	var out *Item
	var bound bool
	err := f.update(func(s *State) error {
		out, bound = nil, false    // a stale-head retry starts over (transact)
		now := f.now().UnixMilli() // the hub clock, read under the lock (SPEC 7)
		it := s.Items[id]
		if it == nil || it.Lease == nil || it.Lease.Epoch != epoch || it.Lease.Until <= now {
			return fmt.Errorf("%w: %s epoch %d", ErrFenced, id, epoch)
		}
		out = cloneItem(it)
		switch it.Lease.Session {
		case session:
			bound = true
			return nil
		case "":
		default:
			return fmt.Errorf("%w %s", ErrBoundSession, it.Lease.Session)
		}
		it.Lease.Session = session
		// A recovering agent's next real launch is the test (SPEC 22.3
		// decision 5): its session binding proves it available again.
		s.recovered(strings.TrimPrefix(it.Lease.Owner, "agent:"), "performer", session, f.now(), it.ID, it.Station)
		s.record("satelle", OpBind, it.ID, it.Station, mustJSON(map[string]any{
			"epoch": epoch, "session": session, "holder": it.Lease.Owner}))
		out = cloneItem(it)
		return nil
	})
	if err == nil && bound {
		return out, nil // nothing was written
	}
	return out, err
}

// Push is the hub check of satelle push (appendix D): the epoch must be
// live and from must be the tip the hub last recorded ("" before the first
// push), else the push is refused; to is recorded as pending. The client
// then pushes with --force-with-lease and confirms (PushConfirmed) or
// reports the remote tip (PushDiverged).
func (f *Factory) Push(actor, id string, epoch uint64, from, to string) error {
	return f.push(actor, id, epoch, from, to, false)
}

func (f *Factory) PushForDriver(actor, id string, epoch uint64, from, to string) error {
	return f.push(actor, id, epoch, from, to, true)
}

func (f *Factory) push(actor, id string, epoch uint64, from, to string, driver bool) error {
	return f.update(func(s *State) error {
		now := f.now().UnixMilli() // the hub clock, read under the lock (SPEC 7)
		it, err := s.held(actor, id, epoch, now)
		if err != nil {
			return err
		}
		if err := s.treeStation(it); err != nil {
			return err
		}
		if !revisionShape.MatchString(to) {
			return fmt.Errorf("push needs a commit ID, got %q", to)
		}
		if from != it.Git.Pushed {
			return fmt.Errorf("push from %q, but the hub last recorded %s at %q", short(from), it.Git.Branch, short(it.Git.Pushed))
		}
		it.Git.Pending, it.Git.Deliver = to, ""
		evidence := map[string]any{"epoch": epoch, "branch": it.Git.Branch, "from": from, "to": to}
		if driver {
			it.Git.Deliver = to
			evidence["by"] = "driver"
		}
		s.record(actor, OpPush, it.ID, it.Station, mustJSON(evidence))
		return nil
	})
}

// PushConfirmed records that the pending push landed: to becomes the
// recorded tip. A fenced holder cannot confirm.
func (f *Factory) PushConfirmed(actor, id string, epoch uint64, to string) error {
	return f.update(func(s *State) error {
		now := f.now().UnixMilli() // the hub clock, read under the lock (SPEC 7)
		it, err := s.held(actor, id, epoch, now)
		if err != nil {
			return err
		}
		if it.Git.Pending != to || to == "" {
			return fmt.Errorf("no pending push of %s to confirm", short(to))
		}
		it.Git.Pushed, it.Git.Pending, it.Git.Deliver = to, "", ""
		if it.Revision != "" && it.Revision != to {
			it.Revision, it.ApprovedBy = "", ""
		}
		s.record(actor, OpPushed, it.ID, it.Station, mustJSON(map[string]any{
			"epoch": epoch, "branch": it.Git.Branch, "tip": to}))
		return nil
	})
}

// PushDiverged records that the push's lease failed: the remote branch is
// at remote, not at the recorded tip. That is a fault with cause diverged
// (SPEC 7); the unrecorded tip is kept as the orphan branch the client made.
// In observe mode the item is not held: the fault is recorded with the mode.
func (f *Factory) PushDiverged(actor, id string, epoch uint64, remote, orphan string) error {
	return f.update(func(s *State) error {
		now := f.now().UnixMilli() // the hub clock, read under the lock (SPEC 7)
		it, err := s.held(actor, id, epoch, now)
		if err != nil {
			return err
		}
		pending := it.Git.Pending
		it.Git.Pending, it.Git.Deliver = "", ""
		s.record(actor, OpFault, it.ID, it.Station, mustJSON(map[string]any{
			"cause": "diverged", "epoch": epoch, "branch": it.Git.Branch, "recorded": it.Git.Pushed,
			"remote": remote, "pushing": pending, "orphan": orphan, "mode": string(s.itemMode(it))}))
		return nil
	})
}

const (
	OpDelivered = "push.deliver"
	PushFailed  = "push-failed"
)

func (s *State) Undelivered(id string) (Presentation, bool) {
	p, ok := s.PresentedRevision(id)
	if !ok {
		return Presentation{}, false
	}
	g := s.Items[id].Git
	if p.Revision == g.Pushed || p.Revision != g.Pending || p.Revision != g.Deliver {
		return Presentation{}, false
	}
	return p, true
}

type PushDelivery struct {
	Revision string `json:"revision"`
	Error    string `json:"error,omitempty"`
}

func (f *Factory) RecordDelivery(id string, d PushDelivery) (bool, error) {
	wrote := false
	err := f.update(func(s *State) error {
		wrote = false
		p, ok := s.Undelivered(id)
		it := s.Items[id]
		if !ok || p.Revision != d.Revision || it.Hold != nil || it.Lease != nil || s.Policy == nil {
			return errUnchanged
		}
		if d.Error != "" {
			role := s.Policy.Workflows[it.Workflow].Stations[it.Station].Role
			it.Hold = &Hold{Station: it.Station, Obligation: PushFailed, Evidence: d.Error, Role: role,
				Recovery: "make the remote accept a plain push of " + short(d.Revision) + " to " + it.Git.Branch + " from the driver's host, then satelle unpark " + id}
			it.CheckWait = nil
			s.record("satelle", OpHold, id, it.Station, mustJSON(map[string]string{
				"cause": PushFailed, "why": d.Error, "revision": d.Revision, "branch": it.Git.Branch}))
			wrote = true
			return nil
		}
		from := it.Git.Pushed
		it.Git.Pushed, it.Git.Pending, it.Git.Deliver = d.Revision, "", ""
		if it.Revision != "" && it.Revision != d.Revision {
			it.Revision, it.ApprovedBy = "", ""
		}
		s.record("satelle", OpDelivered, id, it.Station, mustJSON(map[string]any{
			"branch": it.Git.Branch, "from": from, "tip": d.Revision, "presented": p.Seq}))
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return wrote, err
}

// itemMode is the effective mode of an item's station in the applied policy.
func (s *State) itemMode(it *Item) kernel.Mode {
	if s.Policy == nil {
		return kernel.Observe
	}
	flow, _ := s.Policy.Workflow(it.Workflow)
	return kernel.EffectiveMode(kernel.Mode(s.Policy.Mode), flow.Mode, flow.Stations[it.Station].Mode)
}

// Present is satelle done (SPEC 8.3): under a live lease, the revision must
// be the tip the hub recorded for the story branch (pushed and confirmed);
// it is recorded as presented at the current station with its base and the
// applied policy, the lease ends and the call returns at once. Gates are the
// driver's (stage 5), never the session's.
func (f *Factory) Present(actor, id string, epoch uint64, revision string) (Presentation, error) {
	var p Presentation
	err := f.update(func(s *State) error {
		p = Presentation{}         // a stale-head retry starts over (transact)
		now := f.now().UnixMilli() // the hub clock, read under the lock (SPEC 7)
		it, err := s.held(actor, id, epoch, now)
		if err != nil {
			return err
		}
		if err := s.treeStation(it); err != nil {
			return err
		}
		if st, _ := s.stationOf(it); len(st.Outputs) > 0 {
			// SPEC 6: a station's outputs are attached before it presents;
			// attachments are not built, so nothing here can present yet.
			return fmt.Errorf("station %s requires outputs %s before presenting, and attachments (satelle attach) are not built yet; the lease is kept", it.Station, strings.Join(st.Outputs, ", "))
		}
		if it.Git.Base == "" {
			return fmt.Errorf("%s has no recorded base, so a presentation of its tree cannot be checked; satelle open records it", it.ID)
		}
		deliver := revision != "" && revision != it.Git.Pushed && revision == it.Git.Pending && revision == it.Git.Deliver
		if !deliver && (it.Git.Pushed == "" || revision != it.Git.Pushed) {
			return fmt.Errorf("%s is not the recorded tip of %s (%q); satelle push first", short(revision), it.Git.Branch, short(it.Git.Pushed))
		}
		p = Presentation{Station: it.Station, Revision: revision, Base: it.Git.Base, Policy: s.Policy.Revision, By: actor, Epoch: epoch}
		s.recovered(strings.TrimPrefix(it.Lease.Owner, "agent:"), "performer", it.Lease.Session, f.now(), it.ID, it.Station)
		it.Lease = nil
		evidence := map[string]any{"epoch": epoch, "revision": revision, "base": p.Base, "policy": p.Policy, "branch": it.Git.Branch}
		if deliver {
			evidence["push"] = "driver"
		}
		s.recordEpoch(actor, OpPresent, it.ID, it.Station, epoch, mustJSON(evidence))
		p.Seq = s.Sequence
		it.Git.Presented = &p
		it.Git.Origin = p.Seq
		return nil
	})
	return p, err
}
