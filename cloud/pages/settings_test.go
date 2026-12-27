package pages_test

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func (w *world) takesOver(changes ...engine.RunningChange) {
	w.t.Helper()
	w.must(w.book.TakeRunning(changes, "taken over from satelle.toml", machine))
}

func (w *world) sets(by engine.Actor, reason, machine string, pairs ...string) {
	w.t.Helper()
	var changes []engine.RunningChange
	for _, pair := range pairs {
		key, to, _ := strings.Cut(pair, "=")
		changes = append(changes, engine.RunningChange{Key: key, Machine: machine, To: to})
	}
	w.must(w.book.SetRunning(changes, reason, func(engine.Running) error { return nil }, by))
}

func (w *world) carriesOut(a cloud.Act) {
	w.t.Helper()
	var pairs []string
	for _, s := range a.Settings {
		pairs = append(pairs, s.Key+"="+s.To)
	}
	w.sets(as(a), a.Reason, a.At, pairs...)
}

func staffedRoles(set *engine.Set) {
	set.Roles = map[string][]string{"patron": {}, "developer": {"ask", "follow", "see", "change"}, "admin": {"ask", "follow", "see", "change", "answer", "manage"}}
	set.People = map[string][]string{"ann": {"patron", "admin"}, "bo": {"developer"}}
}

func settable(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.numbered(nil)
	nuc, attic := working(4, "nuc"), working(5, "attic")
	w.source.beat(nuc, attic)
	return w
}

func (w *world) numbered(most map[string]int) {
	w.t.Helper()
	w.apply(func(set *engine.Set) {
		staffedRoles(set)
		set.Remotes = map[string]engine.Remote{"far": {Tries: 1}, "near": {Tries: 1}}
		set.MaxStories = most
	})
}

func (w *world) formOfSettings(key, about, person string) (o offered, there bool) {
	w.t.Helper()
	for _, o := range forms(w.lands(opens(plants, key), "Person", person).Body.String()) {
		if o.fields.Get("what") == cloud.ActSetting && o.fields.Get("about") == about {
			return o, true
		}
	}
	return offered{}, false
}

var aControl = regexp.MustCompile(`<(?:input|select|textarea)\b[^>]*>|<button type="submit"`)

func TestMachinesShowsTheValuesInForce(t *testing.T) {
	t.Parallel()
	w := settable(t)
	is := func(when, nuc, attic string) {
		t.Helper()
		for key, want := range map[string]string{"machine-4": nuc, "machine-5": attic} {
			row := w.line(plants, key)
			if got := words(between(row, `<td class="most"`, `<td class="version"`)); !strings.HasSuffix(got, ">"+want) {
				t.Errorf("%s the row of %s says %q, and not %q", when, key, got, want)
			}
		}
	}
	is("before the values of the files are taken over", "—", "—")
	w.has("before that, the opened machine", w.openedAt(plants, "machine-4"), "The orchestrator has not taken over the values of the files yet")
	w.takesOver(engine.RunningChange{Key: "machine.items", To: "9"})
	is("without a value", "dynamic", "dynamic")
	w.sets(patron, "it is small", "nuc", "max_stories=1")
	is("with a number for one", "1", "dynamic")
	w.has("the opened machine that goes by its load", words(w.openedAt(plants, "machine-5")), "Max stories dynamic the usual value")
	w.sets(patron, "there is room", "", "max_stories=8")
	is("with a value for every machine", "1", "8")
	w.sets(patron, "it is hot", "nuc", "max_stories=3")
	is("with one of its own", "3", "8")
	w.sets(patron, "the accounts bear no more", "", "parallel.limit=5")
	is("with the limit of the factory below it", "3", "5")
	w.has("the opened machine that is held down", w.openedAt(plants, "machine-5"), "Max stories 5 instead of 8, held down by parallel.limit, of every machine, set by ann at")
	w.sets(patron, "it is cool", "nuc", "max_stories=")
	is("with that taken back", "5", "5")
	w.numbered(map[string]int{"": 4})
	is("with a number in the file", "4", "4")
	w.has("the opened machine that the file holds down", w.openedAt(plants, "machine-5"), "Max stories 4 instead of 8, held down by machines.toml, of every machine, set by ann at")
	w.sets(patron, "the load knows", "", "max_stories=-1")
	is("when the load decides below the file", "dynamic", "dynamic")
	w.has("the opened machine whose load decides below the file", w.openedAt(plants, "machine-5"), "Max stories dynamic up to 4 not more than the number in machines.toml, of every machine, set by ann at")
}

