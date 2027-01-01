package pages_test

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
)

var viewers = []string{"ann", "bo"}

func (w *world) as(person, path string) string {
	w.t.Helper()
	got := w.lands(path, "Person", person)
	if got.Code != http.StatusOK {
		w.t.Fatalf("%s answers %s with %d: %s", path, person, got.Code, got.Body)
	}
	return got.Body.String()
}

func (w *world) counts(when string, want, needed int) {
	w.t.Helper()
	says, entry := fmt.Sprintf("Actions %d", want), fmt.Sprintf("Actions %d", needed)
	for _, person := range viewers {
		for _, path := range []string{home, needs, listed, home + "machines"} {
			if menu := textsOf(viewsOf(w.as(person, path))); !slices.Contains(menu, entry) {
				w.t.Errorf("%s the menu of %s says %q to %s, and not %q", when, path, menu, person, entry)
			}
		}
		if heads := headsOf(w.as(person, home)); heads[0] != says {
			w.t.Errorf("%s the heading on Active says %q to %s, and not %q", when, heads[0], person, says)
		}
		if tabs := textsOf(filtersOf(w.as(person, listed))); slices.Contains(tabs, says) != (want != 0) {
			w.t.Errorf("%s the filters say %q to %s, and not %q", when, tabs, person, says)
		}
	}
	if tile := countsOf(w.tiles()["Scriptorium"]); !slices.Contains(tile, entry) {
		w.t.Errorf("%s the tile says %q, and not %q", when, tile, entry)
	}
	all, _ := told[pages.List[pages.FactoryAnswer]](w)(w.answers().Factories(w.t.Context(), 1))
	if got := all.Items[0].Needs; got == nil {
		w.t.Errorf("%s an AI client is not told how many need a person", when)
	} else if *got != want {
		w.t.Errorf("%s an AI client is told that %d need a person, and not %d", when, *got, want)
	}
}

func (w *world) lists(when, id string, want bool) {
	w.t.Helper()
	for _, person := range viewers {
		for _, path := range []string{atNow, needs, filter(engine.InActions)} {
			body := w.as(person, path)
			if path == atNow {
				body = groupOf(body, "Actions")
			}
			if _, there := rowsOf(body)["s-"+id]; there != want {
				w.t.Errorf("%s %s shows %s to %s: %t", when, path, id, person, there)
			}
		}
	}
}

func (w *world) overview() pages.OverviewAnswer {
	w.t.Helper()
	o, _ := told[pages.OverviewAnswer](w)(w.answers().Overview(w.t.Context(), "fac_1", 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1))
	return o
}

