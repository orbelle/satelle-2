package pages_test

import (
	"fmt"
	"html"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

var aTool = regexp.MustCompile(`(?s)<a href="([^"]*)"(?: aria-label="([^"]*)")?>(.*?)</a>`)

var formOf = map[string]string{
	"Answer":                   `<button type="submit" name="answer"`,
	"Message the orchestrator": `name="what" value="tell"`,
	"Write to whoever asked":   `name="what" value="message"`,
	"Decline":                  `name="what" value="decline"`,
	"Change it":                `<input name="title"`,
	"Contributors":             `name="to" value="add"`,
	"Take back":                `>Take back</button>`,
	"Clear":                    `>Clear</button>`,
	"Start":                    `value="start"`,
	"Start: audit":             `>Start schedule audit</button>`,
	"Put on hold: audit":       `>Hold schedule audit</button>`,
	"Start: dust":              `>Start schedule dust on nuc</button>`,
	"Put on hold":              `>Hold schedule dust</button>`,
	"Take off hold":            `>Unhold schedule dust</button>`,
	"Take off hold: dust":      `>Unhold schedule dust</button>`,
	"Change the settings":      `name="what" value="setting"`,
	"Remove":                   `>Remove home</button>`,
	"Stop listening":           `>Stop listening</button>`,
}

func toolsIn(body string) (row, menu []string, leads map[string]string) {
	nav, leads := between(body, `<nav class="to-items"`, "</nav>"), map[string]string{}
	shown, more, _ := strings.Cut(nav, `<button type="button" popovertarget="more-acts" aria-label="More">`)
	for _, m := range aTool.FindAllStringSubmatch(shown, -1) {
		row, leads[m[2]] = append(row, m[2]), html.UnescapeString(m[1])
	}
	for _, m := range aTool.FindAllStringSubmatch(more, -1) {
		menu, leads[m[3]] = append(menu, m[3]), html.UnescapeString(m[1])
	}
	return row, menu, leads
}

func TestAnOpenedItemHasTheButtonsOfItsTypeForWhoeverHasTheForms(t *testing.T) {
	t.Parallel()
	w, kinds := kindsOfItem(t)
	given := home + "acts/" + w.last().ID
	limit, _, _ := strings.Cut(w.itemOf(home, w.rowAt(atLimit)), "?")
	carries := filled(t)
	carries.must(carries.book.Do(carries.offer(), patron, ""))
	parked := asksEverywhere(t)
	sweeps := swept(t)
	w.create("sto_mail", engine.Created{Title: "A lamp", Origin: engine.Origin{Source: cloud.Mail, Name: "eve"}})
	_, err := w.book.Ask("sto_mail", errand, keeper)
	w.must(err)
	sweeps.must(sweeps.book.HoldSchedule("dust", "no broom", keeper))
	mends := newWorld(t)
	mends.finds(away(), spent(), lacking())
	action := func(key string) string { return fmt.Sprintf("%s/%d", needs, mends.numberOf(key)) }
	ended, cleared, blocker := action(noServe), action(atLimit), action(noQuill)
	mends.clears("ann", mends.rowAt(atLimit))
	mends.finds(spent(), lacking())

	const answer, message, change, contributors = "Answer", "Message the orchestrator", "Change it", "Contributors"
	for _, c := range []struct {
		w         *world
		path      string
		row, menu []string
	}{
		{w, listed + "/sto_asks", []string{answer, message}, []string{change, contributors}},
		{w, listed + "/sto_waits", []string{message}, []string{change, contributors}},
		{w, listed + "/sto_runs", []string{message}, []string{contributors}},
		{carries, listed + "/tsk_1", []string{message}, []string{change}},
		{w, listed + "/sto_mail", []string{answer, message, "Write to whoever asked"}, []string{change, contributors}},
		{w, listed + "/sto_90", []string{message, "Decline"}, []string{contributors}},
		{w, needs + "/sto_asks", []string{answer}, nil},
		{parked, needs + "/sto_gate", []string{answer}, nil},
		{parked, needs + "/sto_limbo", []string{answer}, nil},
		{w, given, []string{"Take back"}, nil},
		{w, limit, []string{"Clear"}, nil},
		{mends, blocker, nil, nil},
		{mends, cleared, nil, nil},
		{mends, ended, nil, nil},
		{w, home + "queues/monday", []string{"Start"}, nil},
		{w, tasks + "/workflow-sweeping", []string{"Start", "Put on hold"}, nil},
		{sweeps, tasks + "/workflow-sweeping", []string{"Start: audit", "Put on hold: audit", "Start: dust", "Take off hold: dust"}, nil},
		{w, home + "machines/machine-4", []string{"Change the settings"}, []string{"Remove"}},
		{w, home + "machines/machine-4?remove=1", []string{"Change the settings"}, []string{"Remove"}},
		{w, home + "slack/channel-C1", []string{"Stop listening"}, nil},
		{w, home + "machines/remote-far", nil, nil},
		{w, home + "agents/agent-scribe", nil, nil},
		{w, epics + "/epic-web", nil, nil},
		{w, workflows + "/workflow-essay", nil, nil},
		{w, membersAt + "/member-bo", nil, nil},
	} {
		body := c.w.page(c.path)
		row, menu, leads := toolsIn(body)
		if !slices.Equal(row, c.row) || !slices.Equal(menu, c.menu) {
			t.Errorf("%s has the buttons %q and the menu %q, and not %q and %q", c.path, row, menu, c.row, c.menu)
		}
		if strings.Contains(body, "more-acts") != (len(c.menu) != 0) {
			t.Errorf("%s has a menu with nothing in it, or none for %q", c.path, c.menu)
		}
		for name, to := range leads {
			page, id, _ := strings.Cut(to, "#")
			if page != "" {
				page = c.w.page(page)
			} else {
				page = body
			}
			if parts := strings.Split(page, ` id="`+id+`"`); len(parts) != 2 || !strings.Contains(between(parts[1], "<form", "</form>"), formOf[name]) {
				t.Errorf("%s: %s leads to %s, where the form with %s is not the first", c.path, name, to, formOf[name])
			}
		}
	}

	w.source.rights = []string{"see"}
	for _, k := range kinds {
		if k.list == membersAt || k.list == home+"slack" || strings.HasPrefix(k.row, "trouble-") {
			continue
		}
		body := w.as("eve", k.item)
		if row, menu, _ := toolsIn(body); len(row)+len(menu) != 0 || strings.Contains(body, "more-acts") || !strings.Contains(body, `<a class="back"`) {
			t.Errorf("whoever may only see has at %s the buttons %q and the menu %q", k.item, row, menu)
		}
	}
}

func TestAButtonOfAnItemLeadsToItsOpenFormByKeyboardWithoutScripts(t *testing.T) {
	t.Parallel()
	w, _ := kindsOfItem(t)
	w.create("sto_mail", engine.Created{Title: "A lamp", Origin: engine.Origin{Source: cloud.Mail, Name: "eve"}})
	_, err := w.book.Ask("sto_mail", errand, keeper)
	w.must(err)
	given := home + "acts/" + w.last().ID
	limit, _, _ := strings.Cut(w.itemOf(home, w.rowAt(atLimit)), "?")
	var sent atomic.Int64
	served := w.handler
	w.handler = http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			sent.Add(1)
		}
		served.ServeHTTP(rw, r)
	})
	c, _ := w.chromium(home)
	base := originOf(c)
	c.Scripts(false)
	const at = "document.activeElement"
	for _, i := range []struct {
		path      string
		row, menu []string
	}{
		{listed + "/sto_mail", []string{"Answer", "Message the orchestrator", "Write to whoever asked"}, []string{"Change it", "Contributors"}},
		{listed + "/sto_90", []string{"Message the orchestrator", "Decline"}, []string{"Contributors"}},
		{needs + "/sto_asks", []string{"Answer"}, nil},
		{given, []string{"Take back"}, nil},
		{limit, []string{"Clear"}, nil},
		{home + "queues/monday", []string{"Start"}, nil},
		{tasks + "/workflow-sweeping", []string{"Start", "Put on hold"}, nil},
		{tasks + "/workflow-sweeping", []string{"Take off hold"}, nil},
		{home + "machines/machine-4", []string{"Change the settings"}, []string{"Remove"}},
		{home + "slack/channel-C1", []string{"Stop listening"}, nil},
	} {
		path := i.path
		if i.row[0] == "Take off hold" {
			w.must(w.book.HoldSchedule("dust", "no broom", keeper))
		}
		for _, name := range slices.Concat(i.row, i.menu) {
			what := path + ", " + name
			w.chosen(c, base, path, "light", 360)
			if slices.Contains(i.menu, name) {
				w.tabs(c, what, at+".getAttribute('aria-label') === 'More'")
				c.Press("Enter")
				c.Wait("document.querySelector('#more-acts').matches(':popover-open')")
				w.tabs(c, what, fmt.Sprintf("%s.closest('#more-acts') && %s.textContent === %q", at, at, name))
			} else {
				w.tabs(c, what, fmt.Sprintf("%s.matches('.to-items > [aria-label=%q]')", at, name))
			}
			c.Press("Enter")
			c.Wait("document.readyState === 'complete' && document.getElementById(location.hash.slice(1))")
			const form = `(from => [...document.querySelectorAll('main form')].find(e => from.contains(e) || from.compareDocumentPosition(e) & Node.DOCUMENT_POSITION_FOLLOWING))(document.getElementById(location.hash.slice(1)))`
			its := false
			if c.Run(fmt.Sprintf("Boolean(%s?.outerHTML.includes(%q))", form, formOf[name]), &its); !its {
				t.Errorf("%s leads to another form than the one with %s", what, formOf[name])
				continue
			}
			c.Wait(`(() => {
				const field = ` + form + `.querySelector('input:not([type=hidden]), select, textarea, button');
				const r = field.getBoundingClientRect(), top = document.elementFromPoint(r.x + r.width / 2, r.y + Math.min(r.height, 20) / 2);
				return field.checkVisibility() && r.top >= 0 && r.bottom <= innerHeight && (field.contains(top) || top?.contains(field) && !top.closest('#more-acts'));
			})()`)
			c.Press("Tab")
			inside := false
			if c.Run(form+".contains("+at+")", &inside); !inside {
				t.Errorf("%s: the next Tab does not land in the form", what)
			}
			if n := sent.Load(); n != 0 {
				t.Fatalf("%s sent %d requests", what, n)
			}
		}
	}
}