func TestAnOpenedMachineShowsItsTypeAndWhereItComesFrom(t *testing.T) {
	t.Parallel()
	w := settable(t)
	for _, key := range []string{"machine-4", "machine-5"} {
		if got := words(w.line(plants, key)); strings.Contains(got, "type :") {
			t.Errorf("before the values of the files are taken over the row of %s says %q", key, got)
		}
	}
	w.takesOver()
	box := working(5, "attic")
	box.Offer = json.RawMessage(`{"type":"dedicated"}`)
	w.source.beat(working(4, "nuc"), box)
	is := func(when, nuc, attic string) {
		t.Helper()
		w.has("the first machine "+when, words(w.openedAt(plants, "machine-4")), "Machine type "+nuc)
		w.has("the second machine "+when, words(w.openedAt(plants, "machine-5")), "Machine type "+attic)
		for key, says := range map[string]string{"machine-4": nuc, "machine-5": attic} {
			want, _, _ := strings.Cut(says, " ")
			if got := words(between(w.line(plants, key), `<td class="status" data-label="status">`, "</td>")); !strings.HasSuffix(got, " type :"+want) {
				t.Errorf("%s the row of %s says the type %q, and not %q", when, key, got, want)
			}
		}
	}
	is("with nothing set", "balanced the usual value", "dedicated said by the machine when it joined")
	w.apply(func(set *engine.Set) {
		staffedRoles(set)
		set.MachineTypes = map[string]string{"": "balanced", "nuc": "dedicated"}
	})
	is("with a file", "dedicated from machines.toml", "balanced from machines.toml")
	w.sets(patron, "it is ours alone", "attic", "machine_type=dedicated")
	is("with a setting", "dedicated from machines.toml", "dedicated of this machine, set by ann at")
}

