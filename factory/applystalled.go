package factory

import (
	"fmt"
	"maps"
	"slices"
)

const ApplyStalledCause = "apply-stalled"

func applyStalledMarker(seq uint64) string {
	return fmt.Sprintf("cause: %s:%d", ApplyStalledCause, seq)
}

func (s *State) ApplyStalledRequest(seq uint64) string {
	marker := applyStalledMarker(seq)
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Kind == RequestKind && it.Andon != nil && !it.Done && !it.Cancelled && slices.Contains(it.Andon.Evidence, marker) {
			return id
		}
	}
	return ""
}

func (s *State) ApplyStalledAsk(cause, repair string) (AskFile, error) {
	p := s.Pending
	if p == nil {
		return AskFile{}, ErrNoPendingApply
	}
	name, _, err := s.ownerActionPolicy()
	if err != nil {
		return AskFile{}, err
	}
	return AskFile{
		Kind:     "action",
		Policy:   name,
		Question: fmt.Sprintf("The pending policy apply of %s cannot complete: %s. Repair: %s.", short(p.Revision), cause, repair),
		Why:      fmt.Sprintf("the apply of %s pauses no gate run while it cannot complete; the stories at apply wait on it until its cause clears", short(p.Revision)),
		Evidence: []string{applyStalledMarker(p.Seq), "stalled: " + cause, "repair: " + repair, fmt.Sprintf("pending: %s at seq %d", p.Revision, p.Seq)},
	}, nil
}
