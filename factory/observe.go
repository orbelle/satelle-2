package factory

import (
	"encoding/json"
	"errors"
)

// Operations recorded by harness hooks (SPEC 4.1, 9, 10). They are Satelle's
// own observations: the actor is "satelle" (kind satelle), never a principal,
// and they change no item.
const (
	OpSessionSeen  = "session.seen"
	OpWouldRefuse  = "would_refuse"
	OpHookGap      = "hook.gap"
	opSessionLimit = 1 << 16
)

// Observe appends one Satelle-attributed observation. Evidence is stored as
// compact JSON. The session and host come from f.Origin. When once is set and
// an event with the same operation and session already exists, nothing is
// written and false is returned: session.seen is once per session.
func (f *Factory) Observe(op, subject string, evidence any, once bool) (bool, error) {
	if op == "" {
		return false, errors.New("observation needs an operation")
	}
	b, err := json.Marshal(evidence)
	if err != nil {
		return false, err
	}
	if len(b) > opSessionLimit {
		return false, errors.New("observation evidence too large")
	}
	written := false
	err = f.update(func(s *State) error {
		if once {
			for _, e := range s.Events {
				if e.Operation == op && e.Session == s.origin.Session && e.Subject == subject {
					return nil
				}
			}
		}
		s.record("satelle", op, subject, "", string(b))
		written = true
		return nil
	})
	return written, err
}

// BoundStory is the story this harness session is bound to: the item named by
// the latest event the session itself wrote about a story. Binding by the
// first hook event from a leased worktree arrives with leases (stage 4);
// until then a session is bound only when it raised or touched a story. It
// returns nil when the session has none.
func (s *State) BoundStory(session string) *Item {
	if session == "" {
		return nil
	}
	for i := len(s.Events) - 1; i >= 0; i-- {
		e := s.Events[i]
		if e.Session != session {
			continue
		}
		if it := s.Items[e.Subject]; it != nil && it.Kind == StoryKind && !it.Cancelled {
			return it
		}
	}
	return nil
}