func TestAnAnsweredActionIsOnNoPageAndInNoNumberFromTheFirstPageAfterIt(t *testing.T) {
	t.Parallel()
	early := func(t *testing.T) *world { return laid(t, nil) }
	for name, c := range map[string]struct {
		world  func(t *testing.T) *world
		ask    func(w *world)
		form   func(w *world) offered
		answer string
	}{
		"do":                                  {newWorld, func(w *world) { w.asks("sto_1", errand) }, func(w *world) offered { return w.reply("sto_1", "Done") }, "done"},
		"decide":                              {newWorld, func(w *world) { w.asks("sto_1", choosing) }, func(w *world) offered { return w.reply("sto_1", "Choose") }, "1"},
		"allow":                               {newWorld, func(w *world) { w.asks("sto_1", permit) }, func(w *world) offered { return w.reply("sto_1", "Refuse") }, "no"},
		"before the place where stories wait": {early, func(w *world) { w.asks("sto_1", choosing) }, func(w *world) offered { return w.reply("sto_1", "Choose") }, "1"},
		"a gate that asks": {newWorld, func(w *world) {
			w.create("sto_1", engine.Created{Title: "Title of sto_1"})
			w.toPatron("sto_1")
		}, func(w *world) offered { return w.form(needs, "Yes No") }, "yes"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := c.world(t)
			w.source.beat(working(4, "nut"))
			c.ask(w)
			w.asks("sto_2", errand)
			w.lists("before the answer", "sto_1", true)
			w.counts("before the answer", 2, 2)
			old := w.get(listed).Header().Get("ETag")
			if got := w.get(listed, "If-None-Match", old); got.Code != http.StatusNotModified {
				t.Errorf("a page that did not change is answered with %d", got.Code)
			}
			if sent := w.post(c.form(w), "answer", c.answer); sent.Code != http.StatusSeeOther || len(w.source.acts) != 1 {
				t.Fatalf("the answer is answered with %d, and stored is %+v", sent.Code, w.source.acts)
			}
			if got := w.get(listed, "If-None-Match", old); got.Code != http.StatusOK {
				t.Errorf("a page from before the answer is answered with %d", got.Code)
			}
			act := &w.source.acts[0]
			for _, s := range []struct {
				when string
				set  func()
			}{
				{"once it is sent", func() {}},
				{"once a machine has it", func() { act.Handed = true }},
				{"once it is carried out and not read yet", func() { act.Event = uint64(len(w.source.events["fac_1"]) + 1) }},
			} {
				s.set()
				w.lists(s.when, "sto_1", false)
				w.lists(s.when, "sto_2", true)
				w.counts(s.when, 1, 1)
				o := w.overview()
				if slices.ContainsFunc(o.Person.Items, func(l pages.LineAnswer) bool { return l.Story == "sto_1" }) {
					t.Errorf("%s the overview lists it: %+v", s.when, o.Person)
				}
				for _, person := range viewers {
					closed, detail := rowsOf(w.as(person, filter(engine.InWaiting)))["s-sto_1"], w.viewAs(person, filter(engine.InWaiting), "sto_1")
					if whoIn(closed) != "next" || cueIn(closed) != "answered" || !strings.Contains(words(detail), "Answer answered by ann, waits for a machine: ") {
						t.Errorf("%s the filter Waiting has the row %q for %s, opened %q", s.when, words(closed), person, words(detail))
					}
				}
			}
		})
	}
}

func TestAnItemThatAsksTwoPeopleStaysUntilBothAreAnswered(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.People = map[string][]string{"ann": {"patron"}, "bo": {}}
		set.Gates["muse"] = engine.Gate{Person: "patron"}
		inking := set.Workflows["essay"].Steps["inking"]
		inking.Gates = [][]string{{"patron", "muse"}}
		set.Workflows["essay"].Steps["inking"] = inking
	})
	w.source.beat(working(4, "nut"))
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.toInking("sto_1")
	w.work("sto_1")
	w.start("sto_1")
	w.start("sto_1")
	for left := 2; left > 0; left-- {
		var open []offered
		for _, path := range []string{needs, atNow} {
			open = slices.DeleteFunc(forms(w.page(opens(path, "sto_1"))), func(o offered) bool { return o.fields.Get("what") != cloud.ActAnswer })
			if len(open) != left {
				t.Fatalf("with %d questions left %s offers %+v", left, path, open)
			}
		}
		w.lists(fmt.Sprintf("with %d questions left", left), "sto_1", true)
		if tile := countsOf(w.tiles()["Scriptorium"]); !slices.Contains(tile, "Actions 1") || len(w.overview().Person.Items) != left {
			t.Errorf("with %d questions left the tile says %q, and the overview %+v", left, tile, w.overview().Person)
		}
		w.post(open[0], "answer", "yes")
	}
	w.lists("once both are answered", "sto_1", false)
	if tile := countsOf(w.tiles()["Scriptorium"]); !slices.Contains(tile, "Actions 0") {
		t.Errorf("once both are answered the tile says %q", tile)
	}
}

const rowsThere = "[...document.querySelectorAll('tr.row[id^=s-]')].map(r => r.id).join(' ')"

