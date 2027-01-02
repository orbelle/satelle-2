package pages_test

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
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

func staffedRoles(set *engine.Set) {
	set.Roles = map[string][]string{"patron": {}, "developer": {"ask", "follow", "see", "change"}, "admin": {"ask", "follow", "see", "change", "answer", "manage"}}
	set.People = map[string][]string{"ann": {"patron", "admin"}, "bo": {"developer"}}
}

func settable(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.numbered(nil)
	nut, attic := working(4, "nut"), working(5, "attic")
	w.source.beat(nut, attic)
	return w
}

func (w *world) numbered(most map[string]int) {
	w.t.Helper()
	w.apply(func(set *engine.Set) {
		staffedRoles(set)
		set.MaxStories = most
	})
}

var aControl = regexp.MustCompile(`<(?:input|select|textarea)\b[^>]*>|<button type="submit"`)

func TestMachinesShowsTheValuesInForce(t *testing.T) {
	t.Parallel()
	w := settable(t)
	is := func(when, nut, attic string) {
		t.Helper()
		for key, want := range map[string]string{"machine-4": nut, "machine-5": attic} {
			status := labelsIn(w.line(plants, key))
			_, after, _ := strings.Cut(status, "max :")
			if got, _, _ := strings.Cut(after, " "); got != want {
				t.Errorf("%s the row of %s says at most %q stories, and not %q", when, key, got, want)
			}
		}
	}
	is("before the values of the files are taken over", "", "")
	w.has("before that, the opened machine", w.openedAt(plants, "machine-4"), "The lead has not taken over the values of the files yet")
	w.takesOver(engine.RunningChange{Key: "machine.items", To: "9"})
	is("without a value", "dynamic", "dynamic")
	said := working(5, "attic")
	said.Offer = offertest.Of(`{"max_stories":2}`)
	w.source.beat(working(4, "nut"), said)
	is("with a number that a machine said", "dynamic", "2")
	w.has("the opened machine that said its number", words(w.openedAt(plants, "machine-5")), "Max stories 2 said by the machine when it joined")
	w.source.beat(working(4, "nut"), working(5, "attic"))
	w.sets(patron, "it is small", "nut", "max_stories=1")
	is("with a number for one", "1", "dynamic")
	w.has("the opened machine that goes by its load", words(w.openedAt(plants, "machine-5")), "Max stories dynamic the usual value")
	w.sets(patron, "there is room", "", "max_stories=8")
	is("with a value for every machine", "1", "8")
	w.sets(patron, "it is hot", "nut", "max_stories=3")
	is("with one of its own", "3", "8")
	w.sets(patron, "the accounts bear no more", "", "parallel.limit=5")
	is("with the limit of the factory below it", "3", "5")
	w.has("the opened machine that is held down", w.openedAt(plants, "machine-5"), "Max stories 5 instead of 8, held down by parallel.limit, of every machine, set by ann at")
	w.sets(patron, "it is cool", "nut", "max_stories=")
	is("with that taken back", "5", "5")
	w.numbered(map[string]int{"nut": 4, "attic": 4})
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
	box.Offer = offertest.Of(`{"type":"dedicated"}`)
	w.source.beat(working(4, "nut"), box)
	is := func(when, nut, attic string) {
		t.Helper()
		w.has("the first machine "+when, words(w.openedAt(plants, "machine-4")), "Machine type "+nut)
		w.has("the second machine "+when, words(w.openedAt(plants, "machine-5")), "Machine type "+attic)
		for key, says := range map[string]string{"machine-4": nut, "machine-5": attic} {
			want, _, _ := strings.Cut(says, " ")
			if got := labelsIn(w.line(plants, key)); !strings.Contains(got+" ", " type :"+want+" ") {
				t.Errorf("%s the row of %s says the type %q, and not %q", when, key, got, want)
			}
		}
	}
	is("with nothing set", "balanced the usual value", "server said by the machine when it joined")
	w.apply(func(set *engine.Set) {
		staffedRoles(set)
		set.MachineTypes = map[string]string{"": "balanced", "nut": "dedicated"}
	})
	is("with a file", "server from machines.toml", "balanced from machines.toml")
	w.sets(patron, "it is ours alone", "attic", "machine_type=dedicated")
	is("with a setting", "server from machines.toml", "server of this machine, set by ann at")
}

