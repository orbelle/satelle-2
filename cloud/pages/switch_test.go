package pages_test

import (
	"fmt"
	"html"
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
	"github.com/orbelle/satelle/v2/staff"
)

const (
	switcher = "button[popovertarget=factories]"
	listOpen = "document.querySelector('#factories').matches(':popover-open')"
	numbered = "document.querySelectorAll('#factories .factory-stand').length"
)

type choice struct {
	name, href, stand string
	here              bool
}

var (
	aChoice = regexp.MustCompile(`(?s)<li id="factory-[^"]*">(.*?)</li>`)
	aName   = regexp.MustCompile(`<span class="factory-name">(.*?)</span>`)
	aWay    = regexp.MustCompile(`<a href="([^"]*)"`)
	aTile   = regexp.MustCompile(`<li class="panel tile"><h2>(?:<a [^>]*>)?([^<]*)<`)
	anAsk   = regexp.MustCompile(`data-ask="(/f/switch[^"]*)"`)
)

func choicesOf(body string) (all []choice) {
	for _, m := range aChoice.FindAllStringSubmatch(between(body, `<div id="factories"`, "</ul>"), -1) {
		c := choice{name: html.UnescapeString(aName.FindStringSubmatch(m[1])[1]), here: strings.Contains(m[1], `aria-current="true"`)}
		if link := aWay.FindStringSubmatch(m[1]); link != nil {
			c.href = html.UnescapeString(link[1])
		}
		if _, stand, found := strings.Cut(m[1], `<span class="factory-stand">`); found {
			c.stand = words(stand)
		}
		all = append(all, c)
	}
	return all
}

func namesOf(all []choice) (names []string) {
	for _, c := range all {
		names = append(names, c.name)
	}
	return names
}

func (w *world) beside(id, name string, changes ...func(*engine.Set)) *world {
	w.t.Helper()
	w.source.factories = append(w.source.factories, pages.Factory{ID: id, Name: name})
	w.source.events[id] = nil
	book, err := engine.Open(store{w.source, id}, "desk", time.Now)
	w.must(err)
	other := &world{t: w.t, source: w.source, book: book, handler: w.handler}
	other.apply(func(*engine.Set) {})
	for _, change := range changes {
		other.apply(change)
	}
	return other
}

func (w *world) unread(id, name string) {
	w.t.Helper()
	w.beside(id, name)
	w.must(w.source.settled(w.t.Context()))
	w.source.closed = id
}

func (w *world) counted(path string, header ...string) []choice {
	w.t.Helper()
	ask := anAsk.FindStringSubmatch(w.lands(path, header...).Body.String())
	if ask == nil {
		w.t.Fatalf("%s has no list of factories", path)
	}
	return choicesOf(w.get(html.UnescapeString(ask[1]), header...).Body.String())
}

func full(set *engine.Set) {
	ruled(set)
	set.Inbox = &engine.Inbox{Workflow: "wish", Status: []engine.InboxStatus{{Name: "open", Steps: []string{"heard"}, New: true}, {Name: "over", Steps: []string{"granted", "denied"}}}}
	set.Epics = &engine.Epics{Tag: "aim"}
}

func TestTheNameOfTheFactoryListsTheFactoriesInTheOrderOfTheirPageAndMarksTheOpenOne(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.apply(full)
	w.source.crew, w.source.slack, w.source.github = staffed(), &cloud.SlackLink{}, &cloud.GitHubLink{}
	w.source.acts = []cloud.Act{{ID: idOf(1), By: "ann", What: cloud.ActNew, Story: &cloud.Story{Title: "Ode"}, Made: time.Now()}}
	w.beside("fac_2", "Atelier")
	w.beside("fac_3", "Bindery")
	slices.Reverse(w.source.factories)
	var order []string
	for _, m := range aTile.FindAllStringSubmatch(w.page("/f/"), -1) {
		order = append(order, m[1])
	}
	if len(order) != 3 {
		t.Fatalf("the page Factories has %q", order)
	}
	for _, path := range []string{"", "now", "needs", "inbox", "process", "stories", "stories?category=verse", "stories/sto_1", "epics", "performance", "workflows", "machines", "tasks", "agents", "status", "members", "slack", "github", "acts/" + idOf(1)} {
		head := header(w.page(home + path))
		all := choicesOf(head)
		if !slices.Equal(namesOf(all), order) || !strings.Contains(head, `popovertarget="factories" title="Scriptorium"><span>Scriptorium</span>`) {
			t.Errorf("the header of %q lists %q, and the page Factories %q:\n%s", path, namesOf(all), order, head)
		}
		for _, c := range all {
			if c.here != (c.name == "Scriptorium") || c.href == "" || c.here && c.href != home {
				t.Errorf("on %q the row is %+v", path, c)
			}
		}
		if last := linksOf(between(head, `<div id="factories"`, "</div>")); len(last) != 4 || !strings.Contains(between(head, "</ul>", "</div>"), `<a href="/f/">Factories</a>`) {
			t.Errorf("on %q the last entry does not lead to Factories: %v", path, last)
		}
	}
}

