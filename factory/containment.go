package factory

import (
	"errors"
	"fmt"
)

const (
	Containment   = "containment"
	OpContainment = "containment.hold"
)

func (f *Factory) HoldContained(id string, epoch uint64, evidence string) (bool, error) {
	held := false
	err := f.update(func(s *State) error {
		held = false
		it := s.Items[id]
		if it == nil || !active(it) || it.Hold != nil || s.Policy == nil {
			return errUnchanged
		}
		if it.Lease == nil || it.Lease.Epoch != epoch {
			return fmt.Errorf("%w: %s epoch %d is not the item's live lease", ErrFenced, id, epoch)
		}
		ev := mustJSON(map[string]any{"cause": Containment, "epoch": epoch, "tripwire": evidence})
		it.Lease = nil
		it.Git.pending("")
		s.recordEpoch("satelle", OpLapse, id, it.Station, epoch, mustJSON(map[string]any{"epoch": epoch, "cause": Containment}))
		role := s.Policy.Workflows[it.Workflow].Stations[it.Station].Role
		it.Hold = &Hold{Station: it.Station, Obligation: Containment, Evidence: ev, Role: role,
			Recovery: "a person inspects what the session wrote outside the factory boundary (satelle factory doctor --json names the boundary), undoes it, then satelle unpark " + id}
		s.record("satelle", OpHold, id, it.Station, ev)
		held = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return held, err
}
