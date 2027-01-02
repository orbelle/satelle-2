package pages_test

import (
	"cmp"
	"encoding/json"
	"fmt"
	"html"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

const plants = home + "machines"

func (w *world) crammed() {
	w.t.Helper()
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.create("sto_3", engine.Created{Title: "Haiku", Tags: []string{"after:sto_1"}})
	w.create("sto_4", engine.Created{Title: "Ballad"})
	w.passes("sto_1", "", "")
	w.passes("sto_3", "above", "it is short")
	w.finish(w.start("sto_4"), engine.Failed, "three are enough", machine)
	w.must(w.book.Note(engine.OpParallel, "", engine.Pace{Number: 2, Limit: 6, History: 6, By: engine.ByLoad, Reason: "the machine is hot"}, machine))
	if o := w.overview(); o.Full == nil || o.Above.Total != 1 || o.Intake == "" {
		w.t.Fatalf("the backlog is not full, or nothing was let in above its limit: %+v", o)
	}
}

func TestTheLoadOnMachinesIsOnlyTheBarsOfTheGroups(t *testing.T) {
	t.Parallel()
	w := walled(t, func(set *engine.Set) { set.Waiting = &engine.Waiting{Min: 9, Max: 9, Last: 1, Window: 1} })
	w.crammed()
	for _, path := range []string{plants, plants + "?above=1"} {
		if got, want := words(between(w.page(path), "<h2>Load</h2>", "</section>")), "Now 24 h Average Max Atelier 0 0 0"; got != want {
			t.Errorf("%s shows as the load %q, and not %q", path, got, want)
		}
		w.hides(path, "three are enough", "waiting for room", "ready to start", "to start, and at most", "hard limit", "the machine is hot", "above the limit", "Haiku", "sto_3")
	}
	w = newWorld(t)
	w.apply(inGroups([2]int{}))
	if got, want := words(between(w.page(plants), "<h2>Load</h2>", "</section>")), "The workflows name no groups."; got != want {
		t.Errorf("without groups the load is %q, and not %q", got, want)
	}
}

func TestMachinesListsEachMachineWithItsAliasInARowThatOpens(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.Workflows["quick"] = engine.Workflow{Name: "quick", Start: "sweep", Steps: map[string]engine.Step{"sweep": {Command: "sweep", NoPlace: true, Pass: "swept"}, "swept": {End: true}}}
	})
	host := func(id int64, name, short string) cloud.Host {
		return cloud.Host{ID: id, Machine: name, Prime: id == 4, Serves: true, Seen: beaten, Offer: offers("2.3.32", "0123abcd", 3, 6, fmt.Sprintf(`,"short":%q`, short))}
	}
	w.source.hosts = []cloud.Host{host(4, "omarchy-ann-nut", "home"), host(5, "omarchy-ann-agents", ""), host(6, "omarchy-ann-shed", "den"), host(7, "omarchy-ann-barn", "den"), host(8, "omarchy-ann-loft", "omarchy-ann-loft")}
	w.source.hosts[0].Principal, w.source.hosts[1].Principal, w.source.hosts[1].Does = "ann", "bo", staff.Own
	for _, h := range w.source.hosts {
		id := fmt.Sprintf("sto_%d", h.ID)
		w.create(id, engine.Created{Title: id})
		w.must(w.book.Do(w.next(id), machine, h.Worker()))
	}
	w.create("sto_quick", engine.Created{Title: "a quick one", Workflow: "quick"})
	w.must(w.book.Do(w.next("sto_quick"), machine, "host 4"))

	body := w.page(plants)
	if got := placesIn(rowsOf(body)["machine-4"]); got != "█ ░░░░░ 1 / 6" {
		t.Errorf("beside a run without a place the places taken are %q", got)
	}
	w.has("the machine with a run without a place", words(w.opened("machine-4")), "sto_4", "a quick one")
	if got, want := words(between(body, "<thead>", "</thead>")), "ID Title Load Updated"; got != want {
		t.Errorf("the columns are %q, and not %q", got, want)
	}
	w.has("the opened machine without an alias", words(w.opened("machine-5")), "omarchy-ann-agents")
	active := w.page(home)
	for _, c := range []struct{ key, name, alias, shows string }{
		{"machine-4", "omarchy-ann-nut", "home", "version :2.3.32 lead :active check :unchecked role :lead workflow :all"}, {"machine-5", "omarchy-ann-agents", "m5", "version :2.3.32 check :unchecked does :own role :worker workflow :all"}, {"machine-6", "omarchy-ann-shed", "—", "version :2.3.32 check :unchecked role :worker workflow :all"},
		{"machine-7", "omarchy-ann-barn", "—", "version :2.3.32 check :unchecked role :worker workflow :all"}, {"machine-8", "omarchy-ann-loft", "omarchy-ann-loft", "version :2.3.32 check :unchecked role :worker workflow :all"},
	} {
		row := rowsOf(body)[c.key]
		number := strings.Replace(c.key, "machine-", "m", 1)
		alias := "alias :" + c.alias + " "
		if c.alias == "—" || c.alias == number {
			alias = ""
		}
		if got := words(row); !strings.HasPrefix(got, number+" "+c.name+" "+alias+c.shows+" ") || strings.Contains(got, "takes") || strings.Contains(got, "of ann") || strings.Contains(got, "of bo") {
			t.Errorf("the row of %s says %q, and not its number, its name, the alias %s and %s, without whose it is", c.name, got, c.alias, c.shows)
		}
		id := strings.TrimPrefix(c.key, "machine-")
		at := c.alias
		if at == "—" {
			at = c.name
		}
		if who := whoIn(rowsOf(active)["s-sto_"+id]); !strings.HasSuffix(who, "@"+at) {
			t.Errorf("Active says %q of the work on %s, and not @ %s", who, c.name, at)
		}
	}
	for key, row := range rowsOf(body) {
		if n := len(regexp.MustCompile(`<(button|input|select|textarea|form)\b`).FindAllString(row, -1)); n != 0 || len(aTitle.FindAllString(row, -1)) != 1 {
			t.Errorf("the closed row %s holds %d controls, and not only the name that leads to it: %s", key, n, row)
		}
	}
	w.has("an opened machine", w.openedAt(plants, "machine-4"), "Running settings", "State ", "Load ")
}