func TestARowSaysWhetherItsFactoryIsActiveAndHowManyActionsWaitForAPerson(t *testing.T) {
	t.Parallel()
	w := filled(t)
	_, err := w.book.Tell("sto_5", "Hold it", keeper)
	w.must(err)
	one := w.beside("fac_2", "Atelier")
	one.create("sto_1", engine.Created{Title: "Ode"})
	one.toPatron("sto_1")
	none := w.beside("fac_3", "Bindery")
	none.create("sto_1", engine.Created{Title: "Ode"})
	_, err = none.book.Tell("sto_1", "Hold it", keeper)
	w.must(err)
	none.shows("/f/fac_3/", "Actions 1")
	w.unread("fac_4", "Cellar")
	for _, c := range []struct {
		word, first, second, third string
		host                       cloud.Host
	}{
		{"no machine", "3 actions wait", "2 actions wait", "1 action waits", cloud.Host{ID: 4, Serves: true, Gone: true}},
		{"active", "2 actions wait", "1 action waits", "0 actions wait", cloud.Host{ID: 4, Serves: true}},
	} {
		w.source.beat(c.host)
		var stands []string
		for _, c := range w.counted(home) {
			stands = append(stands, c.stand)
		}
		if want := []string{c.word + " " + c.first, c.word + " " + c.second, c.word + " " + c.third, "its ledger cannot be read now"}; !slices.Equal(stands, want) {
			t.Errorf("the rows say %q, and not %q", stands, want)
		}
	}

	c, _ := w.chromium(home)
	c.Click(switcher)
	c.Wait(numbered + " === 4")
	var amber []bool
	c.Run(`(() => {
		const probe = document.createElement('i');
		probe.style.color = 'var(--state-waiting)';
		document.body.append(probe);
		const colour = getComputedStyle(probe).color;
		return [...document.querySelectorAll('#factories .factory-stand > span:last-child')].map(e => getComputedStyle(e).color === colour);
	})()`, &amber)
	if !slices.Equal(amber, []bool{true, true, false, false}) {
		t.Errorf("these numbers are amber: %v", amber)
	}
}

