package auth

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

const (
	NoteFlow    = "flow"
	NoteConsent = "consent"

	AttemptRegistration = "registration"
)

var errNoteKind = errors.New("a note needs a kind and a key")

func noteKey(key string) string { return hex.EncodeToString([]byte(key)) }

func (s *Store) PutNote(kind, key string, v any, expires, now time.Time) error {
	if kind == "" || key == "" {
		return errNoteKind
	}
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.b.putNote(kind, noteKey(key), body, expires, now)
}

func (s *Store) Note(kind, key string, v any, now time.Time) (bool, error) {
	return s.readNote(kind, key, v, now, false)
}

func (s *Store) TakeNote(kind, key string, v any, now time.Time) (bool, error) {
	return s.readNote(kind, key, v, now, true)
}

func (s *Store) readNote(kind, key string, v any, now time.Time, take bool) (bool, error) {
	if kind == "" || key == "" {
		return false, errNoteKind
	}
	body, ok, err := s.b.note(kind, noteKey(key), now, take)
	if err != nil || !ok {
		return false, err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) Attempt(kind, source string, now time.Time, window time.Duration, max int) (bool, error) {
	if kind == "" {
		return false, errNoteKind
	}
	return s.b.attempt(kind, noteKey(source), now, window, max)
}

func live(expires, now time.Time) bool { return expires.IsZero() || now.Before(expires) }

type memNotes struct {
	mu       sync.Mutex
	notes    map[[2]string]memNote
	attempts map[[2]string][]time.Time
}

type memNote struct {
	body    []byte
	expires time.Time
}

func (m *memNotes) putNote(kind, key string, body []byte, expires, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.notes == nil {
		m.notes = map[[2]string]memNote{}
	}
	for k, n := range m.notes {
		if k[0] == kind && !live(n.expires, now) {
			delete(m.notes, k)
		}
	}
	m.notes[[2]string{kind, key}] = memNote{body: append([]byte(nil), body...), expires: expires}
	return nil
}

func (m *memNotes) note(kind, key string, now time.Time, take bool) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := [2]string{kind, key}
	n, ok := m.notes[k]
	if !ok {
		return nil, false, nil
	}
	if take || !live(n.expires, now) {
		delete(m.notes, k)
	}
	if !live(n.expires, now) {
		return nil, false, nil
	}
	return n.body, true, nil
}

func (m *memNotes) attempt(kind, source string, now time.Time, window time.Duration, max int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.attempts == nil {
		m.attempts = map[[2]string][]time.Time{}
	}
	for k, times := range m.attempts {
		if k[0] != kind {
			continue
		}
		kept := times[:0]
		for _, at := range times {
			if now.Before(at.Add(window)) {
				kept = append(kept, at)
			}
		}
		if len(kept) == 0 {
			delete(m.attempts, k)
		} else {
			m.attempts[k] = kept
		}
	}
	k := [2]string{kind, source}
	if len(m.attempts[k]) >= max {
		return false, nil
	}
	m.attempts[k] = append(m.attempts[k], now)
	return true, nil
}
