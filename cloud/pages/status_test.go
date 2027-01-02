package pages_test

import (
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	standing    = home + "status"
	unmovedOnes = "unmoved"
)

var (
	aDot   = regexp.MustCompile(`<span class="dot (tone-[a-z]+)" role="img" aria-label="([^"]*)"`)
	aBadge = regexp.MustCompile(`<span class="chip kv-state (tone-[a-z]+)"><b>state</b>:([^<]*)</span>`)
)

func markOf(row string) (dot, badge string) {
	if m := aDot.FindStringSubmatch(row); m != nil {
		dot = m[1] + " " + m[2]
	}
	if m := aBadge.FindStringSubmatch(row); m != nil {
		badge = m[1] + " " + m[2]
	}
	return dot, badge
}

func (w *world) dotted(key, dot, want string) {
	w.t.Helper()
	row := w.line(standing, key)
	if got, _ := markOf(row); got != dot || words(row) != want {
		w.t.Errorf("%s has the dot %q and says %q, and not %q and %q", key, got, words(row), dot, want)
	}
}

func TestStatusShowsEachMachineAndThenEachAgentWithWhatItCanDo(t *testing.T) {
	t.Parallel()
	w := busy(t)
	w.source.hosts[0].Seen = time.Now().Add(-2*time.Hour - 10*time.Minute - 10*time.Second)
	until := time.Now().Add(26 * time.Hour)
	agent := func(name, state string) cloud.Agent {
		a := cloud.Agent{Name: name, Program: "quill", Model: "goose", State: state, Checked: beaten}
		if state == cloud.AtLimit {
			a.Until = until
		}
		return a
	}
	hosts := w.source.hosts
	hosts[0].Machine, hosts[1].Machine = "ann-nut", "ann-attic"
	hosts[0].Offer = offers("2.3.32", "0123abcd", 3, 6, "")
	hosts[0].Agents = []cloud.Agent{agent("scribe", cloud.Working), agent("critic", cloud.Working), agent("spare", cloud.Unchecked), agent("grumbler", cloud.AtLimit)}
	hosts[1].Agents = []cloud.Agent{agent("scribe", cloud.Working), agent("critic", cloud.Unchecked), agent("spare", cloud.Unchecked), agent("grumbler", cloud.AtLimit)}
	checked := words(between(w.line(standing, "agent-scribe"), `<td class="updated">`, "</td>"))
	if shortAge.FindString(" "+checked) == "" {
		t.Errorf("an agent does not say when it was last checked: %q", checked)
	}
	body := w.page(standing)
	w.equal("the lists", headsOf(body), "Machines 2", "Agents 4")
	w.equal("the rows", entriesOf(body), "machine-4", "machine-7", "agent-grumbler", "agent-scribe", "agent-critic", "agent-spare")
	w.dotted("machine-4", "tone-running seen", "m4 ann-nut version :2.3.32 lead :active check :unchecked role :lead workflow :all █ ░░░░░ 1 / 6 2h 10m")
	w.equal("the places in the column", []string{placesIn(rowsOf(body)["machine-4"]), placesIn(rowsOf(body)["machine-7"])}, "█ ░░░░░ 1 / 6", "░░ 0 / 2")
	w.dotted("machine-7", "tone-running seen", "m7 ann-attic version :2.3.32 check :unchecked role :worker workflow :all ░░ 0 / 2 3h 4m")
	w.dotted("agent-scribe", "tone-running works", "scribe state :works machine :m4 machine :m7 program :quill model :goose "+checked)
	w.dotted("agent-critic", "tone-waiting works on some", "critic state :works on some machine :m4 machine :m7 program :quill model :goose "+checked)
	w.dotted("agent-spare", "tone-parked not checked yet", "spare state :not checked yet machine :m4 machine :m7 program :quill model :goose "+checked)
	if got, want := words(w.line(standing, "agent-grumbler")), "grumbler state :at its limit until :"+until.UTC().Format("2 Jan 15:04")+" UTC machine :m4 machine :m7 program :quill model :goose "+checked; got != want {
		t.Errorf("an agent at its limit says %q, and not %q", got, want)
	}
	if strings.Contains(between(body, `<div class="entries">`, `<nav class="labels"`), `method="post"`) {
		t.Error("Status has a form that sets something")
	}
	w.source.hosts = nil
	w.shows(standing, "Machines 0 No machine has been seen yet. Agents 0 No agent is known yet.")
}

