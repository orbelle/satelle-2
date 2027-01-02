package cloud

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

const (
	SessionMost  = 2048
	SessionsPage = 100
	sessionID    = 200
)

type SessionChange struct {
	Kind  string    `json:"kind"`
	Count int64     `json:"count"`
	Last  time.Time `json:"last"`
}

type SessionRecord struct {
	ID          string          `json:"id"`
	Program     string          `json:"program"`
	Started     time.Time       `json:"started"`
	Last        time.Time       `json:"last"`
	Ended       time.Time       `json:"ended,omitzero"`
	Named       []string        `json:"named,omitempty"`
	Changes     []SessionChange `json:"changes,omitempty"`
	Log         string          `json:"log,omitempty"`
	Fingerprint string          `json:"fingerprint,omitempty"`
	Until       time.Time       `json:"until"`
}

type Session struct {
	SessionRecord
	Machine string `json:"machine"`
	Person  string `json:"person"`
}

type SessionAnswer struct {
	N    int    `json:"n"`
	ID   string `json:"id,omitempty"`
	Kept bool   `json:"kept"`
	Why  string `json:"why,omitempty"`
}

type SessionList struct {
	Sessions []Session `json:"sessions"`
	Next     string    `json:"next,omitempty"`
}

func (s SessionRecord) Unnamed() bool { return len(s.Changes) != 0 && len(s.Named) == 0 }

func ReadSession(raw []byte) (s SessionRecord, err error) {
	if len(raw) > SessionMost {
		return SessionRecord{ID: idIn(raw)}, fmt.Errorf("the record has %d bytes, and at most %d are taken", len(raw), SessionMost)
	}
	in := json.NewDecoder(bytes.NewReader(raw))
	in.DisallowUnknownFields()
	err = in.Decode(&s)
	if _, more := in.Token(); err == nil && more != io.EOF {
		err = errors.New("more follows")
	}
	if err != nil {
		return SessionRecord{ID: idIn(raw)}, errors.New("the record has a field that a record does not have, or one that cannot be read")
	}
	why := ""
	switch {
	case s.ID == "":
		why = "the record has no id"
	case shownID(s.ID) == "":
		why = fmt.Sprintf("the id of the record has more than %d characters", sessionID)
	case s.Program == "":
		why = "the record names no program"
	case !dated(s.Started) || !dated(s.Last) || !dated(s.Until):
		why = "the record lacks started, last or until"
	case !s.Ended.IsZero() && !dated(s.Ended):
		why = "the record has an end that is no time"
	}
	for _, c := range s.Changes {
		if why == "" && (c.Kind == "" || c.Count < 1 || !dated(c.Last)) {
			why = "a change of the record lacks its kind, its count or its last time"
		}
	}
	if why != "" {
		return SessionRecord{ID: shownID(s.ID)}, errors.New(why)
	}
	return s, nil
}

func dated(at time.Time) bool { return at.Year() >= 1970 && at.Year() <= 9999 }

func idIn(raw []byte) string {
	var named struct {
		ID string `json:"id"`
	}
	json.Unmarshal(raw, &named)
	return shownID(named.ID)
}

func shownID(id string) string {
	if len([]rune(id)) > sessionID {
		return ""
	}
	return id
}
