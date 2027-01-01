package hosttest

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func OwnFolder(t *testing.T) (folder string) {
	t.Helper()
	folder = t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", folder)
	return filepath.Join(folder, "satelle")
}

func (w *Trial) LentBy(p *factory.Places) {
	w.Lent = &factory.Lent{Places: p}
}

func (w *Trial) ReadConfig() factory.Config {
	w.T.Helper()
	c, err := w.Config(w.T.Context())
	Must(w.T, err)
	return c
}

func (w *Trial) TakesIn(p *factory.Places, id string, at time.Time) (why string) {
	w.T.Helper()
	Must(w.T, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, Ann))
	if why, _ := w.Room(w.T.Context(), engine.Action{Item: id, Step: "first"}); why != "" {
		return why
	}
	began, err := p.Begins(w.Root, id, at, func() (bool, error) { w.Begin(id, factory.Worker); return true, nil })
	Must(w.T, err)
	if !began {
		return "it has no place"
	}
	return ""
}
