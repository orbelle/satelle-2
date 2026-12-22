package host

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
)

func (w *trial) worded(title string) string {
	w.t.Helper()
	file := filepath.Join(w.t.TempDir(), "story.toml")
	write(w.t, file, "title = \""+title+"\"\nrepository = \"child\"\n")
	return file
}

func TestAC4AStoryIsKeptInAnOutageAndCarriedOutOnce(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	a, b := s.pair()
	a.serve()
	a.says("this host is prime under number")
	b.serve()
	b.says("and this host stands by")
	a.raise("sto_there")
	a.until("it ends", func() bool { return a.ended("sto_there") })
	a.sentAll()
	a.cutOff()
	b.cutOff()
	var away Away
	if err := a.MayChange(t.Context(), "story new"); !errors.As(err, &away) || !away.Since.Equal(a.at().Away) {
		t.Fatalf("AC4: within the lease a story is not kept: %v", err)
	}
	must(t, a.MayChange(t.Context(), "move"))
	holds(t, b.MayChange(t.Context(), "story new"), "story new is refused here")
	id, err := a.KeepStory(t.Context(), a.worded("one"), ann)
	must(t, err)
	must(t, a.KeepWords(t.Context(), id, a.worded("two"), ann))
	must(t, a.KeepWords(t.Context(), "sto_there", a.worded("three"), ann))
	if err := a.KeepWords(t.Context(), "sto_none", a.worded("x"), ann); err == nil {
		t.Error("AC4: the words of a story that is not there are kept")
	}
	now, err := a.Status(t.Context())
	must(t, err)
	if !slices.ContainsFunc(now.Waits, func(l Line) bool {
		return l.Item == id && l.Title == "two" && strings.Contains(l.What, "waits for the server")
	}) {
		t.Errorf("AC4: status does not show what is kept: %+v", now.Waits)
	}
	if _, err := a.item(id); err == nil {
		t.Fatal("AC4: the story is in the ledger before the server answers")
	}
	s.passes(time.Hour, a, b)
	holds(t, a.MayChange(t.Context(), "move"), "move is refused here")
	a.cut.Store(false)
	b.cut.Store(false)
	b.until("the other machine has the story", func() bool { return b.ended(id) })
	if it, err := b.item(id); err != nil || it.Title != "two" {
		t.Errorf("AC4: it says %q: %v", it.Title, err)
	}
	b.until("the refusal is recorded", func() bool {
		list, err := b.missed()
		return err == nil && len(list) == 1 && list[0].Item == "sto_there"
	})
	if list, err := a.keptStories(); err != nil || len(list) != 0 {
		t.Errorf("AC4: it is still kept: %+v %v", list, err)
	}

	w := newSmall(t)
	w.apply()
	must(t, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, ann))
	id, err = w.KeepStory(t.Context(), w.worded("new"), ann)
	must(t, err)
	must(t, w.KeepWords(t.Context(), "sto_1", w.worded("other words"), ann))
	files := map[string][]byte{}
	for _, of := range []string{id, "sto_1"} {
		data, err := os.ReadFile(w.keptFile(of))
		must(t, err)
		files[of] = data
	}
	must(t, w.carryOutKept())
	for of, data := range files {
		write(t, w.keptFile(of), string(data))
	}
	must(t, w.carryOutKept())
	events, err := w.store.Read(0)
	must(t, err)
	if got := append(operations(events, id), operations(events, "sto_1")...); !slices.Equal(got, []string{engine.OpCreated, engine.OpCreated, engine.OpReworded}) {
		t.Errorf("AC4: after a crash the ledger holds %v", got)
	}
	if list, _ := w.missed(); len(list) != 0 || exists(w.keptFile(id)) {
		t.Errorf("AC4: after a crash it is refused or kept: %+v", list)
	}
}

func TestAC4AnOldOutageKeepsNothingWaitingWhenServeDoesNotRun(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	a, _ := s.pair()
	a.cut.Store(true)
	gone := time.Now().Add(-time.Hour)
	must(t, a.setJoined(func(j *joined) *joined {
		j.Away = gone
		j.Hosts = []cloud.Host{{ID: 1, Machine: "nuc", This: true, Prime: true}, {ID: 2, Machine: "attic"}}
		return j
	}))
	var away Away
	if err := a.MayChange(t.Context(), "story revise"); !errors.As(err, &away) || !away.Since.Equal(gone) {
		t.Errorf("AC4: with the server away the story is not kept: %v", err)
	}
	a.cut.Store(false)
	err := a.MayChange(t.Context(), "story revise")
	if holds(t, err, "no host is prime now"); errors.As(err, &away) {
		t.Errorf("AC4: the server answers, and the story is kept: %v", err)
	}
}