func TestAButtonOfAnItemLooksAsKeptAndSaysItsNameToThePointerTheKeyboardAndAScreenReader(t *testing.T) {
	w, _ := kindsOfItem(t)
	w.create("sto_mail", engine.Created{Title: "A lamp", Origin: engine.Origin{Source: cloud.Mail, Name: "eve"}})
	_, err := w.book.Ask("sto_mail", errand, keeper)
	w.must(err)
	limit, _, _ := strings.Cut(w.itemOf(home, w.rowAt(atLimit)), "?")
	c, _ := w.chromium(home)
	base := originOf(c)
	hide(c)
	const back, more = "Back to the list", "More"
	for _, i := range []struct {
		path  string
		names []string
	}{
		{listed + "/sto_mail", []string{back, "Answer", "Message the orchestrator", "Write to whoever asked", more}},
		{listed + "/sto_90", []string{"Decline"}},
		{home + "acts/" + w.last().ID, []string{"Take back"}},
		{limit, []string{"Clear"}},
		{home + "queues/monday", []string{"Start"}},
		{tasks + "/workflow-sweeping", []string{"Put on hold"}},
		{tasks + "/workflow-sweeping", []string{"Take off hold"}},
		{home + "machines/machine-4", []string{"Change the settings"}},
		{home + "slack/channel-C1", []string{"Stop listening"}},
	} {
		if i.names[0] == "Take off hold" {
			w.must(w.book.HoldSchedule("dust", "no broom", keeper))
		}
		w.chosen(c, base, i.path, "light", 360)
		c.Run(fmt.Sprintf(stilled, "light"), nil)
		heard := c.Heard()
		for _, name := range i.names {
			what, role, other := i.path+", "+name, "link", back
			if name == more {
				role = "button"
			}
			if name == back {
				other = more
			}
			if !slices.Contains(heard, browsertest.Heard{Role: role, Name: name}) {
				t.Errorf("%s: a screen reader hears no %s of that name", what, role)
			}
			button := fmt.Sprintf(".to-items > [aria-label=%q]", name)
			c.Hover(".item-title")
			w.tabs(c, what, fmt.Sprintf("document.activeElement.matches(%q)", button))
			byKeyboard, byPointer := filepath.Join(t.TempDir(), "keyboard.png"), filepath.Join(t.TempDir(), "pointer.png")
			c.ShootOf(".item-title", byKeyboard)
			c.Run(fmt.Sprintf("document.querySelector('.to-items > [aria-label=%q]').focus()", other), nil)
			c.Hover(button)
			c.Wait(fmt.Sprintf("document.querySelector(%q).matches(':hover')", button))
			c.ShootOf(".item-title", byPointer)
			if why := differs(pictured(t, byKeyboard), pictured(t, byPointer)); why != "" {
				t.Errorf("%s: the name that the keyboard shows is not the one that the pointer shows: %s", what, why)
			}
			file := strings.ReplaceAll(strings.ToLower(name), " ", "-") + ".png"
			w.looksAsKept(what, "button-"+file, func(to string) { c.ShootOf(button, to) })
			w.looksAsKept("the name of "+what, "name-"+file, func(to string) { c.ShootOf(".item-title", to) })
		}
	}
}

