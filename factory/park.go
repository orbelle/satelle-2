package factory

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Parking (x01 D9) and the driver's not-built hold (x01 D2).
const (
	OpPark          = "park"
	OpUnpark        = "unpark"
	OpDriverEnabled = "driver.enabled"
	// Parked is the obligation of a hold a person placed so serve leaves
	// the item alone; NotBuilt is a station this build cannot perform.
	Parked   = "parked"
	NotBuilt = "not-built"
	// LaunchFailed is a reviewer launch that cannot exec for a reason a
	// retry will not change (argument list too long, executable not
	// found); OpHoldReleased records the driver releasing such a hold once
	// what it depended on changed.
	LaunchFailed   = "launch"
	OpHoldReleased = "hold.released"
)

func (f *Factory) Park(actor, id, why string) error {
	now := f.now().UnixMilli()
	return f.update(func(s *State) error {
		if err := s.orchestrates(actor, "park", "", true); err != nil {
			return err
		}
		it := s.Items[id]
		if it.InInbox() && it.Hold == nil {
			s.parkInbox(actor, it, strings.TrimSpace(why))
			return nil
		}
		switch {
		case it == nil || !active(it):
			return fmt.Errorf("%s is not an active item", id)
		case it.Hold != nil:
			return fmt.Errorf("%s is already held at %s (%s)", id, it.Hold.Station, it.Hold.Obligation)
		case it.Lease != nil && it.Lease.Until > now:
			return fmt.Errorf("%s is leased by %s until its session ends; park it after", id, it.Lease.Owner)
		case it.Lease != nil && it.Lease.Dispatched:
			return fmt.Errorf("%s's dispatched lease (epoch %d) expired unsettled; the driver records its lapse first, park it after", id, it.Lease.Epoch)
		}
		s.parkItem(actor, it, strings.TrimSpace(why))
		return nil
	})
}

func (s *State) parkItem(actor string, it *Item, why string) {
	if why == "" {
		why = "parked by " + actor
	}
	// Callers park only items whose lease, if any, expired: a held item has
	// no lease (validateState), so the expired one goes with the hold.
	it.Lease = nil
	it.Hold = &Hold{Station: it.Station, Obligation: Parked, Evidence: why, Recovery: "satelle unpark " + it.ID}
	it.CheckWait = nil
	s.record(actor, OpPark, it.ID, it.Station, mustJSON(map[string]string{"why": why}))
}

func (f *Factory) Unpark(actor, id, why string) error {
	_, err := f.UnparkItem(actor, id, why)
	return err
}

func (f *Factory) UnparkItem(actor, id, why string) (Result, error) {
	var r Result
	err := f.update(func(s *State) error {
		r = Result{}
		if err := s.orchestrates(actor, "unpark", id, true); err != nil {
			return err
		}
		it := s.Items[id]
		if it.ParkedInInbox() {
			_, err := s.unparkInbox(actor, it, strings.TrimSpace(why))
			r = Result{ID: id, Item: it}
			return err
		}
		if it == nil || !active(it) || it.Hold == nil {
			return fmt.Errorf("%s is not a held, active item", id)
		}
		switch {
		case it.Train != nil:
			flow := s.Policy.Workflows[it.Workflow]
			if main := it.Train.Untraceable; main != "" {
				s.recordLanding(it.Member, main, false)
				t := it.Train.clone()
				t.Untraceable = ""
				it.Train = t
			}
			for _, other := range s.Items {
				if other.ID != id && other.Train != nil && other.Workflow == it.Workflow && other.Member == it.Member &&
					active(other) && other.Hold == nil {
					return fmt.Errorf("%w: %s runs for member %s; unpark after it lands", ErrTrainLocked, other.ID, it.Member)
				}
			}
			switch m := MergeStation(flow); {
			case it.Train.Landed != "":
				// Landed: its stories are done. It stays at its post-land
				// station, which runs its command again; nothing is rebuilt.
				it.Rejections = nil
			case m != "" && len(it.Train.Stories) > 0:
				it.Station = m
			default:
				it.Station = flow.Start
			}
			if it.Train.Landed == "" {
				t := it.Train.clone()
				t.Revision, t.Base, t.Failed, t.Passed = "", "", "", nil
				t.endIsolation()
				it.Train = t
				it.Rejections = nil
			}
		case unparks(it.Hold.Obligation):
		default:
			return fmt.Errorf("%s is held for %s, not parked; %s", id, it.Hold.Obligation, cmpOr(HoldRecovery(it), "its own recovery releases it"))
		}
		it.Hold, it.CheckWait = nil, nil
		s.record(actor, OpUnpark, id, it.Station, mustJSON(map[string]string{"why": strings.TrimSpace(why)}))
		return nil
	})
	return r, err
}

func unparks(obligation string) bool {
	switch obligation {
	case Parked, NotBuilt, LaunchFailed, Infrastructure, Containment:
		return true
	}
	return false
}

