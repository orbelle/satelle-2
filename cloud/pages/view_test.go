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
	"github.com/orbelle/satelle/v2/engine"
)

type kindOfItem struct{ list, row, item, title string }

func kindsOfItem(t *testing.T) (*world, []kindOfItem) {
	t.Helper()
	w := stocked(t)
	answer, action := w.last().ID, w.itemOf(needs, "sto_asks")
	path := func(to string) string { to, _, _ = strings.Cut(to, "?"); return to }
	return w, []kindOfItem{
		{home, w.rowAt(noServe), path(w.itemOf(home, w.rowAt(noServe))), "nuc: not serving"},
		{needs, "s-sto_asks", path(action), errand.Title},
		{needs, answer, home + "acts/" + answer, ""},
		{home, "s-sto_runs", listed + "/sto_runs", "Title of sto_runs"},
		{needs, "queue-monday", home + "queues/monday", "Queue monday"},
		{wanted, "s-sto_90", listed + "/sto_90", "One gate less"},
		{plants, "machine-4", home + "machines/machine-4", "home"},
		{tasks, "workflow-sweeping", tasks + "/workflow-sweeping", "sweeping"},
		{plants, "remote-far", home + "machines/remote-far", "far"},
		{home + "agents", "agent-scribe", home + "agents/agent-scribe", "scribe"},
		{epics, "epic-web", epics + "/epic-web", "A web of words"},
		{performance, "repository-Scriptorium", performance + "/repository-Scriptorium", "Scriptorium"},
		{workflows, "workflow-essay", workflows + "/workflow-essay", "essay"},
		{membersAt, "member-bo", membersAt + "/member-bo", "bo"},
		{home + "slack", "channel-C1", home + "slack/channel-C1", "#wishes"},
	}
}

func TestAPressOnARowShowsTheItemInPlaceOfItsList(t *testing.T) {
	t.Parallel()
	w, kinds := kindsOfItem(t)
	c, _ := w.chromium(home)
	base := originOf(c)
	for _, k := range kinds {
		w.chosen(c, base, k.list, "light", 1440)
		c.Click(fmt.Sprintf("[id=%q] td:last-child", k.row))
		c.Wait("document.readyState === 'complete' && document.querySelector('.item-title')")
		var at struct {
			Path, Title  string
			Alone, Above bool
			Heads        int
		}
		c.Run(fmt.Sprintf(`(() => {
			const title = document.querySelector('.item-title'), back = document.querySelector('.back');
			return {Path: location.pathname, Title: title.innerText, Alone: !document.getElementById(%q), Above: back.getBoundingClientRect().bottom <= title.getBoundingClientRect().top, Heads: document.querySelectorAll('h1').length};
		})()`, k.row), &at)
		if at.Path != k.item || k.title != "" && at.Title != k.title || at.Title == "" || !at.Alone || !at.Above || at.Heads != 1 {
			t.Errorf("a press on %s of %s shows %+v, and not %s at %s", k.row, k.list, at, k.title, k.item)
		}
		c.Click(".back")
		c.Wait(fmt.Sprintf("location.pathname === %q && document.getElementById(%q)", k.list, k.row))
	}
}

var beside = regexp.MustCompile(`<a rel="(prev|next)" href="([^"]+)"`)

func besideOf(body string) (before, after string) {
	for _, m := range beside.FindAllStringSubmatch(body, -1) {
		if to := html.UnescapeString(m[2]); m[1] == "prev" {
			before = to
		} else {
			after = to
		}
	}
	return before, after
}