func TestARefusedAnswerPutsTheActionBackInItsPlaceAtTheNextRefresh(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.source.beat(working(4, "nut"))
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.asks(id, choosing)
	}
	d := w.desk(needs + "?open=sto_2")
	d.Run("window.left = true", nil)
	d.Click(".reply button")
	d.Wait("!window.left && window.tick && location.pathname === '" + atNow + "'")
	d.requests()
	d.is("once it was answered", rowsThere+" === 's-sto_1 s-sto_3'")
	for range 3 {
		if got := d.tick(10 * time.Second); got != "changes" {
			t.Errorf("while the answer waits the page asks for %q", got)
		}
	}
	d.change(func() { w.refuse(w.last(), "the shop is closed") })
	if got := d.tick(10 * time.Second); got != "changes content" {
		t.Errorf("after the refusal the page asks for %q", got)
	}
	d.is("after the refusal", rowsThere+" === 's-sto_1 s-sto_2 s-sto_3'")
	d.is("after the refusal", "document.querySelector('[id^=act_]').textContent.includes('was refused and does not count: the shop is closed')")
	d.open(w.itemOf(atNow, "sto_2"))
	d.is("opened after the refusal", "document.querySelector('.reply button')")
}

func TestWithNoPrimeAnAnsweredActionStaysMarkedWithItsAnswerInPlaceOfItsButtons(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	idle := working(7, "attic")
	w.source.beat(idle)
	action := w.asks("sto_1", choosing)
	w.asks("sto_2", errand)
	w.create("sto_3", engine.Created{Title: "Ode"})
	w.toPatron("sto_3")
	d := w.desk(atNow)
	old := w.get(w.itemOf(listed, "sto_1")).Header().Get("ETag")
	w.post(w.reply("sto_1", "Choose"), "option", "3")
	w.post(w.form(needs, "Yes No"), "answer", "yes")
	if got := w.get(w.itemOf(listed, "sto_1"), "If-None-Match", old); got.Code != http.StatusOK {
		t.Errorf("a page from before the answer is answered with %d", got.Code)
	}
	answers := map[string]string{"sto_1": fmt.Sprintf("answer action %d, Which ink: 3: Red", action), "sto_3": "answer yes"}
	marked := func(when string) {
		t.Helper()
		w.counts(when, 3, 1)
		for id, says := range answers {
			w.lists(when, id, true)
			for _, person := range viewers {
				for _, path := range []string{atNow, needs, listed} {
					closed, detail := rowsOf(w.as(person, path))["s-"+id], w.viewAs(person, path, id)
					if whoIn(closed) != "next" || cueIn(closed) != "answered" || !strings.Contains(words(detail), "Answer answered by ann, waits for a machine: "+says) {
						t.Errorf("%s the row of %s on %s is %q for %s, opened %q", when, id, path, words(closed), person, words(detail))
					}
					if !strings.Contains(words(detail), "ann asked: "+says) || strings.Contains(detail, `value="reply"`) || strings.Contains(detail, `value="answer"`) {
						t.Errorf("%s %s opens %s for %s without its answer, or with a form for one:\n%s", when, path, id, person, words(detail))
					}
				}
				story := w.as(person, listed+"/"+id)
				if !strings.Contains(words(story), "ann asked: "+says) || strings.Contains(story, `value="reply"`) || strings.Contains(story, `value="answer"`) {
					t.Errorf("%s the page of %s does not show %s its answer, or has a form for one:\n%s", when, id, person, words(story))
				}
			}
		}
	}
	refreshes := func(prime bool, rows string) {
		t.Helper()
		d.change(func() {
			if w.source.hosts, w.source.seen = []cloud.Host{idle}, []cloud.Host{idle}; prime {
				all := []cloud.Host{idle, working(4, "nut")}
				w.source.hosts, w.source.seen = all, all
			}
		})
		if got := d.tick(10 * time.Second); got != "changes content,menu" {
			t.Errorf("once a machine is prime: %t, the page asks for %q", prime, got)
		}
		d.is(fmt.Sprintf("a machine is prime: %t", prime), rowsThere+" === '"+rows+"'")
	}
	const checks = "1 of 2 passed, patron waits for a machine to take the answer of ann"
	marked("with no prime")
	refreshes(true, "s-sto_2 s-sto_3")
	w.has("the row of an answered story in Next", words(rowsOf(groupOf(w.page(atNow), "Next"))["s-sto_3"]), "next answered")
	w.has("the view of an answered story in Next", w.openedAt(atNow, "sto_3"), "Answer answered by ann, waits for a machine: answer yes")
	for id := range answers {
		w.lists("with a prime", id, false)
	}
	w.counts("with a prime", 1, 1)
	w.checked("with a prime", "sto_3", checks)
	refreshes(false, "s-sto_2 s-sto_1 s-sto_3")
	d.is("the prime is lost", "document.querySelector('#s-sto_1').querySelector('.standing + .cue').textContent === 'answered'")
	marked("after the prime was lost")
}

