package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
)

var ErrCannotApply = errors.New("the replica cannot apply the hub's changes")

type ActiveChanges struct {
	State   *factory.State `json:"state"`
	Changed []string       `json:"changed"`
	Stubs   []factory.Stub `json:"stubs"`
	Active  []string       `json:"active"`
	Pinned  []uint64       `json:"pinned"`

	Kept       []string `json:"kept,omitempty"`
	ActiveKept bool     `json:"active_kept,omitempty"`
	PinnedKept bool     `json:"pinned_kept,omitempty"`

	encoded []byte
}

func (c *ActiveChanges) keep(m, at *headMark) {
	if m == nil || at == nil {
		return
	}
	var kept []string
	for name, sum := range at.header {
		if m.header[name] == sum && factory.KeepableMember(name) {
			kept = append(kept, name)
		}
	}
	slices.Sort(kept)
	if len(kept) > 0 {
		c.State, c.Kept = factory.OmitHeader(c.State, kept), kept
	}
	if m.active == at.active {
		c.Active, c.ActiveKept = nil, true
	}
	if m.pinned == at.pinned {
		c.Pinned, c.PinnedKept = nil, true
	}
}

type plainChanges ActiveChanges

func (c *ActiveChanges) MarshalJSON() ([]byte, error) {
	if c.encoded != nil {
		return c.encoded, nil
	}
	return json.Marshal((*plainChanges)(c))
}

func (c *ActiveChanges) encode() error {
	b, err := json.Marshal((*plainChanges)(c))
	if err != nil {
		return err
	}
	c.encoded = b
	return nil
}

func changesOf(s *factory.State, after uint64, touched []string, keep map[string]bool, pinned []uint64) *ActiveChanges {
	named := map[string]bool{}
	for _, id := range touched {
		named[id] = true
	}
	for _, e := range s.Events[after:] {
		named[e.Subject] = true
	}
	changed := make([]string, 0, len(named))
	for id := range named {
		changed = append(changed, id)
	}
	slices.Sort(changed)
	header := *s
	header.Events = nil
	header.Items = map[string]*factory.Item{}
	header.Manifest = factory.Manifest{}
	stubs := []factory.Stub{}
	for _, id := range changed {
		entry, listed := s.Manifest[id]
		it := s.Items[id]
		if !listed || it == nil {
			continue
		}
		header.Manifest[id] = entry
		if keep[id] {
			header.Items[id] = it
		} else {
			stubs = append(stubs, factory.StubOf(it))
		}
	}
	active := make([]string, 0, len(keep))
	for id := range keep {
		active = append(active, id)
	}
	slices.Sort(active)
	if pinned == nil {
		pinned = []uint64{}
	}
	return &ActiveChanges{State: &header, Changed: changed, Stubs: stubs, Active: active, Pinned: pinned}
}

func (c *ActiveChanges) Check(p Position) error {
	switch {
	case c == nil || c.State == nil:
		return errors.New("missing active changes")
	case c.State.HubID != p.Hub:
		return ErrDiverged
	case len(c.State.Events) != 0:
		return errors.New("the active changes carry events")
	case !slices.IsSorted(c.Changed) || !slices.IsSorted(c.Active):
		return errors.New("the active changes do not list their items in order")
	}
	for id, it := range c.State.Items {
		if it == nil || it.ID != id {
			return fmt.Errorf("the active changes carry item %s under another ID", id)
		}
		if err := c.State.Manifest.CheckItem(it); err != nil {
			return fmt.Errorf("the active changes: %w", err)
		}
	}
	for _, st := range c.Stubs {
		if err := c.State.Manifest.CheckStub(st); err != nil {
			return fmt.Errorf("the active changes: %w", err)
		}
	}
	for id := range c.State.Manifest {
		if _, found := slices.BinarySearch(c.Changed, id); !found {
			return fmt.Errorf("the active changes name item %s, which no event changed", id)
		}
	}
	return nil
}

func (c *ActiveChanges) Apply(old *factory.State) (*ActiveFold, error) {
	if old == nil || old.Seal != factory.SealVersion || old.HubID != c.State.HubID {
		return nil, fmt.Errorf("%w: it holds no seal %d state of this hub", ErrCannotApply, factory.SealVersion)
	}
	manifest := make(factory.Manifest, len(old.Manifest)+len(c.State.Manifest))
	for id, e := range old.Manifest {
		manifest[id] = e
	}
	changed := make(map[string]bool, len(c.Changed))
	for _, id := range c.Changed {
		changed[id] = true
		if e, ok := c.State.Manifest[id]; ok {
			manifest[id] = e
		} else {
			delete(manifest, id)
		}
	}
	ids := c.Active
	if c.ActiveKept {
		ids = nil
		for id, it := range old.Items {
			if it != nil && !it.Stubbed() {
				ids = append(ids, id)
			}
		}
	}
	active := make(map[string]bool, len(ids))
	for _, id := range ids {
		if _, ok := manifest[id]; !ok {
			return nil, fmt.Errorf("%w: item %s is active and not in the manifest", ErrCannotApply, id)
		}
		active[id] = true
	}
	pinned := c.Pinned
	if c.PinnedKept {
		pinned = slices.Clone(old.PinnedSequences())
	}
	if pinned == nil {
		pinned = []uint64{}
	}
	sent := make(map[string]factory.Stub, len(c.Stubs))
	for _, st := range c.Stubs {
		sent[st.ID] = st
	}
	header := *c.State
	if len(c.Kept) > 0 {
		h, err := factory.KeepHeader(c.State, old, c.Kept)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrCannotApply, err)
		}
		header = *h
	}
	header.Manifest = manifest
	header.Items = make(map[string]*factory.Item, len(active))
	stubs := make([]factory.Stub, 0, len(manifest)-len(active))
	for id := range manifest {
		held := old.Items[id]
		switch {
		case active[id] && c.State.Items[id] != nil:
			header.Items[id] = c.State.Items[id]
		case active[id] && !changed[id] && held != nil && !held.Stubbed():
			header.Items[id] = held
		case active[id]:
			return nil, fmt.Errorf("%w: item %s is active and the replica holds only its stub", ErrCannotApply, id)
		case changed[id]:
			st, ok := sent[id]
			if !ok {
				return nil, fmt.Errorf("%w: changed item %s came without its stub", ErrCannotApply, id)
			}
			stubs = append(stubs, st)
		case held != nil:
			stubs = append(stubs, held.Stub())
		default:
			return nil, fmt.Errorf("%w: the replica holds nothing of item %s", ErrCannotApply, id)
		}
	}
	slices.SortFunc(stubs, func(a, b factory.Stub) int { return strings.Compare(a.ID, b.ID) })
	return &ActiveFold{State: &header, Stubs: stubs, Pinned: pinned}, nil
}
