package factory

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const (
	OpTrainAbandon = "train.abandon"
	OpTrainRelease = "train.release"
)

func (f *Factory) AbandonTrain(actor, id, why string) (*Item, error) {
	why = strings.TrimSpace(why)
	var out *Item
	err := f.update(func(s *State) error {
		out = nil
		if !s.Blank || s.Policy == nil {
			return errors.New("abandoning a release candidate needs a ledger created by satelle init with an applied policy")
		}
		if err := s.orchestrates(actor, "abandoning a release candidate", id, false); err != nil {
			return err
		}
		if why == "" {
			return errors.New("abandoning a release candidate needs --why, the reason the ledger records")
		}
		it := s.Items[id]
		if it == nil || it.Train == nil {
			return fmt.Errorf("no release candidate %s", id)
		}
		flow, ok := s.Policy.Workflow(it.Workflow)
		switch {
		case !ok || !IsTrain(flow):
			return fmt.Errorf("%s is not on a train workflow", id)
		case it.Train.Abandoned != "":
			return fmt.Errorf("%s is already abandoned", id)
		case it.Train.Landed != "":
			return fmt.Errorf("%s landed %s and its stories are done; a landed candidate is not abandoned", id, short(it.Train.Landed))
		case !active(it):
			return fmt.Errorf("%s is finished", id)
		case it.Hold == nil:
			return fmt.Errorf("%s is running at %s; satelle park %s --why REASON to hold it first, then abandon it", id, it.Station, id)
		}
		t := it.Train.clone()
		var released []string
		for _, sid := range t.Stories {
			story := s.Items[sid]
			if story == nil || !active(story) {
				continue
			}
			released = append(released, sid)
			s.record(actor, OpTrainRelease, sid, story.Station, mustJSON(map[string]any{
				"candidate": id, "why": why, "approved": t.Revisions[sid]}))
		}
		hold := it.Hold
		t.Abandoned = why
		t.Probing, t.Starved = "", nil
		it.Train = t
		it.Cancelled = true
		it.Hold, it.Lease, it.CheckWait = nil, nil, nil
		refs := slices.Sorted(maps.Keys(t.Refs))
		s.record(actor, OpTrainAbandon, id, it.Station, mustJSON(map[string]any{
			"why": why, "stories": t.Stories, "released": released, "revisions": t.Revisions,
			"revision": t.Revision, "branch": t.Branch, "refs": refs, "hold": hold.Obligation}))
		out = cloneItem(it)
		return nil
	})
	return out, err
}