func TestAnItemLeadsToTheOneBeforeAndAfterItInItsListAcrossPages(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.source.beat(working(4, "home"), cloud.Host{ID: 5, Machine: "nuc", Seen: beaten, Offer: working(5, "nuc").Offer})
	for i := range 130 {
		w.create(fmt.Sprintf("sto_%03d", i), engine.Created{Title: fmt.Sprintf("Verse %d", i), Category: "verse"})
		w.create(fmt.Sprintf("sto_x%03d", i), engine.Created{Title: "Another", Category: "prose"})
	}
	for i := range 30 {
		w.asks(fmt.Sprintf("sto_a%02d", i), errand)
	}
	w.queued("sto_x000")
	rows := func(path string) (keys, to []string) {
		body := w.page(path)
		return entriesOf(body), leadsOf(body)
	}
	cut := func(to string) string { to, _, _ = strings.Cut(to, "?"); return to }
	for _, c := range []struct {
		name  string
		pages []string
	}{
		{"a filtered list", []string{listed + "?category=verse", listed + "?category=verse&page=2"}},
		{"Actions", []string{needs, needs + "?page=2"}},
		{"Active", []string{home, home + "?actions=2"}},
	} {
		var keys, all []string
		on := map[string]int{}
		for i, path := range c.pages {
			some, to := rows(path)
			for n, key := range some {
				if !slices.Contains(keys, key) {
					on[key] = i
					keys, all = append(keys, key), append(all, to[n])
				}
			}
		}
		if len(keys) < 31 {
			t.Fatalf("%s has only %q", c.name, keys)
		}
		if c.name == "Active" {
			moved := slices.IndexFunc(keys, func(key string) bool {
				return !strings.HasPrefix(key, "trouble-") && !strings.HasPrefix(key, "sto_a") && key != "queue-monday"
			})
			if moved >= 0 {
				keys, all = keys[:moved], all[:moved]
			}
		}
		at := all[0]
		for i, key := range keys {
			body := w.page(at)
			before, after := besideOf(body)
			if cut(at) != cut(all[i]) {
				t.Fatalf("%s: item %d is %s, and not %s", c.name, i, at, all[i])
			}
			if i == 0 && before != "" || i > 0 && cut(before) != cut(all[i-1]) {
				t.Errorf("%s: before %s is %q", c.name, key, before)
			}
			if i+1 < len(all) && cut(after) != cut(all[i+1]) || c.name != "Active" && i+1 == len(all) && after != "" {
				t.Errorf("%s: after %s is %q", c.name, key, after)
			}
			if i == 0 || i == len(all)-1 {
				back := html.UnescapeString(regexp.MustCompile(`<a class="back" href="([^"]+)"`).FindStringSubmatch(body)[1])
				list, mark, _ := strings.Cut(back, "#")
				if found := entriesOf(w.page(list)); !slices.Contains(found, key) || mark != key && mark != "s-"+key {
					t.Errorf("%s: the arrow of %s leads to %s, with the rows %q", c.name, key, back, found)
				}
			}
			at = after
		}
	}
}

func TestAnAddressOfAListThatIsNoneOfTheFactoryIsNotFollowed(t *testing.T) {
	t.Parallel()
	w := filled(t)
	back := func(in string) string {
		return html.UnescapeString(regexp.MustCompile(`<a class="back" href="([^"]+)"`).FindStringSubmatch(w.page(listed + "/sto_1?in=" + url.QueryEscape(in)))[1])
	}
	usual := back("")
	for _, in := range []string{"https://elsewhere.example/", "//elsewhere.example/stories", "/f/fac_2/stories", "../fac_2/stories", "stories/sto_2", "nowhere", "javascript:alert(1)", "stories?%zz", "epics/epic-none", "stories?q=" + strings.Repeat("x", 2000)} {
		if got := back(in); got != usual {
			t.Errorf("with the list %q the way back leads to %s, and not to %s", in, got, usual)
		}
	}
	if got := back("stories?category=verse"); !strings.HasPrefix(got, listed+"?") || !strings.Contains(got, "category=verse") {
		t.Errorf("with a list of the factory the way back leads to %s", got)
	}
}