func listsRoles(set *engine.Set) {
	set.CanRun = &engine.CanRun{Roles: []string{"orchestrator", "worker", "tester"}, Workflows: map[string][]string{"worker": slices.Sorted(maps.Keys(set.Workflows))}, Gates: map[string][]string{"tester": {"critic"}}}
}

func running(roles string) offertest.Received {
	return offertest.Of(`{"items":1,"can_run":[` + roles + `]}`)
}

var aState = regexp.MustCompile(`<span class="chip kv-state [^>]*>.*?</span>`)

func TestMachinesAndStatusSayInTagsWhichMachineLeadsAndWhatEachTakes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		listsRoles(set)
		set.MachinesRun = map[string][]string{"filed": {"tester"}, "both": {"worker", "tester"}}
	})
	both, tests := running(`"orchestrator","worker"`), running(`"tester"`)
	const all, writes, judges, everything = "role :worker workflow :all", "role :worker workflow :essay workflow :press", "role :worker workflow :none gate :critic", "role :worker workflow :essay workflow :press gate :critic"
	none := offertest.Received{}
	type shown struct{ roles, active, does string }
	for _, first := range []struct {
		does  string
		offer offertest.Received
		roles string
	}{{staff.Lead, none, "role :lead workflow :all"}, {staff.Own, both, "role :lead workflow :essay workflow :press"}} {
		want := map[string]shown{}
		w.source.hosts = nil
		for i, c := range []struct {
			name, does string
			offer      offertest.Received
			shown      shown
		}{
			{"home", first.does, first.offer, shown{roles: first.roles, active: "lead :active"}},
			{"spare", staff.Lead, both, shown{roles: writes}}, {"waits", staff.Lead, running(`"orchestrator"`), shown{roles: "role :lead workflow :none"}},
			{"leads", staff.Lead, none, shown{roles: all}}, {"works", staff.Work, none, shown{roles: all}}, {"silent", "", none, shown{roles: all}},
			{"filed", staff.Work, none, shown{roles: judges}}, {"started", staff.Work, tests, shown{roles: judges}}, {"both", staff.Work, tests, shown{roles: everything}},
			{"owns", staff.Own, none, shown{roles: all, does: "does :own"}}, {"watches", staff.Watch, none, shown{roles: all, does: "does :watch"}},
			{"rests", staff.Nothing, none, shown{roles: all, does: "does :nothing"}}, {"judges", staff.Own, tests, shown{roles: judges, does: "does :own"}},
		} {
			id := int64(i + 1)
			w.source.hosts = append(w.source.hosts, cloud.Host{ID: id, Machine: c.name, Does: c.does, Prime: i == 0, Serves: true, Seen: beaten, Offer: c.offer})
			want[fmt.Sprintf("machine-%d", id)] = c.shown
		}
		for _, path := range []string{plants, standing} {
			rows := rowsOf(w.page(path))
			for key, is := range want {
				status := strings.Join(strings.Fields(is.active+" check :unchecked "+is.does+" "+is.roles), " ")
				if got := labelsIn(aState.ReplaceAllString(rows[key], "")); got != status {
					t.Errorf("on %s the status of %s is %q, and not %q", path, key, got, status)
				}
			}
		}
	}
}