func TestAnAnsweredActionWithNoPrimeWaitsNeitherForTheOrchestratorNorForThePerson(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.looksFirst()
	w.source.beat(working(7, "attic"))
	w.asks("sto_1", choosing)
	w.must(w.book.Release(w.asks("sto_2", errand), itsKey, keeper))
	coloured := func(when string, needed int, want bool) {
		t.Helper()
		w.counts(when, 2, needed)
		if tile := w.tiles()["Scriptorium"]; strings.Contains(tile, `<dd class="tone-waiting">1</dd>`) != want {
			t.Errorf("%s Actions on the tile is in amber: %t\n%s", when, !want, tile)
		}
		if entry := between(w.page(home), `/needs"`, "</a>"); strings.Contains(entry, "tone-waiting") != want {
			t.Errorf("%s Actions in the menu is in amber: %t\n%s", when, !want, entry)
		}
	}
	who := func(when, want string, tagged bool) {
		t.Helper()
		w.has(when, words(w.line(needs, "s-sto_1")), want)
		if got := w.openedAt(needs, "s-sto_1"); strings.Contains(got, "who :orchestrator") != tagged || strings.Contains(got, "The first answer counts") != tagged {
			t.Errorf("%s it names the orchestrator: %t: %q", when, !tagged, got)
		}
	}
	coloured("before an answer", 1, true)
	who("before an answer", "Which ink (Title of sto_1) decide orchestrator", true)
	w.post(w.reply("sto_2", "Done"))
	coloured("once the operator answered theirs", 0, false)
	w.post(w.reply("sto_1", "Choose"), "option", "3")
	coloured("once both are answered", 0, false)
	who("once both are answered", "Which ink (Title of sto_1) decide next answered", false)
}