func TestAnOpenedMachineShowsItsSettingsAndOnlyWhoMayAnswerCanChangeThem(t *testing.T) {
	t.Parallel()
	w := settable(t)
	w.takesOver()
	w.sets(patron, "I work at it", "nuc", "max_stories=4")
	w.sets(patron, "all of them", "", "machine_type=dedicated")
	const own, follows = "machine nuc", `http-equiv="refresh"`
	open := func(person string) string {
		return w.viewAs(person, plants, "machine-4")
	}
	for person, may := range map[string]bool{"ann": true, "bo": false, "eve": false} {
		text := open(person)
		w.has("the machine opened by "+person, words(text), "Max stories 4 of this machine, set by ann at 20", ": I work at it",
			"Machine type dedicated of every machine, set by ann")
		if n := strings.Count(text, `<section class="settings">`); n != 1 {
			t.Errorf("%s reads %d blocks of settings, and not that of the machine alone", person, n)
		}
		if says := strings.Contains(words(text), "-1 is dynamic"); says != may {
			t.Errorf("%s reads what -1 is: %t", person, says)
		}
		if fields := aControl.FindAllString(text, -1); (len(fields) != 0) != may {
			t.Errorf("%s is offered the fields %q", person, fields)
		}
		if _, there := w.formOfSettings("machine-4", own, person); there != may {
			t.Errorf("%s is offered a form: %t", person, there)
		}
	}
	named := func(pattern string) string {
		var keys []string
		for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(open("ann"), -1) {
			keys = append(keys, m[1])
		}
		return strings.Join(keys, " ")
	}
	const backs = `name="back" value="([^"]*)"`
	if got := named(`name="set\.([^"]*)"`); got != "max_stories machine_type" {
		t.Errorf("the settings that can be changed are %q", got)
	}
	if got := named(backs); got != "max_stories" {
		t.Errorf("%q can be taken back", got)
	}

	o, _ := w.formOfSettings("machine-4", own, "ann")
	at := plants + "/machine-4"
	got := w.post(o, "set.max_stories", " 2 ", "set.machine_type", "", "reason", "it is hot")
	if to := got.Header().Get("Location"); got.Code != http.StatusSeeOther || to != at || len(w.source.acts) != 1 {
		t.Fatalf("the press answers %d, leads to %s, and stored is %+v", got.Code, to, w.source.acts)
	}
	first := w.last()
	if fmt.Sprint(first.Settings) != "[{max_stories 2}]" || first.About != own || first.At != "nuc" || first.Reason != "it is hot" {
		t.Errorf("the act is %+v", first)
	}
	w.shows(at, "ann asked: set max_stories to 2 on nuc waits")
	if _, there := w.formOfSettings("machine-4", own, "ann"); there || !strings.Contains(w.page(at), follows) || strings.Contains(w.page(plants), follows) {
		t.Error("while a change waits the opened machine has a form, or does not follow it by itself")
	}
	w.carriesOut(first)
	w.shows(at, "set max_stories to 2 on nuc was carried out", "Max stories 2 of this machine", "it is hot")
	if strings.Contains(w.page(at), follows) {
		t.Error("the page asks again when nothing waits")
	}

	o, there := w.formOfSettings("machine-4", own, "ann")
	if !there {
		t.Fatal("after a change the machine has no form")
	}
	w.post(o, "back", "max_stories", "reason", "it is cool")
	if a := w.last(); fmt.Sprint(a.Settings) != "[{max_stories }]" {
		t.Errorf("taking it back is %+v", a)
	}
	w.shows(at, "take back max_stories on nuc waits")
	w.source.acts[len(w.source.acts)-1].Event = 0
	w.refuse(w.last(), "the prime will not")
	w.shows(at, "take back max_stories on nuc was refused : the prime will not", "Max stories 2")

	o, _ = w.formOfSettings("machine-4", own, "ann")
	w.post(o, "set.machine_type", "balanced", "reason", "I work at it again")
	if a := w.last(); a.About != own || a.At != "nuc" || a.Reason != "I work at it again" || fmt.Sprint(a.Settings) != "[{machine_type balanced}]" {
		t.Errorf("the change of the type is %+v", a)
	}
	w.carriesOut(w.last())
	w.shows(at, "Machine type balanced of this machine, set by ann")
	if got := named(backs); got != "max_stories machine_type" {
		t.Errorf("once both are set for the machine %q can be taken back", got)
	}
	o, _ = w.formOfSettings("machine-4", own, "ann")
	w.post(o, "back", "machine_type", "reason", "as the others")
	if a := w.last(); fmt.Sprint(a.Settings) != "[{machine_type }]" {
		t.Errorf("taking the type back is %+v", a)
	}
	w.carriesOut(w.last())
	w.shows(at, "Machine type dedicated of every machine, set by ann")
}

func TestAnOpenedRemoteIsSwitchedAndItsLimitIsChangedThere(t *testing.T) {
	t.Parallel()
	w := settable(t)
	w.takesOver(engine.RunningChange{Key: "remotes.near.limit", To: "2"})
	row := func(when, name, want string) {
		t.Helper()
		if got := words(w.line(plants, "remote-"+name)); got != want {
			t.Errorf("%s the line is %q, and not %q", when, got, want)
		}
	}
	row("with no limit", "far", "far on 0 not set")
	row("with a limit", "near", "near on 0 2")
	const about, key = "remote far", "remote-far"
	w.has("the opened remote", w.openedAt(plants, key), "On yes the usual value", "Limit not set")
	if text := w.viewAs("bo", plants, key); aControl.MatchString(text) || !strings.Contains(words(text), "On yes") {
		t.Errorf("somebody without the right reads %s", text)
	}
	o, _ := w.formOfSettings(key, about, "ann")
	if got := w.post(o, "set.remotes.far.on", "false", "set.remotes.far.limit", "3", "reason", "The provider is down"); got.Header().Get("Location") != plants+"/"+key {
		t.Errorf("the press answers %d and leads to %s", got.Code, got.Header().Get("Location"))
	}
	if a := w.last(); fmt.Sprint(a.Settings) != "[{remotes.far.limit 3} {remotes.far.on false}]" || a.About != about || a.At != "" {
		t.Fatalf("the act is %+v", a)
	}
	w.carriesOut(w.last())
	row("switched off here", "far", "far off 0 3")
	w.has("the opened remote", w.openedAt(plants, key), "was carried out", "On no of the factory, set by ann at", "Limit 3 of the factory, set by ann at", "The provider is down", "Take back")
	w.must(w.book.SwitchRemotes(false, "a storm", patron))
	row("with all switched off", "near", "near off 0 2")
	w.has("the opened remote", w.openedAt(plants, "remote-near"), "near is off: switched off by ann at", "a storm", "On yes the usual value")
}