func TestTheViewOfAMachineSaysWhatItCanRunAndWhereThatComesFrom(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		listsRoles(set)
		set.MachinesRun = map[string][]string{"filed": {"worker", "tester"}}
	})
	const open = "all: neither machines.toml nor its start names a role"
	none := offertest.Received{}
	for _, c := range []struct {
		name, does string
		offer      offertest.Received
		want       string
		role       string
		takes      string
	}{
		{"filed", staff.Lead, none, "worker, tester, from machines.toml", "worker", "workflows essay, press; gate critic"},
		{"filed", staff.Lead, running(`"orchestrator"`), "worker, tester, from machines.toml", "worker", "workflows essay, press; gate critic"},
		{"attic", staff.Lead, running(`"orchestrator"`), "lead, from its start", "lead", "no workflow"},
		{"attic", staff.Lead, running(`"orchestrator","worker"`), "lead, worker, from its start", "worker", "workflows essay, press"},
		{"attic", staff.Lead, running(`"tester"`), "tester, from its start", "worker", "gate critic"},
		{"attic", staff.Lead, none, open, "worker", "every workflow"},
		{"attic", staff.Watch, none, open, "worker", "every workflow"},
		{"attic", staff.Lead, running(`"tester","testr"`), "tester, testr, from its start. It gets no work: the workflows do not list testr", "worker", "no workflow"},
	} {
		w.source.hosts = []cloud.Host{{ID: 7, Machine: c.name, Does: c.does, Serves: true, Offer: c.offer}}
		view, what := w.viewed(plants, "machine-7"), fmt.Sprintf("the view of %s with %s", c.name, offertest.Text(c.offer))
		w.showsField(what, view, "Role", c.role)
		w.showsField(what, view, "Can run", c.want)
		w.showsField(what, view, "Takes", c.takes)
	}
}

func TestTheViewOfAMachineSaysWhetherItLeadsOrCanLead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const can, cannot = "it can lead", "it cannot lead: only a machine that does lead can"
	for _, c := range []struct {
		host        cloud.Host
		does, prime string
	}{
		{cloud.Host{Does: staff.Lead, Prime: true}, "lead", "it leads now"},
		{cloud.Host{Does: staff.Lead}, "lead", can},
		{cloud.Host{}, "lead", can},
		{cloud.Host{Does: staff.Lead, HandedBack: true}, "lead", can + "; it handed the role back"},
		{cloud.Host{Does: staff.Work, HandedBack: true}, "work", cannot + "; it handed the role back"},
		{cloud.Host{Does: staff.Work}, "work", cannot},
		{cloud.Host{Does: staff.Own}, "own", cannot},
		{cloud.Host{Does: staff.Watch}, "watch", cannot},
		{cloud.Host{Does: staff.Nothing}, "nothing", cannot},
		{cloud.Host{Does: staff.Work, Chose: staff.Lead, Principal: "bo"}, "work (lead was chosen, and bo has no right manage)", cannot},
		{cloud.Host{Does: staff.Work, Prime: true}, "work", "it leads now, and cannot lead again: only a machine that does lead can"},
	} {
		c.host.ID, c.host.Machine, c.host.Serves = 7, "attic", true
		w.source.hosts = []cloud.Host{c.host}
		view, what := w.viewed(plants, "machine-7"), fmt.Sprintf("the view of %+v", c.host)
		w.showsField(what, view, "Does", c.does)
		w.showsField(what, view, "Lead", c.prime)
		if got, want := strings.Count(words(view), "handed the role back"), strings.Count(c.prime, "handed the role back"); got != want {
			t.Errorf("%s says %d times that it handed the role back, and not %d: %s", what, got, want, words(view))
		}
	}
}

