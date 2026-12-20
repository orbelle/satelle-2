package factory

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	OpStoryClose  = "story.close"
	OpStoryCancel = "story.cancel"
	OpStoryDone   = "story.done"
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
		it, err := s.closable(func() error {
			return requirePerson(s.Authority, actor, OwnerRole, "closing a story that landed outside the factory")
		}, id, why, "closing a story that landed outside the factory", now)
		if err != nil {
			return err
		}
		if it.Station != "" && it.Hold == nil && it.CheckWait == nil {
			return fmt.Errorf("%s is active at %s; satelle park %s first, so serve is not working it while it is closed", id, it.Station, id)
		}
		it.Hold, it.CheckWait, it.Lease = nil, nil, nil
		it.Done, it.Revision = true, revision
		s.recordLanding(it.Member, revision, false)
		if flow, ok := s.Policy.Workflow(it.Workflow); ok && it.Station != "" {
			it.Route = Route(flow)
		}
		s.record(actor, OpStoryClose, id, it.Station, mustJSON(map[string]string{"revision": revision, "why": why}))
		return nil
	})
}

func (f *Factory) CancelStory(actor, id, why, supersededBy string) error {
	return f.cancelStory(actor, id, why, supersededBy, "")
}

func (f *Factory) CancelLandedStory(actor, id, why, landedAt string) error {
	return f.cancelStory(actor, id, why, "", landedAt)
}

func (f *Factory) cancelStory(actor, id, why, supersededBy, landedAt string) error {
	why, supersededBy = strings.TrimSpace(why), strings.TrimSpace(supersededBy)
	now := f.now().UnixMilli()
	return f.update(func(s *State) error {
		authorise := func() error {
			return requirePerson(s.Authority, actor, OwnerRole, "cancelling a story without a superseding story or a landed commit")
		}
		switch {
		case supersededBy != "":
			authorise = func() error { return s.orchestrates(actor, "cancelling a superseded story", id, false) }
		case landedAt != "":
			authorise = func() error { return s.orchestrates(actor, "cancelling a story that landed elsewhere", id, false) }
		}
		it, err := s.closable(authorise, id, why, "cancelling a story", now)
		if err != nil {
			return err
		}
		if landedAt != "" && !commitShape.MatchString(landedAt) {
			return fmt.Errorf("landed commit %q must be a full commit ID", landedAt)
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
			it.SupersededBy = supersededBy
		}
		if landedAt != "" {
			evidence["landed_at"] = landedAt
			s.recordLanding(it.Member, landedAt, false)
		}
		s.cancel(actor, it, evidence)
		return nil
	})
}

func (s *State) cancel(actor string, it *Item, evidence map[string]string) {
	it.Hold, it.CheckWait, it.Lease = nil, nil, nil
	it.Cancelled = true
	s.record(actor, OpStoryCancel, it.ID, it.Station, mustJSON(evidence))
}

func (s *State) checkSupersedable(actor, id string, now int64) error {
	if err := s.orchestrates(actor, "cancelling a superseded story", id, false); err != nil {
		return fmt.Errorf("--superseding %s cancels %s: %w", id, id, err)
	}
	if it := s.Items[id]; it != nil && it.Lease != nil && it.Lease.Until > now {
		l := it.Lease
		return fmt.Errorf("--superseding %s: %s runs under a live lease (epoch %d, held by %s until %s); raise the superseding story once its session ends",
			id, id, l.Epoch, l.Owner, time.UnixMilli(l.Until).UTC().Format(time.RFC3339))
	}
	if _, err := s.finishable(id, now); err != nil {
		return fmt.Errorf("--superseding %s: %w", id, err)
	}
	return nil
}

func (s *State) cancelSuperseded(actor, id, by string) {
	s.cancel(actor, s.Items[id], map[string]string{"why": "superseded by " + by, "superseded_by": by})
}

func (s *State) closable(authorise func() error, id, why, act string, now int64) (*Item, error) {
	if !s.Blank {
		return nil, errors.New("this ledger runs the v2 compiled substrate; " + act + " needs a ledger created by satelle init")
	}
	if err := authorise(); err != nil {
		return nil, err
	}
	if why == "" {
		return nil, errors.New(act + " needs --why, the reason the ledger records")
	}
	return s.finishable(id, now)
}

func (s *State) finishable(id string, now int64) (*Item, error) {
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
					return nil, fmt.Errorf("%s is carried by release train %s; settle the train first (once it is held, satelle candidate abandon %s --why REASON returns its stories)", id, other.ID, other.ID)
				}
			}
		}
	}
	return it, nil
}