func TestEachKindOfItemShowsWhatItNeedsAndNoEmptyField(t *testing.T) {
	t.Parallel()
	w, kinds := kindsOfItem(t)
	const field, clear = "Message the orchestrator about this story", "It is then gone for you"
	parts := map[string][]string{
		w.rowAt(noServe):         {"Kind limit Who orchestrator What follows Takes no work", "Why its serve does not run", "Since 20", "Machines nuc", clear},
		"s-sto_asks":             append([]string{errand.Reason, "waiting :", "Open the story that waits: Title of sto_asks", " Done "}, errand.Steps...),
		"s-sto_runs":             {"step :inking", "Runs now", "Checks", field, "Way", "Ledger", "ID sto_runs", "workflow :"},
		"s-sto_90":               {"Request Who asked", "Decline", "The critic is slow.", "Ledger"},
		"machine-4":              {"State", "Places", "Version", "Last seen", "Running settings", "Change"},
		"workflow-sweeping":      {"Started by schedule dust", "sweep script sweep", "State waits", "When every 6h", "Workflow sweeping", "No run has ended.", "Hold schedule dust"},
		"remote-far":             {"Machines 0", "Running settings", "Change"},
		"agent-scribe":           {"at its limit", "home", "Its stories"},
		"epic-web":               {"Tag aim:web", "Stories 0 done, 3 open", "Title of sto_runs"},
		"repository-Scriptorium": {"Finished", "Complied"},
		"workflow-essay":         {"Started by the default", "inking agent scribe checks: critic, patron on fail: limbo", "shelf waits in queue monday"},
		"member-bo":              {"Role", "May", "Comes in", "Last here", "Give this role", "Take out"},
		"channel-C1":             {"raises no request", "Stop listening"},
	}
	is := func(w *world, name, path string, want []string) {
		t.Helper()
		view := viewIn(w.page(path))
		text := words(view)
		w.has("the view of "+name, text, want...)
		for _, one := range []string{field, clear} {
			if !slices.Contains(want, one) && strings.Contains(text, one) {
				t.Errorf("the view of %s has what is not its own, %q: %s", name, one, text)
			}
		}
		for _, m := range regexp.MustCompile(`(?s)<dt[^>]*>(.*?)</dt><dd[^>]*>(.*?)</dd>`).FindAllStringSubmatch(view, -1) {
			if words(m[1]) == "" || words(m[2]) == "" {
				t.Errorf("the view of %s has the field %q with %q", name, words(m[1]), words(m[2]))
			}
		}
	}
	for _, k := range kinds {
		want := parts[k.row]
		if k.row == "s-sto_90" {
			want = append(want, field)
		}
		is(w, k.row, k.item, want)
	}
	carries := filled(t)
	carries.create("sto_text", engine.Created{Title: "A text", Text: "Rain on the roof."})
	carries.must(carries.book.Do(carries.offer(), patron, ""))
	is(carries, "a story", listed+"/sto_text", []string{"Text Rain on the roof.", "step :idea", "Checks 0 of 1 passed", field})
	is(carries, "a story that a task carries", listed+"/sto_4", []string{"Carried by tsk_1", "Gates", "worthy", field})
	is(carries, "a task", listed+"/tsk_1", []string{"step :rolling", "Queue monday", "Carries 1 Ballad", field})

	asks := wished(t)
	_, err := asks.book.WriteMessage("ask_1", "Which feast?", keeper)
	asks.must(err)
	text := words(viewIn(asks.page(listed + "/ask_1")))
	asks.has("the view of a request", text, "Request", "Source", "A song for the feast", "Which feast?", "The song")
	if strings.Contains(text, clear) {
		t.Errorf("a request offers what is not its own: %s", text)
	}
}

func TestTheViewHasWhatTheRowLeavesOut(t *testing.T) {
	t.Parallel()
	w := stocked(t)
	answer := w.last().ID
	for _, id := range []string{"sto_asks", "sto_told"} {
		w.must(w.book.Describe(id, "verse", nil, patron))
	}
	asks := wished(t)
	for _, c := range []struct {
		w               *world
		list, key, says string
	}{
		{w, needs, "s-sto_asks", "Category verse"},
		{w, needs, answer, "Category verse"},
		{w, wanted, "s-sto_90", "Who asked cy"},
		{w, home, w.rowAt(atLimit), "Until 20"},
		{asks, asked, "s-ask_1", "Source slack"},
		{asks, asked, "s-ask_1", "Progress "},
	} {
		row, view := words(c.w.line(c.list, c.key)), c.w.openedAt(c.list, c.key)
		if strings.Contains(row, c.says) {
			t.Errorf("the row %s of %s says %q itself: %s", c.key, c.list, c.says, row)
		}
		c.w.has("the view of "+c.key, view, c.says)
	}
}

