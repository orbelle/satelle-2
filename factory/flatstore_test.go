package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
)

type flatStore struct {
	mu         sync.Mutex
	serial     sync.Mutex
	loads      int
	probes     int
	movingHead bool
	events     []Event
	header     []byte
	items      map[string][]byte
	digests    Manifest
}

func (m *flatStore) Serialize(fn func() error) error {
	m.serial.Lock()
	defer m.serial.Unlock()
	return fn()
}

func (m *flatStore) ProbeHead() (Head, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.probes++
	return HeadOf(m.events), nil
}

func (m *flatStore) HeadMovesWithState() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.movingHead
}

func (m *flatStore) LoadHead() (Head, *State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loads++
	var s State
	if err := json.Unmarshal(m.header, &s); err != nil {
		return Head{}, nil, err
	}
	s.Items = make(map[string]*Item, len(m.items))
	for id, b := range m.items {
		var it Item
		if err := json.Unmarshal(b, &it); err != nil {
			return Head{}, nil, err
		}
		s.Items[id] = &it
	}
	if m.digests != nil {
		s.Manifest = maps.Clone(m.digests)
	}
	return HeadOf(m.events), &s, nil
}

func (m *flatStore) ReadEvents(after uint64, limit int) ([]Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if after > uint64(len(m.events)) {
		return nil, fmt.Errorf("no events after %d: the head is at %d", after, len(m.events))
	}
	out := m.events[after:]
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return slices.Clone(out), nil
}

func (m *flatStore) Commit(expected Head, events []Event, state *State) error {
	if err := CheckVouchedCommit(expected, events, state); err != nil {
		return err
	}
	header := *state
	header.Items, header.Manifest = nil, nil
	hb, err := json.Marshal(&header)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.movingHead && len(events) == 0 {
		return errors.New("commit: the state at a head changes only with an event")
	}
	if HeadOf(m.events) != expected {
		return ErrStaleHead
	}
	write := state.Items
	if m.items == nil || state.vouch == nil {
		m.items, m.digests = map[string][]byte{}, nil
	} else {
		write = map[string]*Item{}
		for _, id := range state.vouch.touched {
			if it, held := state.Items[id]; held {
				write[id] = it
				continue
			}
			delete(m.items, id)
			delete(m.digests, id)
		}
	}
	for id, it := range write {
		b, err := json.Marshal(it)
		if err != nil {
			return err
		}
		m.items[id] = b
		if state.Manifest != nil {
			if m.digests == nil {
				m.digests = Manifest{}
			}
			m.digests[id] = state.Manifest[id]
		}
	}
	m.events = append(m.events, events...)
	m.header = hb
	return nil
}

func flatLedger(t *testing.T, events int) (*Factory, []string) {
	t.Helper()
	f, _, ids := flatLedgerIn(t, events)
	return f, ids
}

func flatLedgerIn(t *testing.T, events int) (*Factory, *flatStore, []string) {
	t.Helper()
	return flatLedgerEvery(t, events, 50)
}

func flatLedgerEvery(t *testing.T, events, every int) (*Factory, *flatStore, []string) {
	t.Helper()
	s, err := ownedState("flat", Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("the acceptance criteria of a story as its file states them. ", 30)
	var ids []string
	for len(s.Events) < events {
		if len(ids) == 0 || len(s.Events)%every == 0 {
			id, err := s.newID(s.Prefix("story"))
			if err != nil {
				t.Fatal(err)
			}
			s.Items[id] = &Item{ID: id, Kind: "story", Fields: map[string]string{"title": "story " + id, "body": body}}
			ids = append(ids, id)
			s.record("bob", "story.new", id, "", mustJSON(map[string]any{"title": "story " + id}))
			continue
		}
		id := ids[len(s.Events)%len(ids)]
		s.record("bob", "story.note", id, "", mustJSON(map[string]any{"note": body[:200]}))
	}
	store := &flatStore{}
	if err := createIn(store, s); err != nil {
		t.Fatal(err)
	}
	f := &Factory{Store: NewCachedLedger(store)}
	if _, err := f.Snapshot(); err != nil {
		t.Fatal(err)
	}
	return f, store, ids[:10]
}