func TestAnOpenedMachineShowsItsSettingsAndNobodyCanChangeThemThere(t *testing.T) {
	t.Parallel()
	w := settable(t)
	w.takesOver()
	w.sets(patron, "I work at it", "nut", "max_stories=4")
	w.sets(patron, "all of them", "", "machine_type=dedicated")
	for _, person := range []string{"ann", "bo", "eve"} {
		text := w.viewAs(person, plants, "machine-4")
		w.has("the machine opened by "+person, words(text), "Max stories 4 of this machine, set by ann at 20", ": I work at it",
			"Machine type server of every machine, set by ann")
		if n := strings.Count(text, `<section class="settings">`); n != 1 {
			t.Errorf("%s reads %d blocks of settings, and not that of the machine alone", person, n)
		}
		if fields := aControl.FindAllString(text, -1); len(fields) != 0 {
			t.Errorf("%s is offered the fields %q", person, fields)
		}
		for _, o := range forms(text) {
			if o.fields.Get("what") == cloud.ActSetting {
				t.Errorf("%s is offered the form %+v", person, o)
			}
		}
	}
	w.source.acts = []cloud.Act{{ID: idOf(1), By: "ann", What: cloud.ActSetting, About: cloud.AboutMachine("nut"), At: "nut", Reason: "it is hot",
		Settings: []cloud.Setting{{Key: "max_stories", To: "2"}}}}
	w.shows(home+"acts/"+idOf(1), "set max_stories to 2 on nut")
}

func TestAChangeOfARunningSettingIsRefusedWhoeverSendsItAndNothingIsKept(t *testing.T) {
	t.Parallel()
	w := settable(t)
	w.takesOver()
	w.sets(patron, "I work at it", "nut", "max_stories=4")
	const refused = "No page changes a running setting. Change machines.toml, or run satelle setting at a terminal."
	for _, person := range []string{"ann", "bo", "eve"} {
		w.source.person, w.source.staffed = person, person != "eve"
		for name, asked := range map[string]url.Values{
			"a number":   {"set.max_stories": {"3"}},
			"a type":     {"set.machine_type": {"dedicated"}},
			"taken back": {"back": {"max_stories"}},
			"no key":     {"back": {""}},
		} {
			asked["what"], asked["about"], asked["at"], asked["reason"] = []string{cloud.ActSetting}, []string{cloud.AboutMachine("nut")}, []string{"nut"}, []string{"why"}
			if got := w.post(offered{action: home + "acts/" + idOf(1), fields: asked}); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), refused) {
				t.Errorf("%s of %s is answered %d: %s", name, person, got.Code, got.Body)
			}
		}
		_, err := w.answers().Ask(t.Context(), "fac_1", cloud.Act{ID: idOf(2), What: cloud.ActSetting, About: cloud.AboutMachine("nut"), At: "nut", Reason: "why",
			Settings: []cloud.Setting{{Key: "max_stories", To: "3"}}})
		if err == nil || err.Error() != refused {
			t.Errorf("a client of %s is answered %v", person, err)
		}
	}
	if len(w.source.acts) != 0 {
		t.Errorf("stored is %+v", w.source.acts)
	}
}

func TestTheViewOfAMachineShowsWhatTheFileSaysBesideASettingThatDiffers(t *testing.T) {
	t.Parallel()
	const byAnn = ", set by ann at 20"
	for name, c := range map[string]struct {
		most     map[string]int
		types    map[string]string
		said     string
		stories  int
		at, set  string
		later    map[string]int
		in, says string
	}{
		"a number of its own in the file":       {most: map[string]int{"": 4, "nut": 6}, at: "nut", set: "max_stories=2", in: "Max stories 2 of this machine", says: "machines.toml says 6"},
		"the number for all in the file":        {most: map[string]int{"": 4}, set: "max_stories=3", in: "Max stories 3 of every machine", says: "machines.toml says 4"},
		"dynamic below the number":              {most: map[string]int{"": 4}, at: "nut", set: "max_stories=-1", in: "Max stories dynamic up to 4 not more than the number in machines.toml, of this machine", says: "machines.toml says 4"},
		"dynamic in the file":                   {most: map[string]int{"": -1}, at: "nut", set: "max_stories=3", in: "Max stories 3 of this machine", says: "machines.toml says dynamic"},
		"held down by a later file":             {at: "nut", set: "max_stories=8", later: map[string]int{"": 4}, in: "Max stories 4 instead of 8, held down by machines.toml, of this machine", says: "machines.toml says 4"},
		"no number in the file":                 {at: "nut", set: "max_stories=2", in: "Max stories 2 of this machine", says: "machines.toml says nothing, and the usual value is dynamic"},
		"a number that only the machine said":   {stories: 2, at: "nut", set: "max_stories=3", in: "Max stories 3 of this machine", says: "machines.toml says nothing, and the machine said 2 when it joined"},
		"a type in the file":                    {types: map[string]string{"": "dedicated"}, at: "nut", set: "machine_type=balanced", in: "Machine type balanced of this machine", says: "machines.toml says server"},
		"the type in the file, by its old name": {types: map[string]string{"": "dedicated"}, at: "nut", set: "machine_type=server", in: "Machine type server of this machine"},
		"a type that only the machine said":     {said: "dedicated", at: "nut", set: "machine_type=balanced", in: "Machine type balanced of this machine", says: "machines.toml says nothing, and the machine said server when it joined"},
		"a type that nothing says":              {at: "nut", set: "machine_type=dedicated", in: "Machine type server of this machine", says: "machines.toml says nothing, and the usual value is balanced"},
		"the number that is in the file":        {most: map[string]int{"": 4}, at: "nut", set: "max_stories=4", in: "Max stories 4 of this machine"},
		"the type that the machine has said":    {said: "dedicated", at: "nut", set: "machine_type=dedicated", in: "Machine type server of this machine"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			nut := working(4, "nut")
			if c.said != "" {
				nut.Offer = offertest.Of(`{"type":"` + c.said + `"}`)
			}
			if c.stories != 0 {
				nut.Offer = offertest.Of(fmt.Sprintf(`{"max_stories":%d}`, c.stories))
			}
			w.source.beat(nut)
			w.takesOver()
			w.apply(func(set *engine.Set) {
				staffedRoles(set)
				set.MaxStories, set.MachineTypes = c.most, c.types
			})
			w.sets(patron, "it is hot", c.at, c.set)
			if c.later != nil {
				w.numbered(c.later)
			}
			text := words(w.openedAt(plants, "machine-4"))
			w.has("the opened machine", text, c.in+byAnn)
			if c.says != "" {
				w.has("the opened machine", text, ": it is hot "+c.says)
			} else if strings.Contains(text, "machines.toml says") {
				t.Errorf("a value that does not differ is shown with another one:\n%s", text)
			}
		})
	}
}