func TestAnAddressOfAnOpenedRowLeadsToItsItem(t *testing.T) {
	t.Parallel()
	w, kinds := kindsOfItem(t)
	leads := func(path, item, list string) {
		t.Helper()
		rec := w.get(path)
		for hops := 0; rec.Code == http.StatusFound && hops < 2 && !strings.HasPrefix(rec.Header().Get("Location"), item); hops++ {
			rec = w.get(rec.Header().Get("Location"))
		}
		to, err := url.Parse(rec.Header().Get("Location"))
		w.must(err)
		if rec.Code != http.StatusFound || to.Path != item || to.Query().Get("in") != list {
			t.Errorf("%s answers %d and leads to %s, and not to %s of the list %q", path, rec.Code, to, item, list)
			return
		}
		if got := w.get(to.String()); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `<h1 class="item-title"`) {
			t.Errorf("%s leads to %s, which answers %d", path, to, got.Code)
		}
	}
	for _, k := range kinds {
		list := strings.TrimPrefix(k.list, home)
		if list == "" {
			list = "?"
		}
		leads(opens(k.list, k.row), k.item, list)
	}
	leads(listed+"?category=&q=title&open=sto_runs&page=1", listed+"/sto_runs", "stories?q=title")
	leads(home+"?open=sto_waits&open=sto_runs", listed+"/sto_runs", "?")
	leads(epics+"?open=epic-web&open=in-web%3Asto_runs", listed+"/sto_runs", "epics")
	leads(home+"running?open=sto_runs", listed+"/sto_runs", "stories?show=running")
	leads(home+"status?open=machine-5", home+"machines/machine-5", "status")
	leads(performance+"?days=28&open=repository-Scriptorium", performance+"/repository-Scriptorium", "performance?days=28")
	for _, path := range []string{home + "?open=nothing", listed + "?open=sto_none", plants + "?open=machine-99"} {
		if rec := w.get(path); rec.Code != http.StatusOK || len(rowsOf(rec.Body.String())) == 0 {
			t.Errorf("%s names nothing, and answers %d with %d rows", path, rec.Code, len(rowsOf(rec.Body.String())))
		}
	}
	if rec := w.get(home + "queues/monday"); rec.Code != http.StatusOK {
		t.Errorf("the older address of a queue answers %d", rec.Code)
	}
}

func TestAnItemThatEndsWhileItIsOpenSaysSoAndStays(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first, second := working(4, "home"), working(5, "nuc")
	second.Serves = false
	w.source.beat(first, second)
	w.source.crew = staffed()
	w.create("sto_1", engine.Created{Title: "Ode"})
	action := w.asks("sto_2", errand)
	w.finds(away())
	limit, _, _ := strings.Cut(w.itemOf(home, w.rowAt(noServe)), "?")
	d := w.desk(listed + "/sto_1")
	for _, c := range []struct {
		path, says string
		ends       func()
		typed      bool
	}{
		{listed + "/sto_1", "This story ended at binned", func() { w.must(w.book.Move("sto_1", "binned", "", "no", patron)) }, true},
		{w.itemOf(needs, "sto_2"), "bo answered it at ", func() { w.must(w.book.Reply(action, engine.ReplyDone, "", bo)) }, true},
		{limit, "This action is over, since ", func() { w.finds() }, false},
		{home + "machines/machine-5", "There is no such machine here now.", func() { w.source.beat(first) }, false},
	} {
		d.open(c.path)
		d.Run("window.stays = true; window.note = document.querySelector('.entries textarea'); if (note) { note.value = 'half of a no'; note.focus(); }", nil)
		d.requests()
		d.change(c.ends)
		if got := d.tick(10 * time.Second); got != "changes page" {
			t.Errorf("once %s ended it asks for %q", c.path, got)
		}
		d.is(c.path+" says that it ended", fmt.Sprintf("window.stays && location.pathname + location.search === %q && [...document.querySelectorAll('.over')].some(e => e.checkVisibility() && e.textContent.includes(%q))", c.path, c.says))
		d.is(c.path+" has its title and its way back", "document.querySelector('.item-title').innerText && document.querySelector('.back')")
		if c.typed {
			d.is(c.path+" keeps what is typed", "note.isConnected && note.value === 'half of a no' && document.activeElement === note")
		}
		w.shows(c.path, c.says)
	}
	w.source.crew.People = slices.DeleteFunc(w.source.crew.People, func(p cloud.Person) bool { return p.Name == "bo" })
	w.shows(membersAt+"/member-bo", "There is no such member here now.")
	if rec := w.get(home + "needs/sto_2/999"); rec.Code != http.StatusNotFound {
		t.Errorf("an action that never was answers %d", rec.Code)
	}
}

