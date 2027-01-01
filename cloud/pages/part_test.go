package pages_test

import (
	"maps"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	loads   = "document.querySelector('#main [data-loading]')"
	parts   = "content,menu"
	nowRead = "This part cannot be read now. It is asked for again."
)

func (d *desk) lacks(part string, lacks bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.broken = ""
	if lacks {
		d.broken = part
	}
}

func (d *desk) comesWithout(path string, hold chan struct{}) {
	d.w.t.Helper()
	d.mu.Lock()
	d.holdParts = hold
	d.mu.Unlock()
	d.Run("window.left = true", nil)
	d.Goes(d.base + path)
	d.Await("!window.left && window.tick && " + loads)
}

func only(all, of map[string]string) map[string]string {
	all = maps.Clone(all)
	maps.DeleteFunc(all, func(name, _ string) bool { return of[name] == "" })
	return all
}

func TestAPageCanBeReadAndClickedWhileItsContentLoads(t *testing.T) {
	t.Parallel()
	w := hub(t, nil)
	w.makes()
	w.restart()
	d := w.desk(home)
	paths := []string{listed + "/sto_1"}
	for _, view := range viewsOf(w.page(home)) {
		paths = append(paths, view.href)
	}
	if len(paths) < 12 {
		t.Fatalf("only %d pages are opened", len(paths))
	}
	for i, path := range paths {
		width := []int{360, 1440}[i%2]
		d.Look(width, 900, "light", "reduce")
		hold := make(chan struct{})
		d.requests()
		d.comesWithout(path, hold)
		d.is(path+" says that its content loads", loads+".querySelector('[role=status]').innerText === 'Loading.' && "+loads+".getAttribute('aria-busy') === 'true'")
		d.is(path+" has its menu and its search", "document.querySelectorAll('.views a').length > 7 && !document.querySelector('tr.row') && "+loads+".querySelector('noscript').textContent.includes('whole=1')")
		if width == 1440 {
			d.Run("document.querySelector('.find input').focus()", nil)
			d.Type("haiku")
		}
		at := map[string]string{}
		d.Run(placed, &at)
		close(hold)
		d.Wait("!" + loads)
		after := map[string]string{}
		if d.Run(placed, &after); len(at) < 2 || width == 1440 && len(at) < 12 || !maps.Equal(at, only(after, at)) {
			t.Errorf("at %d pixels %s has %v while its content loads, and then %v", width, path, at, after)
		}
		d.is(path+" keeps what was typed", "innerWidth < 1440 || document.activeElement === document.querySelector('.find input') && document.activeElement.value === 'haiku'")
		if got := d.requests(); got != "page "+parts {
			t.Errorf("%s asks for %q when it is opened", path, got)
		}
	}
	d.Look(1440, 900, "light", "reduce")
	hold := make(chan struct{})
	d.comesWithout(home, hold)
	d.Click(entry(listed))
	d.Await("location.pathname === '" + listed + "' && " + loads)
	close(hold)
	d.Wait("document.querySelector('#s-sto_1')")
}

func TestARefreshAsksOnlyForThePartThatChanged(t *testing.T) {
	t.Parallel()
	w := busy(t)
	w.source.beat(w.source.hosts...)
	d := w.desk(home + "members")
	asks := func(what, want string) {
		t.Helper()
		if got := d.tick(10 * time.Second); got != want {
			t.Errorf("%s: the page asks for %q, and not %q", what, got, want)
		}
	}
	const menu = "document.querySelector('.views a[href$=\"/stories\"] .count').textContent"
	d.Run("window.content = document.querySelector('.entries').firstElementChild, window.count = "+menu, nil)
	asks("nothing new", "changes")
	d.change(func() { w.create("sto_9", engine.Created{Title: "Elegy"}) })
	asks("a story comes while Members is open", "changes menu")
	d.is("the menu counts the story", menu+" !== count && content.isConnected")

	d.open(listed + "/sto_5")
	asks("nothing new", "changes")
	tells := func(id string) {
		_, err := w.book.Tell(id, "Mind the metre", keeper)
		w.must(err)
	}
	d.change(func() { tells("sto_9") })
	asks("another story gets a message", "changes")
	d.change(func() { tells("sto_5") })
	asks("the story gets a message", "changes content")
	d.is("the message is there", "document.querySelector('.entries').innerText.includes('Mind the metre')")
	d.Click("#refresh button")
	d.Run("tick(1000)", nil)
	d.Wait(quiet)
	if got := d.requests(); got != "changes" {
		t.Errorf("with nothing new a press asks for %q", got)
	}
}