func TestTheSettingsOfAMachineAreReadWithoutScriptsOnANarrowScreenInBothThemes(t *testing.T) {
	t.Parallel()
	w := settable(t)
	w.takesOver()
	w.sets(patron, "all of them", "", "machine_type=dedicated")
	w.sets(patron, "I work at it", "nut", "max_stories=2")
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
	for _, scheme := range []string{"light", "dark"} {
		w.chosen(c, base, plants, scheme, 360)
		reach("the machine", "#machine-4 .title")
		c.Press("Enter")
		c.Wait("document.querySelector('.item-title') && document.querySelector('.settings')")
		c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
		var wide []string
		c.Run(`[document.documentElement, ...document.querySelectorAll('.entries, .entries .panel, .entries .panel *')].filter(e => e.getClientRects().length && (e.getBoundingClientRect().right > innerWidth || getComputedStyle(e).display !== 'inline' && e.localName !== 'option' && e.scrollWidth > e.clientWidth + 1)).map(e => e.localName + '.' + e.className + ' ' + e.textContent.trim().slice(0, 40))`, &wide)
		if len(wide) != 0 {
			t.Errorf("%s: at 360 pixels these are cut or too wide: %q", scheme, wide)
		}
		var bad []string
		if c.Run(fmt.Sprintf(browsertest.Unreadable, ".settings *"), &bad); len(bad) != 0 {
			t.Errorf("%s: these are below 4.5:1: %q", scheme, bad)
		}
		if dir := os.Getenv("SATELLE_TEST_SHOTS"); dir != "" {
			c.Shoot(filepath.Join(dir, "settings-"+scheme+".png"))
		}
	}
}

func TestNobodyChangesARemoteThroughThePages(t *testing.T) {
	t.Parallel()
	w := settable(t)
	w.source.staffed = true
	w.hadRemotes()
	for _, c := range []struct {
		fields url.Values
		code   int
	}{
		{url.Values{"what": {"setting"}, "about": {"remote far"}, "set.remotes.far.on": {"false"}, "reason": {"why"}}, http.StatusForbidden},
		{url.Values{"what": {"setting"}, "about": {"remote far"}, "set.remotes.far.limit": {"1"}, "reason": {"why"}}, http.StatusForbidden},
		{url.Values{"what": {"remote"}, "about": {"far"}, "to": {"off"}}, http.StatusBadRequest},
		{url.Values{"what": {"remote"}, "about": {"rem_works"}, "to": {"stop"}}, http.StatusBadRequest},
	} {
		if got := w.post(offered{action: home + "acts/" + idOf(1), fields: c.fields}); got.Code != c.code {
			t.Errorf("%v is answered %d: %s", c.fields, got.Code, got.Body)
		}
	}
	if len(w.source.acts) != 0 {
		t.Errorf("stored is %+v", w.source.acts)
	}
}