func TestWhatIsNotSeenOrCannotWorkStandsFirstOnStatusWithItsMark(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first, last := working(4, "home"), working(5, "nut")
	gone := func(h *cloud.Host) { h.Gone, h.Serves = true, false }
	unable := func(h *cloud.Host) { h.Offer = offertest.Of(`{"items":2,"cannot":"the commit is away"}`) }
	lacks := func(h *cloud.Host) {
		h.Offer = offers("2.3.32", "0123abcd", 12, 12, `,"lacks":{"tool quill":"it is not installed"}`)
	}
	marked := func(when, key, want string) {
		t.Helper()
		dot, badge := markOf(w.line(standing, key))
		if dot != want || badge != want {
			t.Errorf("%s: Status marks it with %q and %q, and not %q", when, dot, badge, want)
		}
	}
	for _, c := range []struct {
		when, with, alone string
		change            func(h *cloud.Host)
	}{
		{"gone", "tone-waiting no answer", "tone-held no answer", gone},
		{"unable", "tone-waiting cannot work", "tone-held cannot work", unable},
		{"with no serve", "tone-waiting not serving", "tone-held not serving", func(h *cloud.Host) { h.Serves = false }},
		{"without a program", "tone-waiting lacks something", "tone-held lacks something", lacks},
	} {
		h := last
		c.change(&h)
		w.source.hosts = []cloud.Host{first, h}
		w.equal(c.when, entriesOf(w.page(standing)), "machine-5", "machine-4")
		marked(c.when+" beside another", "machine-5", c.with)
		w.source.hosts = []cloud.Host{h}
		marked(c.when+" alone", "machine-5", c.alone)
	}

	short, off, away := working(7, "attic"), working(9, "shed"), working(11, "loft")
	lacks(&short)
	gone(&off)
	off.Offer = offers("2.3.32", "0123abcd", 12, 12, `,"stops":true`)
	gone(&away)
	w.source.hosts = []cloud.Host{first, short, off, away}
	w.equal("what is not seen is before what lacks something", entriesOf(w.page(standing)), "machine-9", "machine-11", "machine-7", "machine-4")
	if dot, badge := markOf(w.line(standing, "machine-9")); dot != "tone-parked switched off" || badge != dot {
		t.Errorf("a machine that was switched off has the marks %q and %q", dot, badge)
	}

	agent := func(name, fallback, state string) cloud.Agent {
		a := cloud.Agent{Name: name, Program: "quill", Model: "goose", Fallback: fallback, State: state, Checked: beaten}
		if state == cloud.AtLimit {
			a.Until = time.Now().Add(time.Hour)
		}
		return a
	}
	spare := agent("spare", "", cloud.Working)
	w = newWorld(t)
	for _, c := range []struct {
		when, want string
		scribe     cloud.Agent
	}{
		{"at its limit with a stand-in", "tone-parked at its limit", agent("scribe", "spare", cloud.AtLimit)},
		{"at its limit with none", "tone-held at its limit", agent("scribe", "", cloud.AtLimit)},
		{"out of reach with a stand-in", "tone-waiting unreachable", agent("scribe", "spare", cloud.Failing)},
		{"out of reach with none", "tone-held unreachable", agent("scribe", "", cloud.Failing)},
	} {
		first, second := working(4, "home"), working(5, "nut")
		first.Agents = []cloud.Agent{spare, c.scribe}
		w.source.hosts = []cloud.Host{first}
		w.equal(c.when, entriesOf(w.page(standing)), "machine-4", "agent-scribe", "agent-spare")
		marked(c.when, "agent-scribe", c.want)
		if shown := strings.Contains(words(w.line(standing, "agent-scribe")), " until :"); shown != (c.scribe.State == cloud.AtLimit) {
			t.Errorf("%s: it says until when: %t", c.when, shown)
		}
		second.Agents = []cloud.Agent{spare, agent("scribe", "", cloud.Working)}
		w.source.hosts = []cloud.Host{first, second}
		w.equal(c.when+" on one of two machines", entriesOf(w.page(standing)), "machine-4", "machine-5", "agent-spare", "agent-scribe")
		w.has(c.when+" on one of two machines", words(w.line(standing, "agent-scribe")), "scribe state :works on some machine :m4 machine :m5")
	}
}