func TestAChoiceOpensTheSamePageInTheOtherFactoryAndElseActive(t *testing.T) {
	t.Parallel()
	w := filled(t)
	may := func(change func(*engine.Set), rights ...string) func(*engine.Set) {
		return func(set *engine.Set) {
			change(set)
			set.Roles = map[string][]string{"patron": rights, "admin": staff.Rights()}
			set.People = map[string][]string{"ann": {"patron"}, "dee": {"admin"}}
		}
	}
	w.apply(may(full, staff.Rights()...))
	w.source.staffed, w.source.crew, w.source.slack, w.source.github = true, staffed(), &cloud.SlackLink{}, &cloud.GitHubLink{}
	w.source.crew.GitHub = true
	w.source.acts = []cloud.Act{{ID: idOf(1), By: "ann", What: cloud.ActNew, Story: &cloud.Story{Title: "Ode"}, Made: time.Now()}}
	w.beside("fac_2", "Atelier", may(full, staff.Rights()...))
	w.beside("fac_3", "Bindery", may(func(*engine.Set) {}, "see"))
	w.beside("fac_4", "Cellar", may(full, "manage"))
	w.beside("fac_5", "Dungeon", may(full, "ask"))
	lands := func(from, factory string) string {
		t.Helper()
		for _, c := range choicesOf(w.page(home + from)) {
			if c.name != factory {
				continue
			}
			if c.href == "" {
				return ""
			}
			got := w.get(c.href)
			if to := got.Header().Get("Location"); got.Code == http.StatusFound {
				if code := w.get(to).Code; code != http.StatusOK {
					t.Errorf("from %q the choice of %s ends at %s, which answers %d", from, factory, to, code)
				}
				return to
			}
			return c.href
		}
		t.Fatalf("%q does not list %s", from, factory)
		return ""
	}
	for from, to := range map[string][2]string{
		"":                           {"", ""},
		"now":                        {"", ""},
		"needs":                      {"needs", "needs"},
		"machines":                   {"machines", "machines"},
		"tasks":                      {"tasks", "tasks"},
		"agents":                     {"agents", "agents"},
		"status?open=machine-4":      {"status", "status"},
		"performance?days=7":         {"performance", "performance"},
		"workflows":                  {"workflows", "workflows"},
		"stories":                    {"stories", "stories"},
		"stories?at=sto_1&page=1":    {"stories", "stories"},
		"stories?q=":                 {"stories", "stories"},
		"stories?q=rain":             {"", ""},
		"stories?show=running":       {"", ""},
		"stories?tag=mood%3Awet":     {"", ""},
		"stories?ended=1&open=sto_1": {"", ""},
		"stories/sto_1":              {"", ""},
		"acts/" + idOf(1):            {"", ""},
		"inbox":                      {"inbox", "inbox"},
		"process":                    {"process", ""},
		"epics":                      {"epics", ""},
		"members":                    {"members", ""},
		"slack":                      {"slack", ""},
		"github":                     {"github", ""},
	} {
		for i, factory := range []string{"Atelier", "Bindery"} {
			if got, want := lands(from, factory), fmt.Sprintf("/f/fac_%d/%s", i+2, to[i]); got != want {
				t.Errorf("from %q the choice of %s opens %s, and not %s", from, factory, got, want)
			}
		}
		if got := lands(from, "Cellar"); got != "/f/fac_4/members" && (from != "slack" && from != "github" || got != "/f/fac_4/"+from) {
			t.Errorf("from %q whoever only manages comes to %s", from, got)
		}
		if got := lands(from, "Dungeon"); got != "" {
			t.Errorf("from %q a factory with no page for the person leads to %s", from, got)
		}
	}
	w.source.closed = "fac_2"
	if got := w.get("/f/fac_2/to/inbox").Header().Get("Location"); got != "/f/fac_2/" {
		t.Errorf("while the ledger cannot be read the choice opens %q", got)
	}
	for _, path := range []string{"/f/fac_5/to/machines", "/f/fac_9/to/machines"} {
		if code := w.get(path).Code; code != http.StatusNotFound {
			t.Errorf("%s answers %d", path, code)
		}
	}
}

func TestTheNumbersAreReadWhenTheListOpensAndARefreshLeavesItOpen(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.beside("fac_2", "Atelier").create("sto_1", engine.Created{Title: "Ode"})
	w.beside("fac_3", "Bindery")
	w.must(w.source.settled(t.Context()))
	w.source.listed = 0
	if n := w.reads(home); n != 0 || w.source.listed != 1 {
		t.Errorf("a page reads %d events and the factories %d times", n, w.source.listed)
	}
	d := w.desk(listed)
	d.is("before it opens", numbered+" === 0")
	d.Click(switcher)
	d.Wait(listOpen + " && " + numbered + " === 3")
	if got := d.requests(); got != "list" {
		t.Errorf("the list that opens asks for %q", got)
	}
	d.Press("Tab")
	d.Press("Tab")
	d.Wait("document.activeElement.closest('#factories li')")
	d.Run("window.row = document.activeElement", nil)
	d.change(func() {
		w.must(w.book.Reword("sto_5", engine.Created{Title: "A haiku with a new name"}, patron))
		w.source.mu.Lock()
		w.source.read = 0
		w.source.mu.Unlock()
	})
	if got := d.tick(10 * time.Second); got != "changes page" {
		t.Errorf("a refresh with the list open asks for %q", got)
	}
	w.source.mu.Lock()
	if n := w.source.read; n != 0 {
		t.Errorf("a refresh reads %d events", n)
	}
	w.source.mu.Unlock()
	d.is("after the refresh", listOpen+" && document.activeElement === row && row.isConnected && document.querySelector('#main').textContent.includes('A haiku with a new name') && "+numbered+" === 3")

	d.Press("Escape")
	d.Wait("!" + listOpen)
	d.serve(http.StatusInternalServerError, nil)
	d.Click(switcher)
	d.Wait(listOpen + " && flying(0) === 0")
	d.is("while the numbers cannot be read", numbered+" === 0 && [...document.querySelectorAll('#factories li a')].filter(e => e.checkVisibility()).length === 3")
	d.Press("Escape")
	d.Wait("!" + listOpen)
	d.serve(0, nil)
	d.requests()
	d.Click(switcher)
	d.Wait(listOpen + " && " + numbered + " === 3")
	if got := d.requests(); got != "list" {
		t.Errorf("the list that opens again asks for %q", got)
	}
}