func ReleaseCommand(it *Item) string {
	switch {
	case it == nil || it.Hold == nil:
		return ""
	case it.HeldInInbox():
		return "satelle resume " + it.ID + " --why REASON"
	case it.Train != nil, unparks(it.Hold.Obligation):
		return "satelle unpark " + it.ID + " --why REASON"
	case ResumeCause(it) != "":
		return "satelle resume " + it.ID + " --why REASON"
	}
	return ""
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// DriverHold records that the driver cannot perform the item's station in
// this build (outputs that need satelle attach, a tree-less agent station,
// an action not built): one hold with the cause, instead of a wait the
// driver repeats forever. It reports whether it wrote.
func (f *Factory) DriverHold(id, station, cause string) (bool, error) {
	wrote := false
	now := f.now().UnixMilli()
	err := f.update(func(s *State) error {
		wrote = false // a stale-head retry starts over (transact)
		it := s.Items[id]
		if it == nil || !active(it) || it.Station != station || it.Hold != nil || s.Policy == nil {
			return errUnchanged
		}
		if it.Lease != nil && it.Lease.Until > now {
			return fmt.Errorf("%s is leased by %s (epoch %d); the driver holds it only once the lease ends", id, it.Lease.Owner, it.Lease.Epoch)
		}
		if it.Lease != nil && it.Lease.Dispatched {
			return errUnchanged // its lapse is recorded first
		}
		role := s.Policy.Workflows[it.Workflow].Stations[station].Role
		it.Hold = &Hold{Station: station, Obligation: NotBuilt, Evidence: cause, Role: role,
			Recovery: "change the workflow through a process item, or satelle unpark " + id + " once the build performs the station"}
		it.CheckWait, it.Lease = nil, nil // an expired lease ends with the hold
		s.record("satelle", OpHold, id, station, mustJSON(map[string]string{"cause": NotBuilt, "why": cause}))
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return wrote, err
}

// LaunchHold records once that a station's sessions cannot be launched
// for a reason retrying will not change (judge.PermanentLaunch): a hold
// with the reason, instead of a wait the driver retries every sweep. detail
// (the failed agents, what the hold depends on) joins the evidence. The
// driver releases it (ReleaseLaunchHold) when what it depends on changes;
// a person may satelle unpark it. It reports whether it wrote.
func (f *Factory) LaunchHold(id, station, why string, detail map[string]any) (bool, error) {
	wrote := false
	err := f.update(func(s *State) error {
		wrote = false // a stale-head retry starts over (transact)
		it := s.Items[id]
		if it == nil || !active(it) || it.Station != station || it.Hold != nil || it.Lease != nil || s.Policy == nil {
			return errUnchanged
		}
		s.launchHold(it, station, why, detail)
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return wrote, err
}

func (s *State) launchHold(it *Item, station, why string, detail map[string]any) {
	evidence := map[string]any{}
	for k, v := range detail {
		evidence[k] = v
	}
	evidence["cause"], evidence["why"] = LaunchFailed, why
	role := s.Policy.Workflows[it.Workflow].Stations[station].Role
	it.Hold = &Hold{Station: station, Obligation: LaunchFailed, Evidence: mustJSON(evidence), Role: role,
		Recovery: "fix the launch (install the agent's executable, or change its launch through a process item); serve resumes " + it.ID +
			" when the applied policy, the satelle binary or the agent's executable changes, or a person runs satelle unpark " + it.ID}
	it.CheckWait = nil
	s.record("satelle", OpHold, it.ID, station, it.Hold.Evidence)
}

// ReleaseLaunchHold releases a launch hold (LaunchHold) the driver found
// no longer current, recording why; the station is worked again.
func (f *Factory) ReleaseLaunchHold(id, why string) (bool, error) {
	wrote := false
	err := f.update(func(s *State) error {
		wrote = false // a stale-head retry starts over (transact)
		it := s.Items[id]
		if it == nil || !active(it) || it.Hold == nil || it.Hold.Obligation != LaunchFailed {
			return errUnchanged
		}
		station := it.Hold.Station
		it.Hold, it.CheckWait = nil, nil
		s.record("satelle", OpHoldReleased, id, station, mustJSON(map[string]string{"cause": LaunchFailed, "why": why}))
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return wrote, err
}

// driverOps are the operations only a driver records: a ledger holding
// any of them has been driven before.
var driverOps = []string{OpDriverEnabled, OpDriverWait, OpLaunch, OpRunState, OpTrainOpen, OpRebase}

// EnableDriver records, once per ledger, that satelle serve drives it. On a
// ledger no driver has worked yet, every active, unleased, unheld item
// already placed is parked (satelle unpark lets serve work it) unless adopt
// is set; a ledger a driver already worked is adopted as it is. It returns
// the items it parked.
func (f *Factory) EnableDriver(adopt bool) ([]string, error) {
	var parked []string
	now := f.now().UnixMilli()
	err := f.update(func(s *State) error {
		parked = nil // a stale-head retry starts over (transact)
		for _, e := range s.Events {
			if slices.Contains(driverOps, e.Operation) {
				return errUnchanged
			}
		}
		if !adopt {
			for _, id := range sortedItemIDs(s) {
				it := s.Items[id]
				if !active(it) || it.Hold != nil || it.Train != nil || it.Lease != nil && (it.Lease.Until > now || it.Lease.Dispatched) {
					continue
				}
				s.parkItem("satelle", it, "placed before satelle serve was first enabled; satelle unpark "+id+" lets serve work it")
				parked = append(parked, id)
			}
		}
		s.record("satelle", OpDriverEnabled, "", "", mustJSON(map[string]any{"adopted": adopt, "parked": parked}))
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return parked, err
}

func sortedItemIDs(s *State) []string {
	ids := make([]string, 0, len(s.Items))
	for id := range s.Items {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
