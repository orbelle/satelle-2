package hosttest

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/share"
)

func (w *Trial) NothingStarts() (found engine.Trouble) {
	for _, t := range w.OpenTroubles() {
		if t.Key == query.TroubleStandstill {
			return t
		}
	}
	return found
}

func (fl *Fleet) StartsNothing(members ...*Member) {
	for _, m := range members {
		for i := range fl.Hosts {
			m.GaveBack.Store(share.Refusal{Worker: cloud.Host{ID: int64(i + 1)}.Worker()}, share.Back{Until: time.Now().Add(time.Hour), Why: "the press is jammed"})
		}
	}
}

func (s *Site) Standing(n int, after string) *Fleet {
	s.T.Helper()
	s.Grace = "standstill_after = \"" + after + "\"\n"
	fl := s.Fleet(n, "", nil, nil)
	fl.Ready()
	fl.StartsNothing(fl.Hosts...)
	return fl
}

func (m *Member) When(operation, says string) (all []time.Time) {
	m.T.Helper()
	for _, e := range m.Events0() {
		if e.Operation == operation && strings.Contains(e.Evidence, says) {
			at, err := time.Parse(time.RFC3339Nano, e.At)
			Must(m.T, err)
			all = append(all, at)
		}
	}
	return all
}

func (m *Member) LedBySatelle() (all []engine.Led) {
	m.T.Helper()
	for _, e := range m.LedTo() {
		var l engine.Led
		Must(m.T, json.Unmarshal([]byte(e.Evidence), &l))
		if e.Actor != factory.Satelle.Name {
			m.T.Errorf("the lead was moved by %s", e.Actor)
		}
		all = append(all, l)
	}
	return all
}
