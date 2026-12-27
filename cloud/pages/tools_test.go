package pages_test

import (
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

var aTool = regexp.MustCompile(`(?s)<a href="([^"]*)"(?: aria-label="([^"]*)")?>(.*?)</a>`)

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
		for name, to := range leads {
			page, id, _ := strings.Cut(to, "#")
			if page != "" {
				page = c.w.page(page)
			} else {
				page = body
			}
			if parts := strings.Split(page, ` id="`+id+`"`); len(parts) != 2 || !strings.Contains(between(parts[1], ">", "</section>"), "<form") {
				t.Errorf("%s: %s leads to %s, where no form is", c.path, name, to)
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
	sent := len(w.source.acts)
	c, _ := w.chromium(home)
	base := originOf(c)
	c.Scripts(false)
	const at = "document.activeElement"
	for _, path := range []string{listed + "/sto_mail", listed + "/sto_90", needs + "/sto_asks", given, home + "queues/monday", tasks + "/workflow-sweeping", home + "machines/machine-4", home + "slack/channel-C1"} {
		row, menu, leads := toolsIn(w.page(path))
		for _, name := range append(row, menu...) {
			id := leads[name][strings.Index(leads[name], "#")+1:]
			what := path + ", " + name
			w.chosen(c, base, path, "light", 360)
			if slices.Contains(menu, name) {
				w.tabs(c, what, at+".getAttribute('aria-label') === 'More'")
				c.Press("Enter")
				c.Wait("document.querySelector('#more-acts').matches(':popover-open')")
				w.tabs(c, what, fmt.Sprintf("%s.closest('#more-acts') && %s.textContent === %q", at, at, name))
			} else {
				button := fmt.Sprintf(".to-items > [aria-label=%q]", name)
				says := fmt.Sprintf("(s => s.content === JSON.stringify(%q) && s.position === 'absolute')(getComputedStyle(document.querySelector(%q), '::after'))", name, button)
				c.Wait("!" + says)
				c.Hover(button)
				c.Wait(says)
				c.Hover(".item-title")
				c.Wait("!" + says)
				w.tabs(c, what, fmt.Sprintf("%s.matches(%q)", at, button))
				c.Wait(says)
			}
			c.Press("Enter")
			c.Wait(fmt.Sprintf(`document.readyState === 'complete' && location.hash === %q && (() => {
				const from = document.getElementById(%q);
				const field = [...document.querySelectorAll('main form :is(input:not([type=hidden]), select, textarea, button)')].find(e => from.contains(e) || from.compareDocumentPosition(e) & Node.DOCUMENT_POSITION_FOLLOWING);
				const r = field.getBoundingClientRect(), top = document.elementFromPoint(r.x + r.width / 2, r.y + Math.min(r.height, 20) / 2);
				return field.checkVisibility() && r.top >= 0 && r.bottom <= innerHeight && (field.contains(top) || top?.contains(field) && !top.closest('#more-acts'));
			})()`, "#"+id, id))
			c.Press("Tab")
			inside := false
			c.Run(fmt.Sprintf("Boolean(%s.closest('main form') && (e => e.contains(%s) || e.compareDocumentPosition(%s) & Node.DOCUMENT_POSITION_FOLLOWING)(document.getElementById(%q)))", at, at, at, id), &inside)
			if !inside {
				t.Errorf("%s: the next Tab does not land in the form", what)
			}
			if len(w.source.acts) != sent || len(w.source.removed) != 0 {
				t.Fatalf("%s sent %+v and removed %v", what, w.source.acts[sent:], w.source.removed)
			}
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
