// Package storetest holds the suites every factory.LedgerStore runs: the
// contract (Contract) and the parity suite (Parity), which runs one command
// sequence against two stores and compares their sealed states byte for
// byte (story 17; the Postgres store of story 18 runs both). MemStore is the
// reference second store: it keeps the events and the sealed state apart, as
// a database keeps rows, never as one document.
package storetest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/orbelle/satelle/v2/factory"
)

// MemStore keeps a ledger in memory: the events, and the sealed state at
// their head as the bytes a head row would hold.
type MemStore struct {
	mu     sync.Mutex
	events []factory.Event
	state  []byte // the sealed state, without events
	obs    []factory.ObsLine
	leases factory.Expiries
}

// NewMemStore is an empty store.
func NewMemStore() *MemStore { return &MemStore{} }

var errNoLedger = errors.New("memstore: no ledger")

func (m *MemStore) LoadHead() (factory.Head, *factory.State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state == nil {
		return factory.Head{}, nil, errNoLedger
	}
	dec := json.NewDecoder(bytes.NewReader(m.state))
	dec.DisallowUnknownFields()
	var s factory.State
	if err := dec.Decode(&s); err != nil {
		return factory.Head{}, nil, fmt.Errorf("memstore: %w", err)
	}
	return factory.HeadOf(m.events), &s, nil
}

func (m *MemStore) ReadEvents(after uint64, limit int) ([]factory.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state == nil {
		return nil, errNoLedger
	}
	if after > uint64(len(m.events)) {
		return nil, fmt.Errorf("memstore: no events after %d: the head is at %d", after, len(m.events))
	}
	out := m.events[after:]
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return slices.Clone(out), nil
}

func (m *MemStore) Commit(expected factory.Head, events []factory.Event, state *factory.State) error {
	if err := factory.CheckCommit(expected, events, state); err != nil {
		return err
	}
	b, err := json.Marshal(state)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if (m.state == nil) != (expected == factory.Head{}) || factory.HeadOf(m.events) != expected {
		return factory.ErrStaleHead
	}
	m.events = append(slices.Clip(m.events), events...)
	m.state = b
	return nil
}

// TamperEvent changes the evidence of event seq behind the store's back.
func (m *MemStore) TamperEvent(seq uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = slices.Clone(m.events)
	m.events[seq-1].Evidence += " (changed)"
}

// TamperState grants a principal in the stored state behind the store's back.
func (m *MemStore) TamperState() {
	m.mu.Lock()
	defer m.mu.Unlock()
	var s factory.State
	if err := json.Unmarshal(m.state, &s); err != nil {
		panic(err)
	}
	s.Authority["mallory"] = s.Authority[firstName(s)]
	b, err := json.Marshal(&s)
	if err != nil {
		panic(err)
	}
	m.state = b
}

// TamperManifest changes item id's digest in the stored state's manifest
// behind the store's back.
func (m *MemStore) TamperManifest(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var s factory.State
	if err := json.Unmarshal(m.state, &s); err != nil {
		panic(err)
	}
	e := s.Manifest[id]
	e.Item = OtherDigest
	s.Manifest[id] = e
	b, err := json.Marshal(&s)
	if err != nil {
		panic(err)
	}
	m.state = b
}

func firstName(s factory.State) string {
	for name := range s.Authority {
		return name
	}
	return ""
}

func (m *MemStore) ObservationTail() (uint64, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.obs) == 0 {
		return 0, "", nil
	}
	last := m.obs[len(m.obs)-1]
	return last.N, last.Hash, nil
}

func (m *MemStore) ScanObservations(match factory.ObsMatch, fn func(factory.ObsLine) bool) error {
	m.mu.Lock()
	lines := slices.Clone(m.obs)
	m.mu.Unlock()
	for _, o := range lines {
		if match.Matches(o) && !fn(o) {
			return nil
		}
	}
	return nil
}

func (m *MemStore) AppendObservation(line factory.ObsLine, match factory.ObsMatch, dup func(factory.ObsLine) bool) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state == nil {
		return false, errNoLedger
	}
	for _, o := range m.obs {
		if dup != nil && match.Matches(o) && dup(o) {
			return false, nil
		}
		if o.ID == line.ID {
			return false, fmt.Errorf("memstore: observation %s is already line %d", o.ID, o.N)
		}
	}
	var n uint64
	var hash string
	if len(m.obs) > 0 {
		n, hash = m.obs[len(m.obs)-1].N, m.obs[len(m.obs)-1].Hash
	}
	next, _, err := factory.NextObsLine(line, n, hash)
	if err != nil {
		return false, err
	}
	m.obs = append(m.obs, next)
	return true, nil
}

func (m *MemStore) LoadExpiries() (factory.Expiries, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.leases.Put(nil), nil
}

func (m *MemStore) PutExpiries(expected factory.Head, rows []factory.Expiry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if factory.HeadOf(m.events) != expected {
		return factory.ErrStaleHead
	}
	m.leases = m.leases.Put(rows)
	return nil
}
