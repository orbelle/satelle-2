package hosttest

import (
	"path/filepath"
	"slices"
	"strings"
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

type Pooled struct {
	*factory.Places
	T    *testing.T
	Now  time.Time
	Busy map[string][]string
	Own  map[string]int
	Low  map[string]bool
	Back map[string]string
	Said []string
	Ends map[string]map[string]time.Time
	Full map[string]int
}

func NewPool(t *testing.T, own map[string]int) *Pooled {
	t.Helper()
	p := &Pooled{Places: &factory.Places{}, T: t, Now: time.Now(), Busy: map[string][]string{}, Own: own}
	p.Places.Tell = func(what string) { p.Said = append(p.Said, what) }
	return p
}

func (p *Pooled) Joined(roots ...string) *Pooled {
	p.T.Helper()
	Must(p.T, p.Joins(roots, p.Now))
	for _, root := range roots {
		p.Speaks(root)
	}
	return p
}

func (p *Pooled) Speaks(root string) {
	p.T.Helper()
	Must(p.T, p.Says(root, func() factory.AtHand {
		return factory.AtHand{Busy: p.Busy[root], Own: p.Own[root], Most: p.Own[root], Ends: p.Ends[root], Short: p.Low[root], Hold: p.Back[root], Less: p.Full[root] != 0, Full: p.Full[root]}
	}, p.Now))
}

func (p *Pooled) Takes(root, item string) bool {
	p.T.Helper()
	began, err := p.Begins(root, item, p.Now, func() (bool, error) { p.Busy[root] = append(p.Busy[root], item); return true, nil })
	Must(p.T, err)
	return began
}

func (p *Pooled) Finishes(root, item string) {
	p.T.Helper()
	p.Busy[root] = slices.DeleteFunc(p.Busy[root], func(id string) bool { return id == item })
	p.Speaks(root)
}

func (p *Pooled) RunEnds(root, item string) bool {
	p.T.Helper()
	passed := p.PassesOn(root, item, p.Now, func() bool { return false })
	if passed {
		p.Busy[root] = slices.DeleteFunc(p.Busy[root], func(id string) bool { return id == item })
	}
	p.Speaks(root)
	return passed
}

func (p *Pooled) HoldsOnly(root string, want ...string) {
	p.T.Helper()
	s, err := factory.ReadSharing()
	Must(p.T, err)
	if !slices.Equal(s.Held[root], want) {
		p.T.Errorf("%s holds %v, and not %v", root, s.Held[root], want)
	}
}

func (p *Pooled) Count() (n int) {
	for _, items := range p.Busy {
		n += len(items)
	}
	return n
}

func (p *Pooled) Has() (number, most int) {
	p.T.Helper()
	s, err := factory.ReadSharing()
	Must(p.T, err)
	return s.Load.Number, s.Load.Most
}

func (p *Pooled) Refused(root, item, want string) {
	p.T.Helper()
	if why := p.May(root, item, p.Now); why == "" || !strings.Contains(why, want) {
		p.T.Errorf("%s is refused a place for %s with %q, and not %q", root, item, why, want)
	}
}