func TestAnItemIsReachedReadAndLeftByKeyboardWithoutScriptsAt360PixelsInBothThemes(t *testing.T) {
	t.Parallel()
	w, kinds := kindsOfItem(t)
	c, _ := w.chromium(home)
	base := originOf(c)
	c.Scripts(false)
	reach := func(what, selector string) {
		t.Helper()
		for range 150 {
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
	readable := func(what, scheme string) {
		t.Helper()
		c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"'); document.fonts.ready.then(() => true)", nil)
		var bad []string
		if c.Run(unreadable, &bad); len(bad) != 0 {
			t.Errorf("%s, %s: these are below 4.5:1: %q", what, scheme, bad)
		}
		if c.Run(`[...document.querySelectorAll('.to-items a')].map(e => e.getBoundingClientRect()).filter(r => r.width < 44 || r.height < 44 || r.right > innerWidth).map(r => r.width + ' x ' + r.height)
			.concat([document.documentElement, ...document.querySelectorAll('.panel, .table-scroll')].filter(e => e.scrollWidth > e.clientWidth).map(e => e.localName + '.' + e.className))`, &bad); len(bad) != 0 {
			t.Errorf("%s, %s: too small to press, or wider than there is room: %q", what, scheme, bad)
		}
	}
	for i, k := range kinds {
		scheme := []string{"light", "dark"}[i%2]
		w.chosen(c, base, k.list, scheme, 360)
		reach("the row "+k.row, fmt.Sprintf("[id=%q] .title", k.row))
		c.Press("Enter")
		c.Wait("document.readyState === 'complete' && document.querySelector('.item-title')")
		readable(k.item, scheme)
		c.Look(360, 900, map[string]string{"light": "dark", "dark": "light"}[scheme], "reduce")
		readable(k.item, map[string]string{"light": "dark", "dark": "light"}[scheme])
		reach("the way back of "+k.row, ".back")
		c.Press("Enter")
		c.Wait(fmt.Sprintf("document.readyState === 'complete' && location.pathname === %q && document.getElementById(%q)", k.list, k.row))
	}
	w.chosen(c, base, home+"agents", "light", 360)
	reach("an agent", "#agent-scribe .title")
	c.Press("Enter")
	c.Wait("document.querySelector('.to-items [rel]')")
	reach("the one beside it", ".to-items [rel]")
	c.Press("Enter")
	c.Wait("location.pathname.includes('/agents/') && !location.pathname.endsWith('/agent-scribe')")
}

func TestTheTitleOfAnItemIsReadFirst(t *testing.T) {
	t.Parallel()
	w, kinds := kindsOfItem(t)
	c, _ := w.chromium(home)
	base := originOf(c)
	const first = "document.activeElement === document.querySelector('h1.item-title')"
	for _, scripts := range []bool{false, true} {
		c.Scripts(scripts)
		for _, k := range kinds {
			c.Open(base + k.item)
			c.Wait(fmt.Sprintf("location.pathname === %q && document.readyState === 'complete' && %s", k.item, first))
		}
	}
	d := w.desk(listed + "/sto_waits")
	d.change(func() { w.must(w.book.Reword("sto_waits", engine.Created{Title: "A new name"}, patron)) })
	d.tick(10 * time.Second)
	d.is("a refresh leaves the reader at the title", first+" && document.activeElement.innerText === 'A new name'")
	d.open(home)
	d.open(listed + "/sto_waits#messages")
	d.is("an address of a part of the page leads to it", "location.hash === '#messages' && document.querySelector('#messages').getBoundingClientRect().top < innerHeight")
}