func TestMachinesIsReadInOneLookOnEveryScreen(t *testing.T) {
	t.Parallel()
	const long, gate = "omarchy-ann-of-the-agents", "whoever-reads-what-the-others-made-and-says-what-is-missing-in-it"
	w := walled(t, func(set *engine.Set) {
		set.Waiting = &engine.Waiting{Min: 9, Max: 9, Last: 1, Window: 1}
		listsRoles(set)
		set.Gates[gate] = engine.Gate{Command: "match"}
		set.CanRun.Gates["tester"] = append(set.CanRun.Gates["tester"], gate)
		set.MachinesRun = map[string][]string{long: {"orchestrator", "worker", "tester"}}
	})
	w.crammed()
	w.source.hosts = []cloud.Host{{ID: 4, Machine: long, Principal: "ann", Prime: true, Serves: true, Seen: beaten, Offer: offers("2.13.132", "0123abcd", 12, 15, `,"short":"agents","check":{"state":"failed"}`)},
		{ID: 5, Machine: "omarchy-ann-nut", Principal: "bo", Does: staff.Watch, Serves: true, Seen: time.Now().Add(-26 * time.Hour), Offer: offers("2.3.32", "0123abcd", 2, 6, `,"short":"home"`)}}
	w.takesOver(engine.RunningChange{Key: engine.RunningLimit, To: "5"}, engine.RunningChange{Key: engine.RunningMax, Machine: long, To: "3"})
	c, _ := w.chromium(home)
	base := originOf(c)
	const aliases = "agents home"
	tags := []string{"alias:agents version:2.13.132 lead:active check:failed type:balanced max:3 role:lead workflow:essay workflow:press gate:critic gate:" + gate, "alias:home version:2.3.32 check:unchecked type:balanced max:dynamic does:watch role:worker workflow:all"}
	for _, width := range []int{360, 819, 820, 1440} {
		for _, scheme := range []string{"light", "dark"} {
			for _, path := range []string{plants, standing} {
				w.chosen(c, base, path, scheme, width)
				at := fmt.Sprintf("%s at %d pixels, %s,", path, width, scheme)
				var bad []string
				if c.Run(unreadable, &bad); len(bad) != 0 {
					t.Errorf("%s these are below 4.5:1: %q", at, bad)
				}
				var seen struct {
					Wide, Cut []string
					Name      bool
					Aliases   string
					Tags      []string
					Pointer   string
				}
				c.Run(`(() => {
					const seen = e => e.closest('.under') === null || e.getBoundingClientRect().top < e.closest('.under').getBoundingClientRect().bottom, whole = e => e.checkVisibility() && e.scrollWidth <= e.clientWidth && e.getBoundingClientRect().right <= innerWidth;
					return {Wide: [document.documentElement, ...document.querySelectorAll('.table-scroll, .panel')].filter(e => e.scrollWidth > e.clientWidth).map(e => e.localName + '.' + e.className),
						Cut: [...document.querySelectorAll('tr.row td:not(.says), tr.row .chip')].filter(e => seen(e) && !whole(e)).map(e => e.className + ' ' + e.innerText),
						Name: whole(document.querySelector('#machine-4 .says .title')), Aliases: [...document.querySelectorAll('tr.row .kv-alias')].map(e => e.innerText.replace('alias:', '')).join(' '),
						Tags: ['#machine-4', '#machine-5'].map(row => [...document.querySelectorAll(row + ' .chip:not(.kv-state)')].map(tag => tag.innerText).join(' ')), Pointer: getComputedStyle(document.querySelector('#machine-4')).cursor};
				})()`, &seen)
				if len(seen.Wide)+len(seen.Cut) != 0 || seen.Aliases != aliases || !slices.Equal(seen.Tags, tags) || seen.Pointer != "pointer" {
					t.Errorf("%s the page shows %+v", at, seen)
				}
				if width == 1440 && !seen.Name {
					t.Errorf("%s the name %s is cut", at, long)
				}
				c.Click("#machine-4 .says")
				c.Wait("document.querySelector('.item-title') && document.querySelector('.settings')")
			}
		}
	}
}

func checkedAs(check string) cloud.Host {
	return cloud.Host{ID: 4, Machine: "nut", Serves: true, Seen: beaten, Offer: offers("2.3.32", "0123abcd", 2, 6, `,"check":`+check)}
}

func TestMachinesSaysOfEachMachineHowItsCheckEnded(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const rest = `,"at":"2026-12-22T01:02:03Z","parts":[{"name":"tool quill","passed":true}]}`
	reports := func(state string) cloud.Host { return checkedAs(`{"state":"` + state + `"` + rest) }
	dies := func(h cloud.Host) cloud.Host {
		h.Gone = true
		return h
	}
	older, silent := reports(cloud.CheckPassed), reports(cloud.CheckPassed)
	older.Offer, silent.Offer = offers("2.3.32", "0123abcd", 2, 6, ""), offertest.Received{}
	want := map[string]string{}
	for i, c := range []struct {
		host cloud.Host
		word string
	}{
		{reports(cloud.CheckPassed), "passed"}, {reports(cloud.CheckAgain), "passed"}, {reports(cloud.CheckFailed), "failed"}, {reports(cloud.CheckRuns), "unchecked"},
		{older, "unchecked"}, {silent, "unchecked"}, {dies(reports(cloud.CheckPassed)), "gone"}, {dies(reports(cloud.CheckFailed)), "gone"},
	} {
		c.host.ID, c.host.Machine = int64(i+1), fmt.Sprintf("box-%d", i+1)
		w.source.hosts = append(w.source.hosts, c.host)
		want[fmt.Sprintf("machine-%d", c.host.ID)] = c.word
	}
	rows := rowsOf(w.page(plants))
	for key, word := range want {
		version := "version :2.3.32 "
		if key == "machine-6" {
			version = ""
		}
		if got := labelsIn(rows[key]); got != version+"check :"+word+" role :worker workflow :all" {
			t.Errorf("the check of %s is %q, and not %q", key, got, word)
		}
		field := words(fieldsOf(w.viewed(plants, key))["Check"])
		if said, more, _ := strings.Cut(field, " "); said != word || (more != "") != (word == "passed" || word == "failed") {
			t.Errorf("the view of %s says of its check %q, and not %q", key, field, word)
		}
	}
}

