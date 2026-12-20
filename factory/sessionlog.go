package factory

import (
	"encoding/json"
	"errors"
	"fmt"
)

const OpSessionLogStored = "session.log.stored"

type SessionLog struct {
	Session  string `json:"session"`
	Epoch    uint64 `json:"epoch"`
	Log      string `json:"log"`
	Bytes    int    `json:"bytes"`
	Dropped  int64  `json:"dropped,omitempty"`
	Withheld string `json:"withheld,omitempty"`
}

func (s *State) SessionLogOf(id string, epoch uint64) (SessionLog, bool) {
	for _, e := range s.ItemEvents(id) {
		if e.Operation != OpSessionLogStored {
			continue
		}
		var l SessionLog
		if json.Unmarshal([]byte(e.Evidence), &l) == nil && l.Epoch == epoch && l.Log != "" {
			return l, true
		}
	}
	return SessionLog{}, false
}

func (f *Factory) RecordSessionLog(id string, l SessionLog) error {
	return f.update(func(s *State) error {
		if l.Epoch == 0 || l.Log == "" || l.Session == "" {
			return errors.New("a session log names its session, epoch and blob")
		}
		it := s.Items[id]
		if it == nil {
			return fmt.Errorf("no item %s in the ledger", id)
		}
		if l.Epoch > it.Epoch {
			return fmt.Errorf("%s has had no epoch %d", id, l.Epoch)
		}
		if _, ok := s.SessionLogOf(id, l.Epoch); ok {
			return nil
		}
		s.record("satelle", OpSessionLogStored, id, it.Station, mustJSON(l))
		return nil
	})
}