func TestTheMenuAsksForItsNumbersOnlyWhileItIsOpenAndItsTabIsVisible(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.beside("fac_2", "Atelier")
	d := w.desk(home)
	d.serve(http.StatusInternalServerError, nil)
	asks := func(seconds int) int {
		for range seconds {
			d.Run("tick(1000)", nil)
			d.Wait("flying(0) === 0")
		}
		return strings.Count(d.requests(), "list")
	}
	d.Click(switcher)
	d.Wait(listOpen)
	if n := asks(30); n < 2 {
		t.Errorf("the open menu asks %d times in 30 seconds", n)
	}
	d.Run("leave(true)", nil)
	if n := asks(60); n != 0 {
		t.Errorf("in a hidden tab the menu asks %d times", n)
	}
	d.Run("leave(false)", nil)
	if n := asks(30); n < 2 {
		t.Errorf("in a tab that is seen again the menu asks %d times in 30 seconds", n)
	}
	d.Press("Escape")
	d.Wait("!" + listOpen)
	if n := asks(60); n != 0 {
		t.Errorf("the shut menu asks %d times", n)
	}
}

func TestTheMenuOfTheFactoriesWorksWhileTheServerIsSilentAndGetsItsNumbersWhenItAnswers(t *testing.T) {
	t.Parallel()
	const (
		entry = "#factories li:nth-child(2) a"
		chose = "document.querySelector('" + entry + "')"
		names = `(() => {
			const entries = [...document.querySelectorAll('#factories li a')];
			return entries.length === 41 && entries.every(e => e.checkVisibility() && e.getAttribute('href')) &&
				document.querySelector('#factories').innerText.split('\n').map(s => s.trim()).filter(s => s && s !== '✓').join() === [...entries.map(e => e.querySelector('.factory-name').textContent), 'Factories'].join();
		})()`
		looks = "[...document.querySelectorAll('#factories a')].map(e => { const s = getComputedStyle(e); return s.backgroundColor + s.boxShadow; })"
		taken = "(() => { const all = " + looks + "; return all[1] !== before && all.filter(s => s === all[1]).length === 1; })()"
		free  = listOpen + ` && (() => {
			const line = document.querySelector('.taken'), box = line.getBoundingClientRect(), link = line.querySelector('a'), at = link.getBoundingClientRect();
			return line.textContent === '` + noReply + ` Try again' && box.top >= document.querySelector('#factories').getBoundingClientRect().bottom &&
				box.left >= 0 && box.right <= innerWidth && box.bottom <= innerHeight && document.elementFromPoint(at.x + at.width / 2, at.y + at.height / 2) === link;
		})()`
	)
	for width, choose := range map[int]func(m *mute, press bool){
		360: func(m *mute, press bool) {
			if press {
				m.Click(entry)
			} else {
				m.Hover(entry)
			}
		},
		1200: func(m *mute, press bool) {
			if press {
				m.Press("Enter")
			} else {
				m.Press("Tab")
				m.Press("Tab")
				m.Wait("document.activeElement === " + chose)
			}
		},
	} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			t.Parallel()
			w := filled(t)
			for i := range 40 {
				id := fmt.Sprintf("many_%d", i)
				w.source.factories = append(w.source.factories, pages.Factory{ID: id, Name: id})
				w.source.events[id] = w.source.events["fac_1"]
			}
			m := w.mute(width)
			is := func(what, script string) {
				t.Helper()
				ok := false
				if m.Run("Boolean("+script+")", &ok); !ok {
					t.Errorf("%s: it is not so that %s", what, script)
				}
			}
			m.Open(m.base + home)
			m.Run("window.slow = true", nil)
			m.Click(switcher)
			m.Wait(listOpen + " && " + numbered + " === 41")
			m.Press("Escape")
			m.Wait("!" + listOpen)

			m.answers(false)
			m.Click(switcher)
			m.Wait(listOpen)
			is("the menu of a silent server has the names alone", names)
			choose(m, false)
			m.Run(`(() => {
				window.before = `+looks+`[1];
				addEventListener('click', async () => {
					const frame = () => new Promise(requestAnimationFrame);
					await frame();
					window.marked = `+taken+`;
					window.row = document.activeElement;
					await fetch('/arrived');
					await tick(5000);
					await frame();
					window.free = `+free+`;
					await tick(15000);
					window.ended = true;
				}, {capture: true, once: true});
			})()`, nil)
			choose(m, true)
			m.Wait("window.ended")
			is("the chosen entry looks like no other before any time has passed", "marked")
			is("the keyboard is on the chosen entry", "row === "+chose)
			is("the line is free below the open menu after 5 seconds", "free")
			m.Run("tick(5000)", nil)
			is("after a request without an answer the menu has the names alone", listOpen+" && "+names)

			m.Run("window.since = Date.now()", nil)
			m.answers(true)
			came := false
			for i := 0; i < 59 && !came; i++ {
				m.Run("tick(1000)", nil)
				m.Wait("flying(since) === 0")
				m.Run(numbered+" === 41", &came)
			}
			if !came {
				t.Fatal("the numbers do not come within a minute after the server answers again")
			}
			is("when the numbers arrive", listOpen+" && document.activeElement === row && row.isConnected && "+taken)
			m.Click(".taken a")
			m.Wait("location.pathname === '/f/many_0/' && document.querySelector('.factory').title === 'many_0'")
		})
	}
}

