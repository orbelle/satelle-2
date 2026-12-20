package factory

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

const (
	ApplyStalledCause = "apply-stalled"
	applyStalledHub   = "stalled-on: hub"
	applyStalledApply = "stalled-on: application"
	applyStalledAt    = "raised-at: "
)

type StalledApply struct {
	Cause  string `json:"cause"`
	Repair string `json:"repair"`
	Hub    bool   `json:"hub,omitempty"`
}

func applyStalledMarker(seq uint64) string {
	return fmt.Sprintf("cause: %s:%d", ApplyStalledCause, seq)
}

func (s *State) ApplyStalledRequestOn(seq uint64) (string, bool) {
	marker := applyStalledMarker(seq)
	latest, onHub, at := "", false, int64(-1)
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Kind != RequestKind || it.Andon == nil || it.Done || it.Cancelled || !slices.Contains(it.Andon.Evidence, marker) {
			continue
		}
		if raised := stallRaisedAt(it.Andon.Evidence); raised >= at {
			latest, onHub, at = id, slices.Contains(it.Andon.Evidence, applyStalledHub), raised
		}
	}
	return latest, onHub
}

func stallRaisedAt(evidence []string) int64 {
	for _, e := range evidence {
		if n, ok := strings.CutPrefix(e, applyStalledAt); ok {
			if v, err := strconv.ParseInt(n, 10, 64); err == nil {
				return v
			}
		}
	}
	return 0
}

func (s *State) ApplyStalledAsk(st StalledApply) (AskFile, error) {
	p := s.Pending
	if p == nil {
		return AskFile{}, ErrNoPendingApply
	}
	name, _, err := s.ownerActionPolicy()
	if err != nil {
		return AskFile{}, err
	}
	on := applyStalledApply
	if st.Hub {
		on = applyStalledHub
	}
	return AskFile{
		Kind:     "action",
		Policy:   name,
		Question: fmt.Sprintf("The pending policy apply of %s cannot complete: %s. Repair: %s.", short(p.Revision), st.Cause, st.Repair),
		Why:      fmt.Sprintf("the apply of %s pauses no gate run while it cannot complete; the stories at apply wait on it until its cause clears", short(p.Revision)),
		Evidence: []string{applyStalledMarker(p.Seq), on, "stalled: " + st.Cause, "repair: " + st.Repair,
			fmt.Sprintf("pending: %s at seq %d", p.Revision, p.Seq), fmt.Sprintf("%s%d", applyStalledAt, s.Sequence)},
	}, nil
}

func (s *State) ApplyStallRaised(st StalledApply) string {
	if s.Pending == nil {
		return ""
	}
	if id, onHub := s.ApplyStalledRequestOn(s.Pending.Seq); id != "" && onHub == st.Hub {
		return id
	}
	return ""
}

func (f *Factory) RaiseApplyStalled(st StalledApply) (string, bool, error) {
	var id string
	var wrote bool
	err := f.update(func(s *State) error {
		id, wrote = "", false
		if s.Pending == nil {
			return ErrNoPendingApply
		}
		if id = s.ApplyStallRaised(st); id != "" {
			return errUnchanged
		}
		ask, err := s.ApplyStalledAsk(st)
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