func TestAPartThatCannotBeReadSaysSoAndIsAskedForAgain(t *testing.T) {
	t.Parallel()
	w := filled(t)
	d := w.desk(home)
	for _, part := range []string{"content", "menu"} {
		t.Run(part, func(t *testing.T) {
			d.lacks(part, true)
			d.Run("window.left = true", nil)
			d.Goes(d.base + listed)
			place := loads + ".innerText"
			if part == "menu" {
				place = "document.querySelector('.views').innerText"
			}
			d.Await("!window.left && window.tick && " + quiet + " && " + place + ".includes('" + nowRead + "')")
			if part == "content" {
				d.is("the menu is there", "/\\d/.test(document.querySelector('.views a[href$=\"/stories\"] .count').textContent) && !document.querySelector('.views .bone')")
			} else {
				d.is("the content is there", "document.querySelector('#s-sto_5')")
			}
			d.lacks(part, false)
			d.Run("void tick(10000)", nil)
			d.Await("document.querySelector('#s-sto_5') && !" + loads + " && !document.querySelector('.views .bone') && !document.querySelector('#main').innerText.includes('" + nowRead + "')")
		})
	}
}

func TestAPageGoesOnWithACopyOfTheReleaseBefore(t *testing.T) {
	t.Parallel()
	w := filled(t)
	d := w.desk(listed)
	d.mu.Lock()
	d.before = true
	d.mu.Unlock()
	if got := d.tick(10 * time.Second); got != "changes" {
		t.Errorf("with nothing new the page asks the release before for %q", got)
	}
	d.change(func() { w.must(w.book.Reword("sto_5", engine.Created{Title: "A haiku with a new name"}, patron)) })
	d.tick(10 * time.Second)
	d.is("the release before brings what is new", "document.querySelector('#s-sto_5 .title').textContent === 'A haiku with a new name'")
	if got := d.tick(10 * time.Second); got != "changes" {
		t.Errorf("once it is new the page asks for %q", got)
	}

	page := w.get(listed, pages.Sections, "", pages.Refreshes, "1")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "A haiku with a new name") || strings.Contains(page.Body.String(), "data-loading") {
		t.Errorf("a page of the release before that refreshes is answered %d with\n%s", page.Code, page.Body)
	}
	_, mark, _ := strings.Cut(page.Body.String(), `data-mark="`)
	mark, _, _ = strings.Cut(mark, `"`)
	if said := w.get(home + "changes?less").Body.String(); mark == "" || strings.Contains(said, `"due"`) {
		t.Errorf("a page of the release before with the mark %q is told %s", mark, said)
	}
}

func TestAPartIsToldToBeNewOnceItsMomentHasCome(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := filled(t)
		w.must(w.book.Pause("sto_5", "", time.Now().Add(2*time.Hour), "no paper", keeper))
		agent := cloud.Agent{Name: "scribe", Program: "quill", Model: "goose", State: cloud.AtLimit, Until: time.Now().Add(10 * time.Minute), Checked: time.Now()}
		w.source.beat(cloud.Host{ID: 4, Machine: "nut", Prime: true, Serves: true, Seen: time.Now(), Agents: []cloud.Agent{agent}, Offer: offers("2.3.32", "0123abcd", 6, 6, "")})
		_, tokens := w.sections(map[string]string{"active": home, "agents": home + "agents", "tasks": tasks, "members": membersAt})
		became := map[string]time.Duration{}
		for after := range 6 * 6 {
			for name, token := range tokens {
				part := "content"
				if name == "menu" {
					part = name
				}
				if _, is := became[name]; !is && w.isDue(part, token) {
					became[name] = time.Duration(after) * 10 * time.Minute
				}
			}
			time.Sleep(10 * time.Minute)
		}
		for name, want := range map[string]time.Duration{"agents": 10 * time.Minute, "menu": 10 * time.Minute, "tasks": 2 * time.Hour} {
			if became[name] != want {
				t.Errorf("the limit of an agent ends in 10 minutes and a story goes on in two hours, and %s is told after %s, not %s", name, became[name], want)
			}
		}
		if at, is := became["members"]; is {
			t.Errorf("Members, which no moment changes, is told after %s", at)
		}
		time.Sleep(time.Hour)
	})
}