func TestMachinesNamesAnAgentThatFailsAndStillSaysThatTheCheckPassed(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	check, err := json.Marshal(cloud.Check{State: cloud.CheckPassed, Parts: []cloud.Part{{Name: "agent scribe", Narrow: true, Why: "no ink; its fallback spare answers"}, {Name: "tool quill 1.2", Narrow: true, Why: "quill is not on the PATH"}}})
	if err != nil {
		t.Fatal(err)
	}
	h := checkedAs(string(check) + `,"lacks":{"agent scribe":"no ink","tool quill 1.2":"quill is not on the PATH"}`)
	w.source.hosts = []cloud.Host{h}
	if got := labelsIn(rowsOf(w.page(plants))["machine-4"]); got != "version :2.3.32 check :passed role :worker workflow :all" {
		t.Errorf("its tags are %q", got)
	}
	fields := fieldsOf(w.viewed(plants, "machine-4"))
	w.has("the check", fields["Check"], "agent scribe: failed", "no ink; its fallback spare answers")
	w.has("what it takes less", fields["Takes less"], "it has not got tool quill 1.2: quill is not on the PATH")
}

func TestATagOfAMachineHasTheColourOfItsKeyAndAFailedCheckStandsOut(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		listsRoles(set)
		set.MachinesRun = map[string][]string{"home": {"orchestrator", "worker"}, "nut": {"tester"}}
	})
	for i, m := range []struct{ name, does, check string }{
		{"home", staff.Lead, cloud.CheckPassed}, {"nut", staff.Watch, cloud.CheckFailed}, {"attic", staff.Own, cloud.CheckRuns}, {"cellar", staff.Nothing, cloud.CheckPassed},
	} {
		short := ""
		if m.name == "home" {
			short = "den"
		}
		w.source.hosts = append(w.source.hosts, cloud.Host{ID: int64(i + 1), Machine: m.name, Does: m.does, Prime: i == 0, Gone: m.name == "cellar", Serves: true, Seen: beaten,
			Offer: offers("2.3.32", "0123abcd", 2, 6, `,"short":"`+short+`","check":{"state":"`+m.check+`"}`)})
	}
	w.takesOver(engine.RunningChange{Key: engine.RunningType, Machine: "nut", To: engine.Dedicated}, engine.RunningChange{Key: engine.RunningMax, Machine: "nut", To: "3"})
	c, _ := w.chromium(home)
	base := originOf(c)
	type colours struct{ Text, Ground string }
	all := []string{"alias:den", "check:failed", "check:gone", "check:passed", "check:unchecked", "does:nothing", "does:own", "does:watch", "gate:critic", "lead:active", "max:3", "max:dynamic",
		"role:lead", "role:worker", "type:balanced", "type:server", "version:2.3.32", "workflow:all", "workflow:essay", "workflow:none", "workflow:press"}
	for scheme, p := range map[string]struct{ ink, fault string }{"light": {"#16181d", "#b42318"}, "dark": {"#e6e8eb", "#f47067"}} {
		of := map[string]colours{}
		for _, path := range []string{plants, standing} {
			w.chosen(c, base, path, scheme, 1440)
			at := path + ", " + scheme + ","
			var tags []struct {
				Tag string
				colours
			}
			c.Run(`[...document.querySelectorAll('tr.row .chip:not(.kv-state)')].map(e => ({Tag: e.innerText, Text: getComputedStyle(e).color, Ground: getComputedStyle(e).backgroundColor}))`, &tags)
			var shown []string
			for _, tag := range tags {
				shown = append(shown, tag.Tag)
				key, _, _ := strings.Cut(tag.Tag, ":")
				if tag.Tag == "check:failed" {
					key = tag.Tag
				}
				if known, ok := of[key]; ok && known != tag.colours {
					t.Errorf("%s %s has the colours %v, and another tag of its key has %v", at, tag.Tag, tag.colours, known)
				}
				of[key] = tag.colours
			}
			slices.Sort(shown)
			if shown = slices.Compact(shown); !slices.Equal(shown, all) {
				t.Errorf("%s the tags are %q, and not %q", at, shown, all)
			}
			for _, row := range []string{"#machine-1", "#machine-2"} {
				c.Hover(row + " .chip")
				c.Wait("document.querySelector('" + row + "').matches(':hover')")
				var bad []string
				if c.Run(unreadable, &bad); len(bad) != 0 {
					t.Errorf("%s with the pointer on %s these are below 4.5:1: %q", at, row, bad)
				}
			}
			if path != plants {
				continue
			}
			failed, err := json.Marshal([]look{{"#machine-2 .kv-check", map[string]string{"color": mixed(p.fault, "60%", p.ink), "background-color": mixed(p.fault, "16%", "transparent")}}})
			w.must(err)
			var bad []string
			if c.Run(fmt.Sprintf(compared, failed), &bad); len(bad) != 0 {
				t.Errorf("%s check:failed has not the colour of what failed: %q", at, bad)
			}
		}
		texts, grounds := map[string]string{}, map[string]string{}
		for key, is := range of {
			if other := cmp.Or(texts[is.Text], grounds[is.Ground]); other != "" {
				t.Errorf("%s: %s has a colour of %s: %v", scheme, key, other, is)
			}
			texts[is.Text], grounds[is.Ground] = key, key
		}
	}
}

