package hosttest

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const Week = 7 * 24 * time.Hour

func (w *Trial) RecordsLeft() (all []*factory.Left) {
	w.T.Helper()
	entries, err := os.ReadDir(filepath.Dir(w.LeftFile("")))
	Must(w.T, err)
	for _, e := range entries {
		if filepath.Ext(e.Name()) != factory.LeftEnd {
			continue
		}
		l, err := factory.ReadLeft(filepath.Join(filepath.Dir(w.LeftFile("")), e.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		Must(w.T, err)
		all = append(all, l)
	}
	return all
}

func (w *Trial) AgesLeft() {
	w.T.Helper()
	for _, l := range w.RecordsLeft() {
		l.Began = l.Began.Add(-Week)
		Must(w.T, l.Write())
	}
}

func (w *Trial) DropsLeft(after time.Duration) (said []string) {
	w.T.Helper()
	return w.DropsLeftAt(time.Now().Add(after))
}

func (w *Trial) DropsLeftAt(now time.Time) (said []string) {
	w.T.Helper()
	w.DropLeft(w.T.Context(), now, func(s string) { said = append(said, s) })
	return said
}

func (w *Trial) AsksIn(program, dir string) string {
	w.T.Helper()
	r := w.AskAgent(w.T.Context(), factory.Agent{Program: program, Limit: engine.Duration(time.Minute)}, factory.AgentSession{ID: factory.NewUUID(), Dir: dir, Prompt: factory.Question}, nil)
	if r.Verdict != engine.Passed {
		w.T.Fatalf("%+v", r)
	}
	return r.Session
}