func TestTheListOfFactoriesOpensAndShutsByMouseAndKeyboardWithAndWithoutScripts(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.beside("fac_2", "Atelier")
	c, _ := w.chromium(home + "machines")
	base := ""
	c.Run("location.origin", &base)
	const row = "document.querySelector('#factories a').checkVisibility()"
	open, shut := listOpen+" && "+row, "!"+listOpen+" && !"+row
	for _, scripts := range []bool{true, false} {
		c.Scripts(scripts)
		c.Open(base + home + "agents")
		c.Wait(fmt.Sprintf("location.pathname === '%sagents' && document.querySelector('[data-theme-toggle]').hidden === %t", home, !scripts))
		c.Wait(shut)
		for _, beside := range []string{switcher, ".site-footer a"} {
			c.Click(switcher)
			c.Wait(open)
			if beside != switcher {
				c.Run("document.querySelector('.site-footer a').removeAttribute('href')", nil)
			}
			c.Click(beside)
			c.Wait(shut)
		}
		c.Run("document.querySelector('"+switcher+"').focus()", nil)
		c.Press("Enter")
		c.Wait(open)
		c.Press("Enter")
		c.Wait(shut)
		c.Press("Enter")
		c.Wait(open)
		if scripts {
			c.Wait(numbered + " === 2")
		}
		c.Press("Tab")
		c.Wait("document.activeElement === document.querySelector('#factories li a')")
		c.Press("Escape")
		c.Wait(shut + " && document.activeElement.matches('" + switcher + "')")
		c.Press("Enter")
		c.Wait(open)
		c.Press("Tab")
		c.Press("Tab")
		c.Wait("document.activeElement.textContent.includes('Atelier')")
		c.Press("Enter")
		c.Wait("location.pathname === '/f/fac_2/agents' && document.querySelector('.factory').title === 'Atelier'")
	}
}