func TestARowOfStatusOpensAsOnThePageOfItsKind(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := busy(t)
		if got, want := w.openedAt(standing, "agent-scribe"), w.openedAt(home+"agents", "agent-scribe"); got != want || got == "" {
			t.Errorf("an agent opens on Status as %q, and on its page as %q", got, want)
		}
		w.source.hosts[0].Machine, w.source.hosts[1].Machine = "ann-nut", "ann-attic"
		detail := w.viewed(standing, "machine-4")
		w.showsField("under its short name", detail, "Name", "ann-nut")
		time.Sleep(time.Hour)
	})
}

func itemsOf(body string) string {
	return between(body, `<section class="panel" id="progress">`, "</section>")
}

func TestStatusAndAnItemSayWhatMovesItAndSinceWhenItCameNoNearer(t *testing.T) {
	t.Parallel()
	ago := 50 * time.Hour
	w := newWorldAt(t, func() time.Time { return time.Now().Add(-ago) })
	older := working(4, "home")
	older.Version, older.Offer = "2.3.1", offertest.Of(`{"items":2}`)
	w.source.hosts = []cloud.Host{older}
	w.equal("with no item", []string{words(itemsOf(w.page(standing)))}, "Items Not ended 0 Nothing moves 0")
	w.create("sto_1", engine.Created{Title: "Ode"})
	var came time.Time
	w.book.View(func(_ engine.Applied, state engine.State) { came = state.Items["sto_1"].Entered })
	ago = 3 * time.Hour
	w.create("sto_2", engine.Created{Title: "Elegy"})
	w.create("sto_3", engine.Created{Title: "Haiku"})
	w.must(w.book.Pause("sto_1", "", time.Now().Add(time.Hour), "no paper", keeper))

	body := itemsOf(w.page(standing))
	w.has("while all are moved", words(body), "Not ended 3 Longest no nearer to its end Ode 2d 2h Nothing moves 0")
	if strings.Contains(body, "tone-held") || strings.Contains(body, "fault") {
		t.Errorf("no item without a mover is marked as a fault:\n%s", body)
	}
	w.has("the longest", body, `<a href="`+listed+`/sto_1">Ode</a>`)
	w.shows(filter(unmovedOnes), "Nothing moves 0", "Nothing fits.")

	w.must(w.book.Pause("sto_2", "", time.Time{}, "no ink", keeper))
	w.must(w.book.Pause("sto_3", "sto_2", time.Time{}, "the same ink", keeper))
	ago = time.Hour
	w.must(w.book.Unpause("sto_1", "there is paper", keeper))
	w.must(w.book.Pause("sto_1", "", time.Now().Add(time.Hour), "no light", keeper))
	body = itemsOf(w.page(standing))
	w.has("with two that nothing moves", words(body), "Not ended 3 Longest no nearer to its end Ode 2d 2h Nothing moves 2 This is a fault: ")
	w.has("with two that nothing moves", body, `<dd class="tone-held"><a href="`+filter(unmovedOnes)+`">2</a>`)
	list := w.page(filter(unmovedOnes))
	w.equal("the list of those that nothing moves", entriesOf(list), "sto_2", "sto_3")
	w.has("the list of those that nothing moves", words(list), "All 3", "Nothing moves 2")

	w.showsField("an item on hold until a time", w.page(listed+"/sto_1"), "No nearer to its end since", came.UTC().Format("2006-01-02 15:04")+" UTC")
	w.has("an item on hold until a time", words(w.page(listed+"/sto_1")), "Moves it next it goes on at ")
	w.showsField("an item that nothing moves", w.page(listed+"/sto_2"), "Moves it next", "nothing moves it: its hold has neither a time nor an item")
	detail := w.page(listed + "/sto_3")
	w.has("an item that waits for another", words(detail), "Moves it next it waits for sto_2, which is on hold at idea Elegy")
	w.has("an item that waits for another", between(detail, "<dt>Moves it next</dt>", "</dd>"), `<a href="`+listed+`/sto_2">Elegy</a>`)
	w.must(w.book.Move("sto_2", "binned", "", "no", patron))
	w.hides(listed+"/sto_2", "Moves it next", "No nearer to its end since")
}