func TestAnAnswerThatIsTakenBackPutsTheActionBackIntoTheListAtOnce(t *testing.T) {
	t.Parallel()
	early := func(t *testing.T) *world { return laid(t, nil) }
	for _, c := range []struct {
		name         string
		world        func(t *testing.T) *world
		taken, began bool
	}{
		{"before a machine has it", newWorld, false, false},
		{"after it was carried out", newWorld, true, false},
		{"before the place where stories wait", early, true, false},
		{"after work began", newWorld, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := c.world(t)
			w.source.beat(working(4, "nut"))
			for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
				w.asks(id, choosing)
			}
			r := w.reader()
			reply := r.answers("sto_2", "1")
			if c.taken {
				w.carries(reply)
			}
			w.lists("once it is answered", "sto_2", false)
			w.counts("once it is answered", 2, 2)
			now := r.Follow(r.sends(opens(needs, reply.ID), "Take back", nil))
			back := func(when string, form bool) {
				t.Helper()
				w.lists(when, "sto_2", true)
				w.counts(when, 3, 3)
				w.equal(when+" Actions", entriesOf(w.page(needs)), "sto_1", "sto_2", "sto_3")
				for _, path := range []string{opens(atNow, "sto_2"), opens(needs, "sto_2"), listed + "/sto_2"} {
					row := w.page(path)
					if aReply.MatchString(row) != form || strings.Contains(words(row), "is being taken back") == form {
						t.Errorf("%s %s has a form for the action: %t\n%s", when, path, !form, words(row))
					}
				}
			}
			if _, there := rowsOf(now.Body)["s-sto_2"]; !there {
				t.Errorf("the first page after the press does not show the action:\n%s", words(now.Body))
			}
			if back("once it was pressed", !c.taken); !c.taken {
				return
			}
			press := w.last()
			if !c.began {
				w.carries(press)
				back("after the prime took it back", true)
				return
			}
			w.start("sto_2")
			_, err := w.book.TakeBack(w.answerOf(reply), "", as(press))
			w.refuses(press, err)
			w.equal("after the prime refused it Actions", entriesOf(w.page(needs)), "sto_1", "sto_3")
			w.counts("after the prime refused it", 2, 2)
			r.lines("after the prime refused it", r.Open(r.base+atNow), "stands : it is too late to take it back: ")
		})
	}
}

func TestAnAnsweredActionLeavesTheListWithoutScriptsOnANarrowScreenInBothThemes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.asks("sto_1", choosing)
	c, _ := w.chromium(home)
	base := originOf(c)
	for _, scheme := range []string{"light", "dark"} {
		c.Look(360, 800, scheme, "reduce")
		for _, prime := range []bool{true, false} {
			at := fmt.Sprintf("%s, with a prime %t:", scheme, prime)
			host := working(7, "attic")
			host.Prime = prime
			w.source.acts = nil
			w.source.beat(host)
			c.Scripts(false)
			c.Open(base + w.itemOf(atNow, "sto_1"))
			c.Wait("document.querySelector('.reply button')")
			c.Click(".reply button")
			c.Wait("location.pathname + location.search === '" + atNow + "' && document.readyState === 'complete'")
			var there bool
			if c.Run("Boolean(document.querySelector('#s-sto_1'))", &there); there == prime {
				t.Errorf("%s the page after the answer shows the action: %t", at, there)
			}
			for _, scripts := range []bool{false, true} {
				c.Scripts(scripts)
				c.Open(base + atNow)
				c.Wait("location.pathname === '" + atNow + "' && document.readyState === 'complete'")
				var seen struct{ Fits, Marked, Form bool }
				c.Run("document.querySelector('#s-sto_1 .standing + .cue')?.textContent === 'answered'", &seen.Marked)
				c.Open(base + needs + "/sto_1")
				c.Wait("location.pathname === '" + needs + "/sto_1' && document.readyState === 'complete'")
				marked := seen.Marked
				c.Run(`({Fits: document.documentElement.scrollWidth <= innerWidth, Form: Boolean(document.querySelector('.reply:not(.message)'))})`, &seen)
				if !seen.Fits || marked == prime || seen.Form {
					t.Errorf("%s with scripts %t the page is %+v", at, scripts, seen)
				}
			}
			c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
			var bad []string
			if c.Run(unreadable, &bad); len(bad) != 0 {
				t.Errorf("%s these are below 4.5:1: %s", at, strings.Join(bad, ", "))
			}
			w.chosen(c, base, needs, scheme, 360)
			var row struct{ Fits, Quiet, Button bool }
			c.Run(`(() => {
				const probe = document.createElement('div');
				probe.style.color = 'var(--muted)';
				document.body.append(probe);
				const muted = getComputedStyle(probe).color;
				probe.remove();
				return {Fits: document.documentElement.scrollWidth <= innerWidth, Quiet: getComputedStyle(document.querySelector('[id^=act_] .title')).color === muted};
			})()`, &row)
			w.chosen(c, base, w.itemOf(needs, w.last().ID), scheme, 360)
			c.Run("Boolean(document.querySelector('form[action$=\"/back\"] button'))", &row.Button)
			if !row.Fits || !row.Quiet || !row.Button {
				t.Errorf("%s the opened answer under Actions is %+v", at, row)
			}
			if c.Run(unreadable, &bad); len(bad) != 0 {
				t.Errorf("%s these are below 4.5:1 under Actions: %s", at, strings.Join(bad, ", "))
			}
		}
	}
}