func TestMachinesShowsEachTagOfAMachineAsAChipWithItsText(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for i, name := range []string{"said", "set", "older", "back"} {
		h := cloud.Host{ID: int64(i + 1), Machine: name, Prime: i == 0, Serves: true, Seen: beaten, Offer: offers("2.3.32", "0123abcd", 2, 6, `,"tags":["machine:container","a&b"]`)}
		if name == "older" {
			h.Offer = offers("2.3.32", "0123abcd", 2, 6, "")
		}
		w.source.hosts = append(w.source.hosts, h)
	}
	w.takesOver(engine.RunningChange{Key: engine.RunningTags, Machine: "set", To: "role:big,c"})
	rows := rowsOf(w.page(plants))
	for key, want := range map[string]string{"machine-1": "tag:machine:container tag:a&b", "machine-2": "tag:role:big tag:c", "machine-3": "", "machine-4": "tag:machine:container tag:a&b"} {
		var plain []string
		for _, found := range regexp.MustCompile(`<span class="chip "><b>([^<]*)</b>:([^<]*)</span>`).FindAllStringSubmatch(rows[key], -1) {
			plain = append(plain, found[1]+":"+html.UnescapeString(found[2]))
		}
		if got := strings.Join(plain, " "); got != want {
			t.Errorf("the tags of %s are shown as %q, and not %q:\n%s", key, got, want, rows[key])
		}
	}
}

func TestTheViewOfAMachineListsThePartsOfItsCheckAndTakesLessDoesNotRepeatThem(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const at, lacks = `,"at":"2026-12-22T01:02:03Z"`, `,"lacks":{"tool quill":"it is away","secret ONE":"nobody gave it"}`
	const secret = "it has not got secret ONE: nobody gave it"
	for _, c := range []struct{ what, check, shown, less string }{
		{"a failed check", `{"state":"failed"` + at + `,"parts":[{"name":"repository trial","passed":true},{"name":"tool quill","why":"it is away"},{"name":"agent scribe","due":true,"why":"nobody is <signed> in"},{"name":"agent grumbler","due":true}]}`,
			"failed at 2026-12-22 01:02 UTC repository trial: passed tool quill: failed it is away agent scribe: failed nobody is <signed> in agent grumbler: unchecked", secret},
		{"a passed check", `{"state":"passed"` + at + `,"parts":[{"name":"agent scribe","passed":true,"why":"it is at its limit; its fallback grumbler answers"},{"name":"tool quill","passed":true}]}`,
			"passed at 2026-12-22 01:02 UTC agent scribe: passed it is at its limit; its fallback grumbler answers tool quill: passed", secret},
		{"a check that is made again", `{"state":"checked again","parts":[{"name":"tool quill","due":true}]}`, "passed tool quill: unchecked", secret},
		{"a check without a result", `{"state":"running","parts":[{"name":"tool quill","why":"it is away"}]}`, "unchecked", secret + " it has not got tool quill: it is away"},
	} {
		h := checkedAs(c.check + lacks)
		w.source.hosts = []cloud.Host{h}
		view := w.viewed(plants, "machine-4")
		w.showsField(c.what, view, "Check", c.shown)
		w.showsField(c.what, view, "Takes less", c.less)
	}
}

