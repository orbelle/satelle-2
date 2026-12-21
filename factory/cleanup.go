package factory

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const (
	OpCandidateClose  = "candidate.close"
	OpCandidateClosed = "candidate.closed"
	OpRequestClose    = "request.close"
	OpRequestClosed   = "request.closed"
	RequestClosed     = "closed"
)

var CleanupRoles = []string{OrchestratorRole, OperatorRole}

func (s *State) cleansUp(actor, act, subject string) error {
	if p, ok := s.Authority[actor]; ok && p.Person && slices.Contains(p.Roles, OperatorRole) {
		return nil
	}
	if err := s.orchestrates(actor, act, subject, false); err != nil {
		return fmt.Errorf("%w; a person with role %s may also", err, OperatorRole)
	}
	return nil
}

func (f *Factory) CloseCandidate(actor, id, why string) (*Item, error) {
	why = strings.TrimSpace(why)
	var out *Item
	err := f.update(func(s *State) error {
		out = nil
		if !s.Blank || s.Policy == nil {
			return errors.New("closing a release candidate needs a ledger created by satelle init with an applied policy")
		}
		if err := s.cleansUp(actor, "closing a landed release candidate", id); err != nil {
			return err
		}
		if why == "" {
			return errors.New("closing a release candidate needs --why, the reason the ledger records")
		}
		it := s.Items[id]
		if it == nil || it.Train == nil {
			return fmt.Errorf("no release candidate %s", id)
		}
		switch {
		case !active(it):
			return fmt.Errorf("%s is finished", id)
		case it.Train.Landed == "":
			return fmt.Errorf("%s has not landed; a candidate that has not landed is ended by satelle candidate abandon %s --why REASON", id, id)
		case it.Lease != nil && it.Lease.Until > f.now().UnixMilli():
			return fmt.Errorf("%s holds a live lease (epoch %d, %s); close it once it is held", id, it.Lease.Epoch, it.Lease.Owner)
		case it.Hold == nil:
			return fmt.Errorf("%s is not held at %s; only a landed candidate held at a post-land station is closed", id, it.Station)
		}
		hold := it.Hold
		it.Hold, it.Lease, it.CheckWait = nil, nil, nil
		it.Done = true
		s.record(actor, OpCandidateClosed, id, it.Station, mustJSON(map[string]any{
			"why": why, "landed": it.Train.Landed, "stories": it.Train.Stories, "station": hold.Station, "hold": hold.Obligation}))
		out = cloneItem(it)
		return nil
	})
	return out, err
}

func openRaised(it *Item) bool {
	return it != nil && it.Kind == RequestKind && it.Andon != nil && !it.Done && !it.Cancelled &&
		it.Andon.Asker == "satelle" && it.Andon.Status == "forwarded"
}

func (s *State) closeRequest(actor string, it *Item, why string) {
	a := it.Andon
	a.Status, a.Acting = RequestClosed, 0
	it.Done = true
	s.record(actor, OpRequestClosed, it.ID, "", mustJSON(map[string]any{"why": why, "policy": a.Policy, "cause": a.Cause, "item": a.Item}))
	if a.Item != "" {
		s.touch(a.Item)
	}
}

func (f *Factory) CloseRequest(actor, id, why string) error {
	why = strings.TrimSpace(why)
	return f.update(func(s *State) error {
		if !s.Blank {
			return errors.New("this ledger runs the v2 compiled substrate; closing a request needs a ledger created by satelle init")
		}
		if err := s.cleansUp(actor, "closing a request satelle raised", ""); err != nil {
			return err
		}
		if why == "" {
			return errors.New("closing a request needs --why, the reason the ledger records")
		}
		it := s.Items[id]
		switch {
		case it == nil || it.Kind != RequestKind || it.Andon == nil:
			return fmt.Errorf("no request %s", id)
		case it.Andon.Asker != "satelle":
			return fmt.Errorf("%s was raised by %s, not by satelle; it is answered, not closed", id, it.Andon.Asker)
		case !openRaised(it):
			return fmt.Errorf("%s is not open (status %s)", id, it.Andon.Status)
		}
		s.closeRequest(actor, it, why)
		return nil
	})
}

func (s *State) mootWhy(it *Item, current []string) string {
	a := it.Andon
	if since, ok := strings.CutPrefix(a.Cause, FactoryStoppedCause+":"); ok {
		if slices.Contains(current, since) {
			return ""
		}
		return "the factory moves again: hub commands succeed and the stop since " + since + " has ended"
	}
	if a.Cause != FailureUntraceable {
		return ""
	}
	c := s.Items[a.Item]
	switch {
	case c == nil:
		return ""
	case c.Cancelled:
		return "candidate " + c.ID + " is cancelled, so main " + short(a.Revision) + " is no longer asked to be accepted before it lands"
	case c.Train != nil && c.Train.Landed != "":
		return "candidate " + c.ID + " landed " + short(c.Train.Landed) + ", so main " + short(a.Revision) + " no longer waits to be accepted"
	case c.Done:
		return "candidate " + c.ID + " is finished, so main " + short(a.Revision) + " no longer waits to be accepted"
	}
	return ""
}

func (s *State) MootRequests(current []string) []string {
	var out []string
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		if it := s.Items[id]; openRaised(it) && s.mootWhy(it, current) != "" {
			out = append(out, id)
		}
	}
	return out
}

func (f *Factory) CloseMootRequests(current []string) ([]string, error) {
	var closed []string
	err := f.update(func(s *State) error {
		closed = nil
		ids := s.MootRequests(current)
		if len(ids) == 0 {
			return errUnchanged
		}
		for _, id := range ids {
			it := s.Items[id]
			s.closeRequest("satelle", it, s.mootWhy(it, current))
			closed = append(closed, id)
		}
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return closed, err
}
