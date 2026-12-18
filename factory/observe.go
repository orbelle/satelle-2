package factory

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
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

// Observe records one Satelle-attributed observation. Evidence is stored as
// compact JSON. The session and host come from f.Origin. When once is set and
// an observation with the same operation, subject and session already exists,
// nothing is written and false is returned: session.seen is once per session.
//
// A hook observation (logged) is appended to the hub's observation log and
// never reads or rewrites the ledger; anything else (an enforce refusal on a
// bound item, a would_refuse from satelle commit) is appended to the chain in
// one transaction, as before the log. A store with no log keeps every
// observation in the chain.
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
	log := f.observationLog()
	if log != nil && op != OpRefused && logged(op, b, false) {
		if err := f.logReady(); err != nil {
			return false, err
		}
		return observeInLog(log, f.obsLine("satelle", "", op, subject, evidenceEpoch(b), b), once)
	}
	var line ObsLine
	written := false
	err = f.update(func(s *State) error {
		written = false // a stale-head retry starts over (transact)
		if log != nil && logged(op, b, s.Items[subject] != nil) {
			if line.ID == "" {
				line = f.obsLine("satelle", "", op, subject, evidenceEpoch(b), b)
			}
			var err error
			written, err = observeOnce(log, line, once)
			return err
		}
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

// BoundStory is the kernel item whose lease is bound to this harness
// session: the first hook event from the lease's worktree during the lease
// records the session (SPEC 8.2, Factory.Bind). The lease may have expired
// since; the caller compares Lease.Until with its clock. nil when none.
func (s *State) BoundStory(session string) *Item {
	if session == "" {
		return nil
	}
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		if it := s.Items[id]; it.Kind != "" && it.Lease != nil && it.Lease.Session == session {
			return it
		}
	}
	return nil
}