func TestALongNameOrManyFactoriesScrollTheListAndMoveNothingElse(t *testing.T) {
	t.Parallel()
	w := filled(t)
	w.source.factories[0].Name = strings.Repeat("scriptorium-of-the-northern-abbey-", 6)
	for i := range 40 {
		id := fmt.Sprintf("many_%d", i)
		w.source.factories = append(w.source.factories, pages.Factory{ID: id, Name: id})
		w.source.events[id] = w.source.events["fac_1"]
	}
	c, _ := w.chromium(home)
	base := ""
	c.Run("location.origin", &base)
	const (
		stands = `['main', '.site-header nav', '.account', '.brand', '.factory'].map(s => { const r = document.querySelector(s).getBoundingClientRect(); return [r.x, r.y, r.width, r.height].join(' '); }).join(', ')`
		inside = `(e => { const r = e.getBoundingClientRect(); return r.left >= 0 && r.right <= innerWidth && r.top >= 0 && r.bottom <= innerHeight; })`
	)
	for _, width := range []int{360, 1200} {
		for _, scheme := range []string{"light", "dark"} {
			at := fmt.Sprintf("at %d pixels, %s,", width, scheme)
			c.Look(width, 800, scheme, "reduce")
			c.Open(base + home)
			c.Wait("location.pathname === '" + home + "' && document.querySelector('#refresh button:not([hidden])')")
			c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
			var before, after string
			c.Run(stands, &before)
			c.Click(switcher)
			c.Wait(listOpen + " && " + numbered + " === 41")
			if c.Run(stands, &after); after != before {
				t.Errorf("%s the list moves the page from %s to %s", at, before, after)
			}
			var wrong []string
			c.Run(`(() => {
				const list = document.querySelector('#factories'), wrong = [];
				if (!`+inside+`(list)) wrong.push('the list is not inside the screen');
				if (list.scrollHeight <= list.clientHeight) wrong.push('the list does not scroll');
				if (list.scrollWidth > list.clientWidth) wrong.push('the list scrolls sideways');
				if (document.documentElement.scrollWidth > innerWidth) wrong.push('the page scrolls sideways');
				if (list.getBoundingClientRect().top < document.querySelector('.factory').getBoundingClientRect().bottom) wrong.push('the list covers the name');
				return wrong;
			})()`, &wrong)
			var bad []string
			if c.Run(unreadable, &bad); len(wrong) != 0 || len(bad) != 0 {
				t.Errorf("%s %q, and below 4.5:1 are %q", at, wrong, bad)
			}
			c.Run("document.querySelector('#factories > a').focus()", nil)
			c.Wait(inside + "(document.querySelector('#factories > a')) && scrollY === 0")
			c.Press("Enter")
			c.Wait("location.pathname === '/f/' && document.querySelectorAll('.tile').length === 41")
		}
	}
}

func TestTheListTellsWhoOnlyFollowsNothingOfTheFactoryButItsName(t *testing.T) {
	t.Parallel()
	w := filled(t)
	may := func(rights ...string) func(*engine.Set) {
		return func(set *engine.Set) {
			set.Roles = map[string][]string{"patron": {}, "admin": staff.Rights(), "user": rights}
			set.People = map[string][]string{"ann": {"patron", "admin"}, "cy": {"user"}}
		}
	}
	w.apply(may("ask", "follow"))
	w.beside("fac_2", "Atelier", may("see"))
	w.source.staffed, w.source.person = true, "cy"
	w.source.beat(cloud.Host{ID: 4, Serves: true})
	w.shows(home, "Your requests")
	want := []choice{{"Scriptorium", home, "", true}, {"Atelier", "/f/fac_2/", "active 0 actions wait", false}}
	if got := w.counted(home); !slices.Equal(got, want) {
		t.Errorf("the list says %+v, and not %+v", got, want)
	}
	from := w.counted("/f/fac_2/machines")
	if len(from) != 2 || from[0].stand != "" || w.get(from[0].href).Header().Get("Location") != home {
		t.Errorf("from the other factory the list says %+v", from)
	}
	body := w.get("/f/switch?" + url.Values{"of": {"fac_2"}, "at": {"machines"}}.Encode()).Body.String()
	if row := between(body, `<li id="factory-Scriptorium">`, "</li>"); words(row) != "Scriptorium" || strings.Contains(row, "dot") {
		t.Errorf("the row says %s", row)
	}
}
