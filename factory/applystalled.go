package factory

import (
	"errors"
	"fmt"
	"maps"
	"slices"
)

const (
	ApplyStalledCause = "apply-stalled"
	applyStalledHub   = "stalled-on: hub"
	applyStalledApply = "stalled-on: application"
)

func applyStalledMarker(seq uint64) string {
	return fmt.Sprintf("cause: %s:%d", ApplyStalledCause, seq)
}

func (s *State) ApplyStalledRequest(seq uint64) string {
	id, _ := s.ApplyStalledRequestOn(seq)
	return id
}

func (s *State) ApplyStalledRequestOn(seq uint64) (string, bool) {
	marker := applyStalledMarker(seq)
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Kind == RequestKind && it.Andon != nil && !it.Done && !it.Cancelled && slices.Contains(it.Andon.Evidence, marker) {
			return id, slices.Contains(it.Andon.Evidence, applyStalledHub)
		}
	}
	return "", false
}

func (s *State) ApplyStalledAsk(cause, repair string, hub bool) (AskFile, error) {
	p := s.Pending
	if p == nil {
		return AskFile{}, ErrNoPendingApply
	}
	name, _, err := s.ownerActionPolicy()
	if err != nil {
		return AskFile{}, err
	}
	on := applyStalledApply
	if hub {
		on = applyStalledHub
	}
	return AskFile{
		Kind:     "action",
		Policy:   name,
		Question: fmt.Sprintf("The pending policy apply of %s cannot complete: %s. Repair: %s.", short(p.Revision), cause, repair),
		Why:      fmt.Sprintf("the apply of %s pauses no gate run while it cannot complete; the stories at apply wait on it until its cause clears", short(p.Revision)),
		Evidence: []string{applyStalledMarker(p.Seq), on, "stalled: " + cause, "repair: " + repair, fmt.Sprintf("pending: %s at seq %d", p.Revision, p.Seq)},
	}, nil
}

func (f *Factory) RaiseApplyStalled(cause, repair string, hub bool) (string, bool, error) {
	var id string
	var wrote bool
	err := f.update(func(s *State) error {
		id, wrote = "", false
		if s.Pending == nil {
			return ErrNoPendingApply
		}
		if id = s.ApplyStalledRequest(s.Pending.Seq); id != "" {
			return errUnchanged
		}
		ask, err := s.ApplyStalledAsk(cause, repair, hub)
		if err != nil {
			return err
		}
		_, mode, err := s.ownerActionPolicy()
		if err != nil {
			return err
		}
		if id, err = s.newID(s.Prefix(RequestKind)); err != nil {
			return err
		}
		s.Items[id] = &Item{ID: id, Kind: RequestKind, Fields: map[string]string{"title": ask.Question}, Andon: &Andon{
			Policy: ask.Policy, Mode: mode, Role: OwnerRole, Kind: ask.Kind, Question: ask.Question, Why: ask.Why,
			Asker: "satelle", Status: "forwarded", Verdict: "forward", Screener: "unscreened", Unscreened: true,
			Evidence: slices.Clone(ask.Evidence),
		}}
		s.record("satelle", "request.new", id, "", mustJSON(map[string]any{
			"policy": ask.Policy, "mode": mode, "kind": ask.Kind, "question": ask.Question, "why_unsettled": ask.Why,
			"asker": "satelle", "evidence": ask.Evidence,
		}))
		s.record("satelle", "request.screened", id, "", mustJSON(map[string]any{"verdict": "forward", "screener": "unscreened", "unscreened": true, "family": ""}))
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return id, wrote, err
}
