package factory

import (
	"errors"
	"fmt"
	"strings"
)

// Closing a story whose work landed outside the factory, and cancelling one
// (x02 B7): a person's acts on the live ledger, each with its reason.
const (
	OpStoryClose  = "story.close"
	OpStoryCancel = "story.cancel"
)

// CloseStory records a parked or waiting story (or one not yet placed) as
// done at revision, a commit that already reached its member's main outside
// the factory. The caller resolves revision to its full commit ID and checks
// it is an ancestor of the member's main; the ledger records why. Only a
// person with role owner closes, never under a live lease.
func (f *Factory) CloseStory(actor, id, revision, why string) error {
	why = strings.TrimSpace(why)
	if !commitShape.MatchString(revision) {
		return fmt.Errorf("revision %q must be a full commit ID", revision)
	}
	now := f.now().UnixMilli()
	return f.update(func(s *State) error {
		it, err := s.closable(actor, id, why, "closing a story that landed outside the factory", now)
		if err != nil {
			return err
		}
		if it.Station != "" && it.Hold == nil && it.CheckWait == nil {
			return fmt.Errorf("%s is active at %s; satelle park %s first, so serve is not working it while it is closed", id, it.Station, id)
		}
		it.Hold, it.CheckWait, it.Lease = nil, nil, nil
		it.Done, it.Revision = true, revision
		if flow, ok := s.Policy.Workflow(it.Workflow); ok && it.Station != "" {
			it.Route = Route(flow)
		}
		s.record(actor, OpStoryClose, id, it.Station, mustJSON(map[string]string{"revision": revision, "why": why}))
		return nil
	})
}

// CancelStory withdraws an active, parked or waiting story (or one not yet
// placed): it is cancelled, serve leaves it alone, and the ledger records
// why and, when given, the story that supersedes it. Only a person with role
// owner cancels, never under a live lease.
func (f *Factory) CancelStory(actor, id, why, supersededBy string) error {
	why, supersededBy = strings.TrimSpace(why), strings.TrimSpace(supersededBy)
	now := f.now().UnixMilli()
	return f.update(func(s *State) error {
		it, err := s.closable(actor, id, why, "cancelling a story", now)
		if err != nil {
			return err
		}
		evidence := map[string]string{"why": why}
		if supersededBy != "" {
			switch other := s.Items[supersededBy]; {
			case supersededBy == id:
				return fmt.Errorf("%s cannot supersede itself", id)
			case other == nil:
				return fmt.Errorf("no item %s in the ledger to supersede %s", supersededBy, id)
			}
			evidence["superseded_by"] = supersededBy
		}
		it.Hold, it.CheckWait, it.Lease = nil, nil, nil
		it.Cancelled = true
		s.record(actor, OpStoryCancel, id, it.Station, mustJSON(evidence))
		return nil
	})
}

// closable checks what closing and cancelling share: an owner (a person),
// a reason, and an unfinished story no session holds.
func (s *State) closable(actor, id, why, act string, now int64) (*Item, error) {
	if !s.Blank {
		return nil, errors.New("this ledger runs the v2 compiled substrate; " + act + " needs a ledger created by satelle init")
	}
	if err := requirePerson(s.Authority, actor, "owner", act); err != nil {
		return nil, err
	}
	if why == "" {
		return nil, errors.New(act + " needs --why, the reason the ledger records")
	}
	it := s.Items[id]
	switch {
	case it == nil || it.Kind != StoryKind:
		return nil, fmt.Errorf("no story %s", id)
	case it.Done:
		return nil, fmt.Errorf("%s is already done at %s", id, cmpOr(it.Revision, "no revision"))
	case it.Cancelled:
		return nil, fmt.Errorf("%s is already cancelled", id)
	case it.Lease != nil && it.Lease.Until > now:
		return nil, fmt.Errorf("%s is leased by %s until its session ends; close or cancel it after", id, it.Lease.Owner)
	case it.Lease != nil && it.Lease.Dispatched:
		return nil, fmt.Errorf("%s's dispatched lease (epoch %d) expired unsettled; the driver records its lapse first", id, it.Lease.Epoch)
	}
	for _, other := range s.Items {
		if other.Train != nil && active(other) {
			for _, sid := range other.Train.Stories {
				if sid == id {
					return nil, fmt.Errorf("%s is carried by release train %s; settle the train first", id, other.ID)
				}
			}
		}
	}
	return it, nil
}