func (w *world) tabs(c *browsertest.Chromium, what, there string) {
	w.t.Helper()
	for range 60 {
		c.Press("Tab")
		at := false
		if c.Run("Boolean("+there+")", &at); at {
			return
		}
	}
	w.t.Fatalf("the keyboard does not reach %s", what)
}

func TestTheButtonsOfAnItemFollowARefresh(t *testing.T) {
	t.Parallel()
	w := stocked(t)
	d := w.desk(listed + "/sto_asks")
	follows := func(what, before, after string, do func()) {
		t.Helper()
		const names = "[...document.querySelectorAll('.to-items > [aria-label]')].map(e => e.getAttribute('aria-label')).join()"
		d.is(what+", before", fmt.Sprintf("%s === %q", names, before))
		d.requests()
		d.change(do)
		if got := d.tick(10 * time.Second); got != "changes page" {
			t.Errorf("%s: the page asks for %q", what, got)
		}
		d.is(what, fmt.Sprintf("%s === %q", names, after))
	}
	d.Run("window.note = document.querySelector('.message textarea'); note.value = 'half of a word'; note.focus()", nil)
	var asked uint64
	w.book.View(func(_ engine.Applied, s engine.State) { asked = s.Items["sto_asks"].Call.ID })
	follows("somebody else answered", "Back to the list,Answer,Message the orchestrator,More", "Back to the list,Message the orchestrator,More", func() {
		w.must(w.book.Reply(asked, engine.ReplyDone, "", patron))
	})
	d.is("what is typed stays", "note.isConnected && note.value === 'half of a word' && document.activeElement === note")
	d.open(tasks + "/workflow-sweeping")
	follows("the schedule was put on hold", "Back to the list,Start,Put on hold", "Back to the list,Start,Take off hold", func() {
		w.must(w.book.HoldSchedule("dust", "no broom", keeper))
	})
}
