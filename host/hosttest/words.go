package hosttest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/share"
)

var Kiln, Scanner = share.NeedOfWord("kiln"), share.NeedOfWord("scanner")

func (w *Trial) HasKiln(is bool) {
	w.T.Helper()
	at := filepath.Join(filepath.Dir(w.Root), "kiln")
	if is {
		Write(w.T, at, "")
	} else {
		Must(w.T, os.Remove(at))
	}
	Ages(&w.Able, Kiln)
}

func (w *Trial) LacksWords(words ...string) {
	for _, need := range []string{Kiln, Scanner} {
		if slices.Contains(words, need) {
			w.Able.Found[need] = factory.Found{Fault: "it is not here", Until: time.Now().Add(time.Hour)}
		} else {
			w.HoldsAll(need)
		}
	}
	Must(w.T, w.NoteWords())
}

func (w *Trial) Tagged(id string, tags ...string) {
	w.T.Helper()
	r := engine.Revision{ID: Git(w.T, w.Child, "rev-parse", "HEAD")}
	Must(w.T, w.Book.Create(id, engine.Created{Title: id, Repository: "child", Tags: tags, Revision: r}, Ann))
	w.Pushes(id, r.ID)
}

func (w *Trial) ComesTo(id string, kind engine.Kind, gate string) engine.Action {
	w.T.Helper()
	for {
		due, err := w.Book.Due()
		Must(w.T, err)
		i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
		if i < 0 {
			w.T.Fatalf("nothing of %s is due: %+v", id, due)
		}
		a := due[i]
		if a.Kind == kind && a.Gate == gate {
			return a
		}
		Must(w.T, w.Book.Do(a, factory.Satelle, factory.Worker))
		if a.Works() {
			Must(w.T, w.Book.Finish(a.Answer(engine.Passed, ""), factory.Satelle))
		}
	}
}

func (w *Trial) answered(id string) {
	w.T.Helper()
	Must(w.T, w.Book.Finish(w.ComesTo(id, engine.KindCheck, "asked").Answer(engine.Passed, ""), factory.Satelle))
	w.ComesTo(id, engine.KindWait, "")
}

func (w *Trial) CarriedBy(task string, stories ...string) {
	w.T.Helper()
	for _, id := range stories {
		w.answered(id)
	}
	due, err := w.Book.Due()
	Must(w.T, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Kind == engine.KindTask })
	if i < 0 {
		w.T.Fatalf("no task is due: %+v", due)
	}
	due[i].Item = task
	Must(w.T, w.Book.Do(due[i], factory.Satelle, ""))
	r := engine.Revision{ID: Git(w.T, w.Child, "rev-parse", "HEAD")}
	Must(w.T, w.Book.Revise(task, r, factory.Satelle))
	w.Pushes(task, r.ID)
}

func (m *Member) word(name string) (found engine.Trouble) {
	for _, t := range m.OpenTroubles() {
		if strings.HasPrefix(t.Title, share.NeedOfWord(name)) {
			found = t
		}
	}
	return found
}

func (m *Member) BlockedFor(name string, items ...string) {
	m.T.Helper()
	m.Until("one blocker names the word "+name+" and the stories", func() bool {
		found := m.word(name)
		return found.Kind == engine.KindBlocker && found.For == engine.ForOrchestrator && slices.Equal(found.Items, items)
	})
}

func (w *Trial) Rest(items []string) bool {
	return !slices.ContainsFunc(items, func(id string) bool {
		it, err := w.Item(id)
		return err != nil || !it.Rests
	})
}

const KilnIsThere = "#!/bin/sh\ntest -e ../kiln || { echo no kiln here; exit 1; }\n"