func TestAValueThatCannotBeIsRefusedBeforeItIsSent(t *testing.T) {
	t.Parallel()
	w := settable(t)
	w.source.staffed = true
	w.takesOver()
	w.numbered(map[string]int{"nuc": 4})
	form := func() offered {
		o, there := w.formOfSettings("machine-4", "machine nuc", "ann")
		if !there {
			t.Fatal("there is no form")
		}
		return o
	}
	for _, c := range []struct {
		fields []string
		code   int
		want   string
	}{
		{[]string{"set.max_stories", "0", "reason", "why"}, http.StatusBadRequest, `max_stories cannot be "0": it is -1 or a whole number of at least 1.`},
		{[]string{"set.max_stories", "6", "reason", "why"}, http.StatusBadRequest, "max_stories on nuc cannot be 6: the most is 4, the number in machines.toml."},
		{[]string{"set.machine.items", "3", "reason", "why"}, http.StatusBadRequest, "machine.items is no running setting any more: max_stories says"},
		{[]string{"set.machine_type", "fast", "reason", "why"}, http.StatusBadRequest, "it is dedicated or balanced"},
		{[]string{"set.machine.load.cpu", "80", "reason", "why"}, http.StatusBadRequest, "machine.load.cpu is no running setting any more: machine_type says"},
		{[]string{"set.machine.colour", "red", "reason", "why"}, http.StatusBadRequest, `"machine.colour" is no running setting`},
		{[]string{"set.parallel.limit", "3", "reason", "why"}, http.StatusBadRequest, "no machine has one of its own"},
		{[]string{"set.max_stories", " ", "reason", "why"}, http.StatusBadRequest, "Nothing is changed."},
		{[]string{"set.max_stories", "3", "reason", " "}, http.StatusBadRequest, "needs a reason"},
	} {
		if got := w.post(form(), c.fields...); got.Code != c.code || !strings.Contains(got.Body.String(), c.want) {
			t.Errorf("%q answers %d: %s", c.fields, got.Code, got.Body)
		}
	}
	w.source.person = "bo"
	o := offered{action: home + "acts/" + idOf(1), fields: url.Values{"what": {cloud.ActSetting}, "about": {"machine nuc"}, "at": {"nuc"}, "set.max_stories": {"3"}, "reason": {"why"}}}
	if got := w.post(o); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "the right answer") {
		t.Errorf("somebody without the right is answered %d: %s", got.Code, got.Body)
	}
	if len(w.source.acts) != 0 {
		t.Errorf("stored is %+v", w.source.acts)
	}
}