func TestTheMachineCheckIsReadOnAPhoneWithoutScriptsAndByTheKeyboard(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	long := strings.Repeat("quill/", 40)
	w.source.hosts = []cloud.Host{checkedAs(`{"state":"failed","at":"2026-12-22T01:02:03Z","parts":[{"name":"repository trial","passed":true},{"name":"tool quill","why":"` + long + `"}]}`)}
	c, _ := w.chromium(home)
	base := originOf(c)
	c.Scripts(false)
	c.Look(360, 800, "light", "reduce")
	c.Open(base + plants)
	c.Wait("document.querySelector('#machine-4')")
	reads := func(selector string, want ...string) {
		t.Helper()
		var seen struct {
			Text string
			Fits bool
		}
		c.Run(fmt.Sprintf(`(() => {
			const e = document.querySelector(%q), box = e.getBoundingClientRect();
			return {Text: e.checkVisibility() ? e.innerText : '', Fits: document.documentElement.scrollWidth <= innerWidth && e.scrollWidth <= e.clientWidth && box.left >= 0 && box.right <= innerWidth};
		})()`, selector), &seen)
		if w.has(selector, seen.Text, want...); !seen.Fits {
			t.Errorf("%s does not fit on the screen", selector)
		}
	}
	reads("#machine-4 .kv-check", "check:failed")
	reached := false
	for i := 0; i < 60 && !reached; i++ {
		c.Press("Tab")
		c.Run("document.activeElement.matches('#machine-4 .title')", &reached)
	}
	if !reached {
		t.Fatal("the keyboard does not reach the machine")
	}
	c.Press("Enter")
	c.Wait("document.querySelector('.item-title') && document.querySelector('.fields')")
	reads("dd:has(.plain small)", "failed at", "repository trial: passed", "tool quill: failed", long)
}

func TestAMachineIsRemovedOnlyByWhoeverManagesAndAfterAQuestion(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.source.hosts = []cloud.Host{{ID: 4, Machine: "nut", Prime: true, Serves: true}, {ID: 7, Machine: "attic", Gone: true}}
	const view, act = plants + "/machine-7", plants + "/machine-7/remove"
	w.source.rights = []string{"see", "manage"}
	list := "?in=" + url.QueryEscape("machines?days=7")
	body := w.page(view + list)
	link := regexp.MustCompile(`<a href="([^"]+)">Remove</a>`).FindStringSubmatch(viewIn(body))
	if link == nil || strings.Contains(body, act) {
		t.Fatalf("the view has no link to the question, or a button that removes at once:\n%s", body)
	}
	asked := w.page(html.UnescapeString(link[1]))
	w.has("the question", words(asked), "Remove attic from Scriptorium?", "leaves the list of machines", "starts again on another machine", "Its sign-in and its other factories stay", "satelle join", "Remove attic", "Leave it as it is")
	if !strings.Contains(asked, `href="`+view+html.EscapeString(list)+`">Leave it as it is</a>`) {
		t.Errorf("whoever leaves it as it is does not come back to the view and its list:\n%s", asked)
	}
	i := slices.IndexFunc(forms(asked), func(o offered) bool { return o.action == act })
	if i < 0 || len(w.source.removed) != 0 {
		t.Fatalf("the question has no button, or removed %v by itself:\n%s", w.source.removed, asked)
	}
	if done := w.post(forms(asked)[i]); done.Code != http.StatusSeeOther || done.Header().Get("Location") != plants || !slices.Equal(w.source.removed, []string{"fac_1 7"}) {
		t.Errorf("the button answers %d, leads to %q and removed %v", done.Code, done.Header().Get("Location"), w.source.removed)
	}

	w.source.removed = nil
	w.source.rights = slices.DeleteFunc(staff.Rights(), func(right string) bool { return right == staff.Manage })
	if strings.Contains(w.page(view), ">Remove<") {
		t.Error("whoever does not manage finds the act")
	}
	w.hides(view+"?remove=1", "Remove attic")
	if done := w.post(offered{action: act, fields: url.Values{}}); done.Code != http.StatusNotFound || len(w.source.removed) != 0 {
		t.Errorf("the act of whoever does not manage is answered %d, and removed %v", done.Code, w.source.removed)
	}
}

func TestAStoryStillNamesARemovedMachine(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.source.hosts = []cloud.Host{{ID: 4, Machine: "nut", Prime: true, Serves: true}}
	w.create("sto_1", engine.Created{Title: "Ode"})
	run := w.next("sto_1")
	w.must(w.book.Do(run, machine, "host 7"))
	w.must(w.book.Note(engine.OpRemoved, "", engine.Removal{Worker: "host 7", Host: "attic (host 7)", At: beaten}, patron))
	names := func(when, want string) {
		t.Helper()
		story := w.page(home + "stories/sto_1")
		w.has(when+" the story", words(story), want)
		w.hides(home+"stories/sto_1", "machine 7 ", "host 7")
		answer, err := w.answers().Story(t.Context(), "fac_1", "sto_1", 1, 1, 1)
		w.must(err)
		if said := string(w.sized(answer)); !strings.Contains(said, want) {
			t.Errorf("%s an AI client is told %s, and not %s", when, said, want)
		}
	}
	names("with no other of the name", "attic")
	w.source.hosts = append(w.source.hosts, cloud.Host{ID: 9, Machine: "attic", Serves: true})
	names("beside a new machine of the name", "attic (machine 7)")
}

