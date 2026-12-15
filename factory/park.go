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
)

// Park holds an active item so that satelle serve (agents, checks, judges,
// trains) leaves it alone until a person unparks it. Only a person parks,
// and not under a live lease: the holder ends its session first.
func (f *Factory) Park(actor, id, why string) error {
	now := f.now().UnixMilli()
	return f.update(func(s *State) error {
		if err := s.person(actor, "park"); err != nil {
			return err
		}
		it := s.Items[id]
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

// Unpark releases a parked item, a not-built hold (once the build performs
// the station) or a held train item; a train resumes from its merge
// station with its rounds reset and rebuilds its candidate. Other holds
// have their own recovery. Only a person unparks.
func (f *Factory) Unpark(actor, id, why string) error {
	return f.update(func(s *State) error {
		if err := s.person(actor, "unpark"); err != nil {
			return err
		}
		it := s.Items[id]
		if it == nil || !active(it) || it.Hold == nil {
			return fmt.Errorf("%s is not a held, active item", id)
		}
		switch {
		case it.Train != nil:
			flow := s.Policy.Workflows[it.Workflow]
			for _, other := range s.Items {
				if other.ID != id && other.Train != nil && other.Workflow == it.Workflow && other.Member == it.Member &&
					active(other) && other.Hold == nil {
					return fmt.Errorf("%w: %s runs for member %s; unpark after it lands", ErrTrainLocked, other.ID, it.Member)
				}
			}
			if m := MergeStation(flow); m != "" && len(it.Train.Stories) > 0 {
				it.Station = m
			} else {
				it.Station = flow.Start
			}
			t := it.Train.clone()
			t.Revision, t.Base, t.Failed, t.Passed = "", "", "", nil
			it.Train = t
			it.Rejections = nil
		case it.Hold.Obligation == Parked, it.Hold.Obligation == NotBuilt:
		default:
			return fmt.Errorf("%s is held for %s, not parked; %s", id, it.Hold.Obligation, cmpOr(it.Hold.Recovery, "its own recovery releases it"))
		}
		it.Hold, it.CheckWait = nil, nil
		s.record(actor, OpUnpark, id, it.Station, mustJSON(map[string]string{"why": strings.TrimSpace(why)}))
		return nil
	})
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (s *State) person(actor, act string) error {
	p, ok := s.Authority[actor]
	if !ok || !p.Person {
		return fmt.Errorf("only a person may %s an item", act)
	}
	return nil
}

// DriverHold records that the driver cannot perform the item's station in
// this build (outputs that need satelle attach, a tree-less agent station,
// an action not built): one hold with the cause, instead of a wait the
// driver repeats forever. It reports whether it wrote.
func (f *Factory) DriverHold(id, station, cause string) (bool, error) {
	wrote := false
	now := f.now().UnixMilli()
	err := f.update(func(s *State) error {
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