func TestASettingIsChangedByKeyboardWithoutScriptsOnANarrowScreenInBothThemes(t *testing.T) {
	t.Parallel()
	w := settable(t)
	w.takesOver()
	w.sets(patron, "all of them", "", "machine_type=dedicated")
	c, _ := w.chromium(home)
	base := originOf(c)
	c.Scripts(false)
	reach := func(what, selector string) {
		t.Helper()
		for range 80 {
			c.Press("Tab")
			var at struct{ There, Seen bool }
			c.Run(fmt.Sprintf("(e => ({There: e.matches(%q), Seen: getComputedStyle(e).outlineStyle !== 'none' && parseFloat(getComputedStyle(e).outlineWidth) >= 2}))(document.activeElement)", selector), &at)
			if at.There {
				if !at.Seen {
					t.Errorf("%s has the keyboard and does not show it", what)
				}
				return
			}
		}
		t.Fatalf("the keyboard does not reach %s", what)
	}
	for n, scheme := range []string{"light", "dark"} {
		w.chosen(c, base, plants, scheme, 360)
		reach("the machine", "#machine-4 .title")
		c.Press("Enter")
		c.Wait("document.querySelector('.item-title') && document.querySelector('.settings button')")
		c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
		var wide []string
		c.Run(`[document.documentElement, ...document.querySelectorAll('.entries, .entries .panel, .entries .panel *')].filter(e => e.getClientRects().length && (e.getBoundingClientRect().right > innerWidth || getComputedStyle(e).display !== 'inline' && e.localName !== 'option' && e.scrollWidth > e.clientWidth + 1)).map(e => e.localName + '.' + e.className + ' ' + e.textContent.trim().slice(0, 40))`, &wide)
		if len(wide) != 0 {
			t.Errorf("%s: at 360 pixels these are cut or too wide: %q", scheme, wide)
		}
		var bad []string
		if c.Run(unreadable, &bad); len(bad) != 0 {
			t.Errorf("%s: these are below 4.5:1: %q", scheme, bad)
		}
		if dir := os.Getenv("SATELLE_TEST_SHOTS"); dir != "" {
			c.Shoot(filepath.Join(dir, "settings-"+scheme+".png"))
		}
		value := fmt.Sprint(n + 2)
		reach("the field", `[name="set.max_stories"]`)
		c.Type(value)
		reach("the reason", ".settings [name=reason]")
		c.Type("w")
		reach("the button", ".settings button")
		c.Press("Enter")
		c.Wait("location.pathname.endsWith('/machines/machine-4') && document.readyState === 'complete' && document.querySelector('.settings')?.textContent.includes('waits')")
		a := w.last()
		if len(w.source.acts) != n+1 || fmt.Sprint(a.Settings) != "[{max_stories "+value+"}]" || a.Reason != "w" {
			t.Fatalf("%s: the press sent %+v", scheme, w.source.acts)
		}
		w.carriesOut(a)
		c.Wait("document.querySelector('.settings')?.textContent.includes('was carried out')")
	}
}

func TestAnOpenedRemoteShowsTheLimitOfItsFileAndRefusesMore(t *testing.T) {
	t.Parallel()
	w := settable(t)
	applies := func(most int) {
		t.Helper()
		w.apply(func(set *engine.Set) {
			staffedRoles(set)
			set.Remotes = map[string]engine.Remote{"far": {Tries: 1, Most: most, Limited: true}}
		})
	}
	const about, key = "remote far", "remote-far"
	is := func(limit, line string) {
		t.Helper()
		if got, want := words(w.line(plants, key)), "far on 0 "+limit; got != want {
			t.Errorf("the line is %q, and not %q", got, want)
		}
		w.has("the opened remote", w.openedAt(plants, key), line)
	}
	posts := func(value string) int {
		t.Helper()
		o, _ := w.formOfSettings(key, about, "ann")
		got := w.post(o, "set.remotes.far.limit", value, "reason", "why")
		if got.Code == http.StatusBadRequest {
			w.has("the refusal", html.UnescapeString(got.Body.String()), "remotes.far.limit cannot be "+value+": the most is 3, the number in remotes.toml.")
		}
		return got.Code
	}
	applies(3)
	w.takesOver()
	is("3", "Limit 3 from remotes.toml")
	if code := posts("4"); code != http.StatusBadRequest || len(w.source.acts) != 0 {
		t.Errorf("a number above the file is answered %d, and stored is %+v", code, w.source.acts)
	}
	if code := posts("2"); code != http.StatusSeeOther || len(w.source.acts) != 1 {
		t.Fatalf("a number below the file is answered %d, and stored is %+v", code, w.source.acts)
	}
	w.carriesOut(w.last())
	is("2", "Limit 2 of the factory, set by ann at")
	applies(1)
	is("1", "Limit 1 instead of 2, held down by remotes.toml, of the factory, set by ann at")
	if text := w.viewAs("ann", plants, key); !strings.Contains(text, `name="back" value="remotes.far.limit"`) {
		t.Errorf("the running setting that is not in force cannot be taken back: %s", text)
	}
}