func (w *world) hadRemotes() {
	w.t.Helper()
	var set map[string]any
	w.book.View(func(applied engine.Applied, _ engine.State) {
		text, err := json.Marshal(applied.Sets[applied.Current])
		w.must(err)
		w.must(json.Unmarshal(text, &set))
	})
	set["Remotes"] = map[string]any{"far": map[string]any{"Check": "c", "Start": "s", "Stop": "e", "Most": 2, "After": "1s", "Idle": "1s", "Life": "2s", "Silent": "1s", "Every": "1s", "Limit": "1s", "Tries": 2}}
	w.must(w.book.Note(engine.OpApplied, "before", map[string]any{"Version": "before", "Set": set}, patron))
	w.takesOver(engine.RunningChange{Key: "remotes.far.limit", To: "2"}, engine.RunningChange{Key: "remotes.far.on", To: "true"})
	for _, e := range []struct {
		op, id string
		says   map[string]any
	}{
		{"remote.started", "rem_over", map[string]any{"Name": "far", "Version": "before", "Reason": "a story waits"}},
		{"remote.joined", "rem_over", map[string]any{"Host": "host 9"}},
		{"remote.fault", "rem_over", map[string]any{"Reason": "the provider is down"}},
		{"remote.looked", "rem_over", map[string]any{"Gate": 7}},
		{"remote.ending", "rem_over", map[string]any{"Reason": "it did not answer", "Failed": true}},
		{"remote.ended", "rem_over", map[string]any{"Reason": "it did not answer", "Failed": true}},
		{"remote.started", "rem_works", map[string]any{"Name": "far", "Version": "before", "Reason": "a story waits"}},
		{"remote.joined", "rem_works", map[string]any{"Host": "host 7"}},
		{"remote.switched", "", map[string]any{"Off": true, "Reason": "a storm"}},
		{"remote.switched", "", map[string]any{}},
		{"remote.started", "rem_comes", map[string]any{"Name": "far", "Version": "before", "Reason": "a story waits"}},
	} {
		w.must(w.book.Note(e.op, e.id, e.says, machine))
	}
}

func TestThePagesOfALedgerWithRemotesFromBeforeOpenAndShowNoRemote(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode"})
	w.hadRemotes()
	w.source.beat(working(4, "nut"))
	aRemote := regexp.MustCompile(`(?i)remote|rem_(over|works|comes)`)
	for _, path := range []string{home, needs, listed, listed + "/sto_1", plants, plants + "/machine-4", standing, home + "agents", performance} {
		if text := words(w.page(path)); aRemote.MatchString(text) {
			t.Errorf("%s names a remote: %s", path, text)
		}
	}
	if keys := entriesOf(w.page(plants)); !slices.Equal(keys, []string{"machine-4"}) {
		t.Errorf("the rows of Machines are %q", keys)
	}
	if got := w.get(plants + "/remote-far"); got.Code != http.StatusNotFound {
		t.Errorf("the view of a remote is answered %d", got.Code)
	}
	a, err := w.answers().Machines(t.Context(), "fac_1", 1, 1, 1)
	w.must(err)
	if text := string(w.sized(a)); aRemote.MatchString(text) {
		t.Errorf("the answer for a client names a remote: %s", text)
	}
	if a, err := w.answers().Text(t.Context(), "fac_1", "", "remotes", 0); err == nil {
		t.Errorf("a client reads of the remotes: %+v", a)
	}
}

func TestAMachineThatAScriptStartedIsListedAsAnyOther(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.hadRemotes()
	hosts := []cloud.Host{working(4, "nut")}
	started := map[int64]string{9: "ann (device)", 10: "ann (key)", 11: "the factory Scriptorium (key for work)"}
	how := map[int64]string{9: cloud.ByDevice, 10: cloud.ByKey, 11: cloud.ByDevice}
	for id := range started {
		box := working(id, fmt.Sprintf("box-%d", id))
		box.Signed, box.ForWork, box.Principal, box.Does = how[id], id == 11, "ann", staff.Work
		box.Offer = offers("2.3.32", "0123abcd", 3, 6, `,"remote":"rem_over"`)
		hosts = append(hosts, box)
	}
	w.source.beat(hosts...)
	for id, signed := range started {
		story, key := fmt.Sprintf("sto_%d", id), fmt.Sprintf("machine-%d", id)
		w.create(story, engine.Created{Title: "Ode of " + key})
		w.must(w.book.Do(w.next(story), machine, fmt.Sprintf("host %d", id)))
		if got := placesIn(w.line(plants, key)); !strings.HasSuffix(got, "1 / 6") {
			t.Errorf("signed in by %s: the places in its row are %q", signed, got)
		}
		view := w.viewed(plants, key)
		w.showsField("how it signed in", view, "Signed in by", signed)
		w.has("its load, signed in by "+signed, words(fieldsOf(view)["Load"]), "93.5")
		w.has("its work, signed in by "+signed, words(fieldsOf(view)["Works on"]), "Ode of "+key)
	}
}
