package integration

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func (m *machine) raises(n int) (ids []string) {
	m.w.t.Helper()
	for i := range n {
		ids = append(ids, m.raise(fmt.Sprintf("story %d", i), fmt.Sprintf("Do it\nmake file-%d made | changed", i)))
	}
	return ids
}

func (w *world) shared(r release, config string, how ...string) (prime, other *machine) {
	w.t.Helper()
	w.serveThePages()
	return w.leads(r, config, how...), w.joins("two", r)
}

func (w *world) leads(r release, config string, how ...string) *machine {
	w.t.Helper()
	m := w.machine("one", r)
	m.makeFactory("trial", map[string]string{"satelle.toml": settings("trial", config)})
	m.works(how...)
	w.await("the first machine is prime", func() bool { return m.status().prime() })
	return m
}

func (w *world) joins(name string, r release) *machine {
	w.t.Helper()
	m := w.machine(name, r)
	m.clones("trial")
	m.works("--device")
	return m
}

func TestSeveralMachinesShareTheStoriesAndOneIsKilled(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	killed, second := w.shared(w.newer, "items = 1\nwork_grace = \"0s\"", "--device")
	third := w.joins("three", w.newer)
	goOn := w.pauses("first")
	ids := killed.raises(6)
	var before standing
	w.await("an agent works on each machine, and the server knows of it", func() bool {
		before = killed.status()
		return before.workers() == 3 && before.Joined.Unsent == 0
	})
	lost, this := "", 0
	for _, h := range before.Joined.Hosts {
		if h.This {
			this = h.ID
		}
		for _, r := range before.Runs {
			if h.This && r.Worker == fmt.Sprintf("host %d", h.ID) {
				lost = r.Item
			}
		}
	}
	if lost == "" {
		t.Fatalf("the first machine works on nothing: %+v", before)
	}

	w.kill(killed.serving)
	testutil.KillUnder(t, killed.home, w.said)
	next := second
	w.await("another machine is prime", func() bool {
		if third.status().prime() {
			next = third
		}
		return next.status().prime()
	})
	goOn()
	w.await("the six stories end", func() bool { return next.ended(ids...) })
	log := next.log()
	w.endedOnce(log, ids...)
	if n := log.times(lost, "started", "first"); n != 2 {
		t.Errorf("the step that the killed machine was in was started %d times", n)
	}

	other := second
	if next == second {
		other = third
	}
	tagged := ids[:2]
	next.ok(append([]string{"story", "tag", "--add", "epic:web"}, tagged...)...)
	w.await("the other machine lists the tag of the ended stories", func() bool {
		var with []string
		for _, s := range other.stories() {
			if slices.Contains(s.Tags, "epic:web") {
				with = append(with, s.ID)
			}
		}
		return slices.Equal(with, tagged)
	})
	for _, query := range []string{"tag=epic%3Aweb", "q=epic:web"} {
		w.await("the server finds the two with "+query, func() bool {
			page := w.open("/f/trial/stories?ended=1&" + query)
			return !slices.ContainsFunc(ids, func(id string) bool {
				return strings.Contains(page, `id="s-`+id+`"`) != slices.Contains(tagged, id)
			})
		})
	}
	w.await("the page of the story shows the tag", func() bool {
		link, found := w.browser.Open(w.server + "/f/trial/stories/" + tagged[0]).Link("epic:web")
		return found && link.Path == "/f/trial/stories" && link.Query().Get("tag") == "epic:web"
	})

	view := fmt.Sprintf("/f/trial/machines/machine-%d", this)
	if done := w.browser.Submit(w.browser.Open(w.server+view+"?remove=1"), view+"/remove", nil); done.Status != http.StatusSeeOther {
		t.Fatalf("the killed machine is not removed: %d\n%s", done.Status, done.Body)
	}
	if left := w.machinesShown(); len(left) != 2 {
		t.Errorf("once it is removed the page Machines lists %v", left)
	}
	w.await("the other machines no longer list it, and the log says who removed it", func() bool {
		return len(other.status().Joined.Hosts) == 2 && slices.ContainsFunc(next.log(), func(e entry) bool {
			return e.Did == "host.removed" && e.Actor == "ann"
		})
	})
	killed.ok("join", "--as", "lead", "--no-service")
	killed.serve()
	w.await("it is back once it has joined", func() bool {
		return len(other.status().Joined.Hosts) == 3 && len(w.machinesShown()) == 3
	})
}
