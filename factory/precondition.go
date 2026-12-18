package factory

import (
	"encoding/json"
	"fmt"
)

type Precondition struct {
	Hub       string `json:"hub"`
	Policy    string `json:"policy"`
	Epoch     uint64 `json:"epoch"`
	Presented string `json:"presented,omitempty"`
	Station   string `json:"station,omitempty"`
	Item      string `json:"item"`
	Authority string `json:"authority,omitempty"`
}

func PreconditionOf(before *State, id string) Precondition {
	if before == nil {
		return Precondition{}
	}
	p := Precondition{Hub: before.HubID, Item: PreconditionItemDigest(before.Items[id]), Authority: digestJSON(before.Authority)}
	if before.Policy != nil {
		p.Policy = before.Policy.Revision
	}
	if it := before.Items[id]; it != nil {
		p.Epoch, p.Station = it.Epoch, it.Station
		if it.Git != nil && it.Git.Presented != nil {
			p.Presented = it.Git.Presented.Revision
		}
	}
	return p
}

func PreconditionItemDigest(it *Item) string {
	if it == nil {
		return ""
	}
	x := *it
	x.Run = nil
	return digestJSON(&x)
}

func digestJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return BlobDigest(b)
}

func (p Precondition) Check(s *State, id string) error {
	return p.check(s, id, false)
}

func (p Precondition) check(s *State, id string, authority bool) error {
	it := s.Items[id]
	now := PreconditionOf(s, id)
	switch {
	case it == nil || p.Item == "":
		return fmt.Errorf("%w: %s is not the item read", errChanged, id)
	case p.Hub != now.Hub:
		return fmt.Errorf("%w: hub %s, not %s", errChanged, now.Hub, p.Hub)
	case p.Policy == "" || p.Policy != now.Policy:
		return fmt.Errorf("%w: policy %s, not %s", errChanged, short(now.Policy), short(p.Policy))
	case p.Station != "" && p.Station != now.Station:
		return fmt.Errorf("%w: %s is at %s, not %s", errChanged, id, now.Station, p.Station)
	case p.Epoch != now.Epoch:
		return fmt.Errorf("%w: %s is at epoch %d, not %d", errChanged, id, now.Epoch, p.Epoch)
	case p.Presented != now.Presented:
		return fmt.Errorf("%w: %s presents %q, not %q", errChanged, id, short(now.Presented), short(p.Presented))
	case p.Item != now.Item:
		return fmt.Errorf("%w: %s changed since it was read", errChanged, id)
	case authority && p.Authority != now.Authority:
		return fmt.Errorf("%w: the authority changed since it was read", errChanged)
	}
	return nil
}