func TestAnAnswerThatCanBeTakenBackStandsBelowTheOpenActions(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.source.beat(working(4, "nut"))
	action := w.asks("sto_1", choosing)
	w.asks("sto_2", errand)
	w.create("sto_3", engine.Created{Title: "Ode", Category: "verse"})
	question := w.toPatron("sto_3")
	r := w.reader()
	reply := r.answers("sto_1", "2")
	r.sends(needs+"?open=sto_3", "Yes No", url.Values{"answer": {"yes"}})
	verdict := w.last()
	for _, person := range viewers {
		body := w.as(person, needs)
		w.equal("the rows for "+person, entriesOf(body), "sto_2", verdict.ID, reply.ID)
		w.has("the heading for "+person, words(body), "Actions 1 ID ")
		if got := words(rowsOf(body)[reply.ID]); !regexp.MustCompile(fmt.Sprintf(`^%d Which ink \(Title of sto_1\): 2: Blue answered ann \d+[sm]`, action)).MatchString(got) {
			t.Errorf("%s sees the answer as %q", person, got)
		}
		w.has("the answer to a gate", words(rowsOf(body)[verdict.ID]), fmt.Sprintf("%d Ode: patron is asked to pass it: yes answered ann", verdict.For))
		for _, a := range []cloud.Act{reply, verdict} {
			if detail := w.viewAs(person, needs, a.ID); !offersBack(detail, a) || !strings.Contains(detail, listed+"/"+a.About) {
				t.Errorf("the opened row of %s has no button or no link to its story for %s: %s", a.About, person, words(detail))
			}
			w.showsField("the opened row of what was answered", w.viewAs(person, needs, a.ID), "Category", map[string]string{"sto_1": "", "sto_3": "verse"}[a.About])
			for _, path := range []string{atNow, filter(engine.InActions)} {
				if _, there := rowsOf(w.as(person, path))[a.ID]; there {
					t.Errorf("%s has a row for the answer to %s", path, a.About)
				}
			}
		}
	}
	if row := w.viewAs("eve", needs, reply.ID); !strings.Contains(words(row), "ann asked this at") || offersBack(row, reply) {
		t.Errorf("eve, whom the factory does not name, sees %s", words(row))
	}
	w.finish(question, engine.Passed, "", as(verdict))
	w.equal("once a machine took both", entriesOf(w.page(needs)), "sto_2", reply.ID)
}

func TestACarriedOutAnswerKeepsItsRowWhileAGateAsksAPersonAndIsAnswered(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.People = map[string][]string{"ann": {"patron"}}
		idea := set.Workflows["essay"].Steps["idea"]
		idea.Gates = [][]string{{"patron"}}
		set.Workflows["essay"].Steps["idea"] = idea
	})
	w.source.beat(working(4, "nut"))
	w.asks("sto_1", choosing)
	r := w.reader()
	reply := r.answers("sto_1", "2")
	w.carries(reply)
	w.source.acts[0].Event = w.answerOf(reply)
	w.equal("once it was carried out", entriesOf(w.page(needs)), reply.ID)
	w.start("sto_1")
	w.equal("once the gate asks", entriesOf(w.page(needs)), "sto_1", reply.ID)
	r.sends(needs+"?open=sto_1", "Yes No", url.Values{"answer": {"yes"}})
	w.equal("once the gate is answered", entriesOf(w.page(needs)), w.last().ID, reply.ID)
}
