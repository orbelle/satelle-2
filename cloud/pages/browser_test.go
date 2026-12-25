package pages_test

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/web/assets"
)

func (w *world) chromium(path string, switches ...string) (*browsertest.Chromium, *atomic.Int64) {
	w.t.Helper()
	asked := &atomic.Int64{}
	mux := http.NewServeMux()
	mux.Handle(assets.Prefix, assets.Handler())
	mux.HandleFunc("/f/", func(rw http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.handler.ServeHTTP(rw, r)
	})
	ts := httptest.NewServer(mux)
	w.t.Cleanup(ts.Close)
	c := browsertest.NewChromium(w.t, switches...)
	c.Look(1600, 1000, "light", "no-preference")
	c.Open(ts.URL + path)
	return c, asked
}

func hide(c *browsertest.Chromium) {
	const hidden = `Object.defineProperty(document, 'hidden', {configurable: true, get: () => true}); document.dispatchEvent(new Event('visibilitychange'))`
	c.Before(hidden)
	c.Run(hidden, nil)
}

func gallery(t *testing.T) *world {
	t.Helper()
	w := filled(t)
	w.create("sto_6", engine.Created{Title: "A villanelle on the length of titles, which goes on for as long as a title may go on before anyone stops it", Text: "Do not go gentle.", Category: "verse",
		Repository: "attic", Tags: []string{"priority:high", "epic:night", "service:press", "depends-on:sto_5"}})
	w.toInking("sto_6")
	w.work("sto_6")
	w.finish(w.start("sto_6"), engine.Failed, "it does not scan", machine)
	w.start("sto_6")
	w.must(w.book.Move("sto_6", "inking", "", "again", patron))
	w.start("sto_6")
	return w
}

func TestTheAgeCountsOnAC1(t *testing.T) {
	c, asked := gallery(t).chromium("/f/fac_1/stories")
	c.Wait("/^\\d+s$/.test(document.querySelector('time[data-ago]').textContent)")
	before, age := asked.Load(), ""
	c.Run("document.querySelector('time[data-ago]').textContent", &age)
	c.Wait(fmt.Sprintf("document.querySelector('time[data-ago]').textContent !== %q", age))
	c.Wait("/UTC$/.test(document.querySelector('time[data-ago]').title)")
	if n := asked.Load(); n != before {
		t.Errorf("AC1: while the age counted on, the server was asked %d times", n-before)
	}
}

func TestARowAndAChipAnswerToClickAndEnterAC3(t *testing.T) {
	c, _ := gallery(t).chromium("/f/fac_1/stories?category=verse")
	const (
		says = " && document.querySelector('#s-sto_6 .turn').ariaExpanded === "
		open = "document.URL.includes('open=sto_6') && document.querySelector('#s-sto_6 + tr.detail')" + says + "'true'"
		none = "!document.querySelector('tr.detail')" + says + "'false'"
		shut = "document.URL.includes('shut=sto_6') && " + none
	)
	c.Wait(none)
	var plain bool
	c.Run(`(() => { const row = document.querySelector('#s-sto_6'), title = getComputedStyle(row.querySelector('.turn'));
		return !row.querySelector('.says a') && !/[▸▾]/.test(row.textContent) && title.color === getComputedStyle(document.body).color && title.textDecorationLine === 'none'; })()`, &plain)
	if !plain {
		t.Error("AC3: the title is not plain text in the colour of the text")
	}
	for _, target := range []string{"#s-sto_6 .updated", "#s-sto_6 .mark", "#s-sto_6 .quiet", "#s-sto_6 .turn"} {
		c.Click(target)
		c.Wait(open)
		c.Click(target)
		c.Wait(shut)
	}
	c.Run("document.querySelector('#s-sto_6 .turn').focus()", nil)
	c.Press("Enter")
	c.Wait(open)
	first := ""
	c.Run("(e => e.textContent + ' ' + e.getAttribute('href'))(document.querySelector('.opened .open-story'))", &first)
	if first != "Open the story /f/fac_1/stories/sto_6" {
		t.Errorf("AC3: the opened part leads to %q", first)
	}
	c.Run("window.before = true; setTimeout(() => location.reload())", nil)
	c.Wait("!window.before && " + open)
	c.Run("document.querySelector('#s-sto_6 .turn').focus()", nil)
	c.Press("Enter")
	c.Wait(shut)
	c.Click("#s-sto_6 .turn")
	c.Wait(open)
	c.Run("navigator.clipboard.writeText = text => { window.copied = text; return Promise.resolve(); }", nil)
	const field = ".fields dd > [data-id=sto_6]"
	c.Click(field)
	c.Wait("window.copied === 'sto_6' && document.querySelector('" + field + "[data-copied]').textContent === 'sto_6' && " + open)
	c.Click(`.opened .chip[value="epic:night"]`)
	c.Wait("document.URL.includes('tag=epic%3Anight') && document.URL.includes('category=verse') && document.querySelectorAll('tr.row').length === 1")
	c.Run("document.querySelector('input[name=q]').focus()", nil)
	c.Press("Enter")
	c.Wait("document.URL.includes('q=&') && document.querySelectorAll('tr.row').length === 1 && !document.querySelector('tr.detail')")
}

var unreadable = fmt.Sprintf(browsertest.Unreadable, ".site-header *, .to-status, .views *, .labels *, .tabs *, .search *, .picked *, .rows *, .tile *, .sure *, .made *, .invite *, .panel .filters *, .message *, .entries > p, .entries > p *")

func TestTheListIsReadableAC5(t *testing.T) {
	c, _ := gallery(t).chromium("/f/fac_1/stories?category=verse&open=sto_6")
	dir, err := filepath.Abs(cmp.Or(os.Getenv("SATELLE_TEST_SHOTS"), t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var shots []string
	for _, width := range []int{390, 1600} {
		for _, scheme := range []string{"light", "dark"} {
			c.Look(width, 1000, scheme, "reduce")
			at := fmt.Sprintf("AC5: at %d pixels, %s,", width, scheme)
			c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
			var sideways, still bool
			c.Run("document.documentElement.scrollWidth > innerWidth", &sideways)
			if sideways {
				t.Errorf("%s the page scrolls sideways", at)
			}
			c.Run("getComputedStyle(document.querySelector('.busy')).animationName === 'none'", &still)
			if !still {
				t.Errorf("%s the list moves for one who asks for less motion", at)
			}
			var bad []string
			if c.Run(unreadable, &bad); len(bad) != 0 {
				t.Errorf("%s these are below 4.5:1: %s", at, strings.Join(bad, ", "))
			}
			path := filepath.Join(dir, fmt.Sprintf("stories-%d-%s.png", width, scheme))
			c.Shoot(path)
			if info, err := os.Stat(path); err != nil || info.Size() < 10_000 {
				t.Errorf("%s the screenshot is wrong: %v %v", at, info, err)
			}
			shots = append(shots, path)
			c.Look(width, 1000, scheme, "no-preference")
			moves := ""
			c.Run("(s => s.animationName + ' ' + s.animationDuration)(getComputedStyle(document.querySelector('.busy')))", &moves)
			if moves != "working 1.4s" {
				t.Errorf("%s the step that is worked on moves as %q", at, moves)
			}
		}
	}
	c.Run("document.querySelector('#main').focus()", nil)
	missing := map[string]bool{"INPUT": true, "chip standard": true, "chip clear": true, "table-scroll": true, "copies": true, "turn": true, "chip kv-category": true, "badge st-active": true}
	for range 80 {
		c.Press("Tab")
		var at struct {
			Kind string
			Seen bool
		}
		c.Run(`(() => { const e = document.activeElement, s = getComputedStyle(e.tagName === 'INPUT' ? e.parentElement : e);
			return {Kind: e.className.trim() || e.tagName, Seen: s.outlineStyle !== 'none' && parseFloat(s.outlineWidth) >= 2}; })()`, &at)
		if missing[at.Kind] && !at.Seen {
			t.Errorf("AC5: %s has the keyboard and does not show it", at.Kind)
		}
		delete(missing, at.Kind)
	}
	if len(missing) != 0 {
		t.Errorf("AC5: the keyboard does not reach %v", missing)
	}
	c.Look(390, 1000, "dark", "reduce")
	var filters []string
	c.Run("[...document.querySelectorAll('.tabs a')].map(e => e.textContent)", &filters)
	c.Run("document.querySelector('.search input').focus()", nil)
	for _, want := range filters {
		c.Press("Tab")
		var at struct {
			Text string
			Seen bool
		}
		c.Run("(e => ({Text: e.textContent, Seen: getComputedStyle(e).outlineStyle !== 'none' && parseFloat(getComputedStyle(e).outlineWidth) >= 2}))(document.activeElement)", &at)
		if at.Text != want || !at.Seen {
			t.Errorf("AC5: the keyboard is at %q, and not at the filter %q, and shows it: %t", at.Text, want, at.Seen)
		}
	}
	c.Press("Enter")
	c.Wait(fmt.Sprintf("new URLSearchParams(location.search).get('show') && location.search.includes('category=verse') && document.querySelector('.tabs [aria-current]').textContent === %q", filters[len(filters)-1]))
	t.Logf("AC5: %s", strings.Join(shots, " "))
}

type look struct {
	Selector string
	Style    map[string]string
}

const compared = `(looks => {
	const bad = [];
	for (const {Selector, Style} of looks) {
		const all = document.querySelectorAll(Selector);
		if (!all.length) bad.push(Selector + ' is not there');
		for (const e of all) {
			const probe = document.createElement('div');
			for (const [name, value] of Object.entries(Style)) {
				probe.style.setProperty(name, value);
				if (!probe.style.getPropertyValue(name)) bad.push(Selector + ': the browser does not know ' + name + ': ' + value);
			}
			document.body.append(probe);
			const got = getComputedStyle(e), want = getComputedStyle(probe);
			for (const name of Object.keys(Style)) {
				if (got.getPropertyValue(name) !== want.getPropertyValue(name)) bad.push(Selector + ': ' + name + ' is ' + got.getPropertyValue(name) + ' and not ' + want.getPropertyValue(name));
			}
			probe.remove();
		}
	}
	return [...new Set(bad)];
})(%s)`

const measured = `(() => {
	const sizes = {row: '#s-sto_1', step: '.where .chip', chip: '.rows .chip', badge: '.rows .badge', ID: '.id', Step: '.stage', Who: '.who', Title: '.says', Category: '.category', Age: '.updated'};
	return Object.entries(sizes).map(([name, selector]) => {
		const r = document.querySelector(selector).getBoundingClientRect();
		return name + ' ' + r.width.toFixed(1) + ' × ' + r.height.toFixed(1);
	}).join(', ');
})()`

type palette struct {
	ink, muted, ours, line, chip, hover, expand, accent, warn string
}

func mixed(colour, share, with string) string {
	return "color-mix(in srgb, " + colour + " " + share + ", " + with + ")"
}

func TestTheListHasTheStylesOfSatelledAC8(t *testing.T) {
	w := gallery(t)
	w.create("sto_7", engine.Created{Title: "Dropped couplet", Tags: []string{"long"}})
	w.must(w.book.Move("sto_7", "binned", "", "no", patron))
	c, _ := w.chromium(listed + "?ended=1&open=sto_7")
	base := ""
	c.Run("location.origin", &base)
	const mono = "ui-monospace, SFMono-Regular, Menlo, monospace"
	palettes := map[string]palette{
		"light": {ink: "#16181d", muted: "#6b7280", ours: "#626976", line: "#e5e7eb", chip: "#f0f1ef", hover: "#f6f7f6", expand: "#fafbfc", accent: "#2f6f4f", warn: "#9a6b00"},
		"dark":  {ink: "#e6e8eb", muted: "#9aa1ab", ours: "#9aa1ab", line: "#2a2d34", chip: "#1b1e23", hover: "#1a1d22", expand: "#121418", accent: "#5fae86", warn: "#e0a622"},
	}
	for scheme, p := range palettes {
		if p.ours != p.muted {
			t.Logf("AC8: %s: muted text is %s and not the %s of satelled, which is below 4.5:1 on a chip", scheme, p.ours, p.muted)
		}
		badge := func(class, hue string) look {
			return look{".rows .badge." + class, map[string]string{"display": "inline-block", "padding": "0 8px", "border": "1px solid " + mixed(hue, "42%", "transparent"), "border-radius": "0",
				"background-color": mixed(hue, "11%", "transparent"), "color": mixed(hue, "62%", p.ink), "font-size": "11px", "font-weight": "600", "text-transform": "uppercase", "letter-spacing": "0.04em"}}
		}
		chip := func(selector, hue string) look {
			return look{selector, map[string]string{"font-size": "10.5px", "line-height": "1.6", "padding": "0 6px", "border-radius": "0", "border-width": "0",
				"background-color": mixed(hue, "16%", "transparent"), "color": mixed(hue, "60%", p.ink)}}
		}
		picked := func(selector, style, back, text string) look {
			return look{selector, map[string]string{"padding": "2px 8px", "border": "1px " + style + " " + p.line, "border-radius": "0", "font-size": "12px", "background-color": back, "color": text}}
		}
		wide := []look{
			{".rows th", map[string]string{"padding": "9px 10px", "border-bottom": "1px solid " + p.line, "vertical-align": "top", "text-align": "left", "font-size": "11px", "font-weight": "600", "text-transform": "uppercase", "letter-spacing": "0.06em", "color": p.ours}},
			{".rows tr.row td", map[string]string{"padding": "9px 10px", "border-bottom": "1px solid " + p.line, "vertical-align": "middle", "text-align": "left"}},
			{".rows .opened", map[string]string{"padding": "14px 16px 18px 32px"}},
		}
		table := []look{
			{".rows", map[string]string{"font-size": "15px", "line-height": "1.5", "table-layout": "fixed", "min-width": "auto", "border-collapse": "collapse"}},
			{".rows td.id", map[string]string{"font-family": mono, "font-size": "12.5px", "color": p.ours, "white-space": "nowrap"}},
			{".fields .copies", map[string]string{"font-family": mono, "font-size": "12.5px", "color": p.ink, "padding": "1px 3px", "border-radius": "4px"}},
			{".rows td.updated", map[string]string{"font-family": mono, "font-size": "12px", "color": p.ours, "white-space": "nowrap"}},
			{".rows .turn", map[string]string{"font-size": "15px", "font-weight": "400", "padding": "0", "color": p.ink, "border-width": "0", "background-color": "transparent"}},
			chip(".rows .chip.kv-category", "#b9863f"),
			chip(`.rows .chip[name="tag"]`, "#6a9fb5"),
			chip(`.where .chip[name="step"]`, "#6a9fb5"),
			badge("st-start", "#6366f1"),
			badge("st-active", p.warn),
			badge("st-park", "#e74c3c"),
			badge("st-terminal", p.ours),
			{".rows .detail > td", map[string]string{"padding": "0", "background-color": p.expand}},
			{".rows .open-story", map[string]string{"font-size": "12.5px", "font-weight": "600", "color": p.accent}},
			{".search input", map[string]string{"font-size": "13.5px"}},
			{".search", map[string]string{"padding-right": "10px"}},
			{".search .count", map[string]string{"font-family": mono, "font-size": "12px", "color": p.ours}},
		}
		filters := []look{
			chip(".where .busy", p.accent),
			{".picked", map[string]string{"margin-top": "8px", "margin-bottom": "12px", "gap": "6px"}},
			picked(".picked .standard", "dashed", "transparent", p.ours),
			picked(".picked .kv-category", "solid", p.chip, p.ink),
			picked(".picked .clear", "solid", "transparent", p.ours),
			{".picked .chip span", map[string]string{"font-size": "13px"}},
		}
		for _, width := range []int{1600, 390} {
			at := fmt.Sprintf("AC8: at %d pixels, %s", width, scheme)
			compare := func(looks ...look) {
				t.Helper()
				data, err := json.Marshal(looks)
				w.must(err)
				var bad []string
				if c.Run(fmt.Sprintf(compared, data), &bad); len(bad) != 0 {
					t.Errorf("%s:\n%s", at, strings.Join(bad, "\n"))
				}
			}
			for query, looks := range map[string][]look{"?ended=1&open=sto_7": table, "?category=verse&open=sto_6": filters} {
				c.Look(width, 1000, scheme, "reduce")
				c.Open(base + listed + query)
				c.Wait("location.search === '" + query + "' && document.querySelector('tr.detail')")
				c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
				compare(looks...)
				if width == 1600 {
					compare(wide...)
				}
				var bad []string
				if c.Run(unreadable, &bad); len(bad) != 0 {
					t.Errorf("%s: %s: these are below 4.5:1: %s", at, query, strings.Join(bad, ", "))
				}
				var sideways bool
				if c.Run("document.documentElement.scrollWidth > innerWidth", &sideways); sideways {
					t.Errorf("%s: %s scrolls sideways", at, query)
				}
				if query == "?ended=1&open=sto_7" {
					sizes := ""
					c.Run(measured, &sizes)
					t.Logf("%s: %s", at, sizes)
				}
			}
			c.Hover("#s-sto_3 .updated")
			compare(look{"#s-sto_3", map[string]string{"background-color": p.hover, "cursor": "pointer"}})
			c.Hover(".opened .fields dd > .copies")
			compare(look{".opened .fields dd > .copies", map[string]string{"background-color": p.chip, "color": p.ink}})
			c.Hover(".opened [name=tag]")
			compare(look{".opened [name=tag]:hover", map[string]string{"filter": "brightness(1.12)"}})
		}
	}
}

func TestAC5TheFormsWorkAt390PixelsAndWithTheKeyboard(t *testing.T) {
	w := filled(t)
	long := strings.Repeat("unbroken", 40)
	story := cloud.Story{Title: "Ode " + long, Text: "# " + long + "\n\n```\n" + long + "\n```\n\n<b>" + long + "</b>", Category: long, Repository: long, Tags: []string{long}}
	w.must(w.book.Reword("sto_5", engine.Created{Title: story.Title, Text: story.Text, Category: story.Category, Tags: story.Tags, Repository: story.Repository}, patron))
	refused := cloud.Act{ID: "act_" + strings.Repeat("a", 32), By: "ann", What: cloud.ActChange, About: "sto_5", Story: &story, Made: time.Now()}
	w.source.acts = append(w.source.acts, refused)
	w.refuse(refused, "the story is under way")
	c, _ := w.chromium(untouched)
	base := ""
	c.Run("location.origin", &base)
	narrow := func(at string) {
		t.Helper()
		for _, scheme := range []string{"light", "dark"} {
			c.Look(390, 844, scheme, "reduce")
			c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
			wide := 0
			if c.Run("document.documentElement.scrollWidth", &wide); wide > 390 {
				t.Errorf("AC5: %s is %d pixels wide, %s", at, wide, scheme)
			}
			if dir := os.Getenv("SATELLE_TEST_SHOTS"); dir != "" {
				c.Shoot(filepath.Join(dir, "write-"+strings.ReplaceAll(strings.Trim(at, "/"), "/", "-")+"-"+scheme+".png"))
			}
		}
	}
	const reaches = `(() => { const e = document.activeElement, s = getComputedStyle(e);
		return {Name: e.name || e.textContent, Form: !!e.closest('.write') || e.tagName === 'SUMMARY', Seen: s.outlineStyle !== 'none' && parseFloat(s.outlineWidth) >= 2}; })()`
	for _, path := range []string{untouched, "/f/fac_1/acts/" + refused.ID} {
		c.Open(base + path)
		c.Wait("location.pathname === '" + path + "' && document.querySelector('.write')")
		if strings.Contains(path, "sto_5") {
			c.Run("document.querySelector('summary').focus()", nil)
			c.Press("Enter")
			c.Wait("document.querySelector('details').open")
		} else {
			c.Run("document.querySelector('#main').focus()", nil)
		}
		narrow(path)
		var got []string
		for range 40 {
			c.Press("Tab")
			var at struct {
				Name       string
				Form, Seen bool
			}
			if c.Run(reaches, &at); !at.Form {
				if len(got) != 0 {
					break
				}
				continue
			}
			if got = append(got, at.Name); !at.Seen {
				t.Errorf("AC5: %s: %s has the keyboard and does not show it", path, at.Name)
			}
		}
		got = slices.Compact(got)
		if !slices.Equal(got, []string{"title", "category", "repository", "tag", "text", "Preview", "do"}) {
			t.Errorf("AC5: %s: the keyboard reaches %q", path, got)
		}
	}

	c.Open(base + untouched)
	c.Wait("location.pathname === '" + untouched + "' && document.querySelector('.write')")
	c.Run("document.querySelector('.write').parentElement.open = true", nil)
	c.Run("(() => { const f = document.querySelector('.write'); f.text.value = "+fmt.Sprintf("%q", story.Text)+"; f.querySelector('[name=title]').value = 'By hand'; f.querySelector('[name=title]').focus(); })()", nil)
	c.Press("Enter")
	c.Wait("location.hash === '#preview' && document.querySelector('#preview h1')")
	narrow("preview")
	if len(w.source.acts) != 1 {
		t.Fatal("AC5: Enter in a field sends the story")
	}
	c.Run("document.querySelector('.write [name=do]').focus()", nil)
	c.Press("Enter")
	c.Wait("location.pathname.startsWith('/f/fac_1/acts/') && document.body.textContent.includes('change of the story')")
	if len(w.source.acts) != 2 || w.source.acts[1].Story.Title != "By hand" || w.source.acts[1].Story.Text != story.Text {
		t.Errorf("AC5: what was sent is %+v", w.source.acts)
	}
}

func TestTheHeaderIsRightInBothThemesAC8(t *testing.T) {
	t.Parallel()
	w := gallery(t)
	name := "The scriptorium of the northern abbey and all of its many daughter houses"
	w.source.factories[0].Name = name
	c, asked := w.chromium(listed)
	hide(c)
	const boxes = `(() => {
		const box = s => document.querySelector(s).getBoundingClientRect(), panel = box('.account-panel'), button = box('.account'), inner = document.querySelector('.site-header-inner');
		const main = document.querySelector('main').getBoundingClientRect(), name = document.querySelector('.factory');
		const over = document.elementFromPoint(panel.left + 20, panel.bottom - 4);
		return {Open: document.querySelector('.account-panel').matches(':popover-open'), Sideways: document.documentElement.scrollWidth > innerWidth,
			Cut: name.scrollWidth > name.clientWidth, Whole: name.title, Main: main.top, Bottom: button.bottom, Top: panel.top, Right: button.right, PanelRight: panel.right,
			End: inner.getBoundingClientRect().right - parseFloat(getComputedStyle(inner).paddingRight), Level: Math.abs(box('.place').top + box('.place').height / 2 - button.top - button.height / 2),
			Over: !!over && !!over.closest('.account-panel'), Left: panel.left};
	})()`
	type measures struct {
		Open, Sideways, Cut, Over                              bool
		Whole                                                  string
		Main, Bottom, Top, Right, PanelRight, End, Level, Left float64
	}
	for _, width := range []int{390, 760, 1600} {
		for _, scheme := range []string{"light", "dark"} {
			at := fmt.Sprintf("AC8: at %d pixels, %s,", width, scheme)
			c.Look(width, 1000, scheme, "reduce")
			c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
			before := asked.Load()
			var shut, open measures
			c.Run(boxes, &shut)
			c.Click(".account")
			c.Wait("document.querySelector('.account-panel').matches(':popover-open')")
			c.Run(boxes, &open)
			if shut.Open || shut.Sideways || open.Sideways || shut.Whole != name || shut.Cut != (width < 1600) {
				t.Errorf("%s the header is %+v, and with its menu %+v", at, shut, open)
			}
			if math.Abs(open.Right-open.End) > 1 || open.Level > 2 {
				t.Errorf("%s the button is not at the right end beside the name: %+v", at, open)
			}
			if open.Top < open.Bottom || open.Top > open.Bottom+20 || math.Abs(open.Right-open.PanelRight) > 1 || open.Left < 0 || !open.Over || open.Main != shut.Main {
				t.Errorf("%s the panel is not below the button, in line with it and over the page: %+v", at, open)
			}
			var bad []string
			if c.Run(unreadable, &bad); len(bad) != 0 {
				t.Errorf("%s these are below 4.5:1: %s", at, strings.Join(bad, ", "))
			}
			if dir := os.Getenv("SATELLE_TEST_SHOTS"); dir != "" {
				c.Hover(".account-panel a")
				c.Shoot(filepath.Join(dir, fmt.Sprintf("header-%d-%s.png", width, scheme)))
			}
			for _, row := range []string{".account-panel a", ".account-panel button"} {
				c.Hover(row)
				var whole bool
				c.Run(fmt.Sprintf(`(() => { const e = document.querySelector(%q), p = document.querySelector('.account-panel'), probe = document.createElement('div');
					probe.style.backgroundColor = 'var(--chip)'; document.body.append(probe); const chip = getComputedStyle(probe).backgroundColor; probe.remove();
					return getComputedStyle(e).backgroundColor === chip && e.offsetWidth === p.clientWidth; })()`, row), &whole)
				if !whole {
					t.Errorf("%s the hover is not over the whole row of %s", at, row)
				}
			}
			c.Press("Escape")
			c.Wait("!document.querySelector('.account-panel').matches(':popover-open')")
			if n := asked.Load(); n != before {
				t.Errorf("%s the menu asked the server %d times", at, n-before)
			}
		}
	}
}

const menuShown = `(() => {
	const shown = e => e.checkVisibility();
	return [...document.querySelectorAll('.views, .labels, .find')].flatMap(e => [e, ...e.querySelectorAll('*')])
		.filter(e => shown(e) && ![...e.children].some(shown)).map(e => e.localName + ' ' + e.innerText.trim());
})()`

func TestOnANarrowScreenAFactoryIsActiveAndEveryOtherPageLeadsToIt(t *testing.T) {
	t.Parallel()
	full := layout(t)
	full.raise("sto_tagged", "mood:wet")
	for _, s := range []struct {
		w            *world
		story, agent string
	}{
		{full, "sto_runs", "agent-scribe"},
		{wordy(t), "sto_41c29c84", "agent-scribe-of-the-northern-abbey-and-its-daughter-houses"},
	} {
		act := cloud.Act{ID: idOf(1), By: "ann", What: cloud.ActMove, About: s.story, To: "inking", For: 1, Made: time.Now()}
		s.w.source.acts, s.w.source.crew = []cloud.Act{act}, staffed()
		c, _ := s.w.chromium(home)
		base := originOf(c)
		open := func(path string) {
			t.Helper()
			c.Open(base + path)
			c.Wait(fmt.Sprintf("document.URL === %q && document.querySelector('#refresh button:not([hidden])')", base+path))
		}
		for _, path := range []string{home, opens(filter("running"), "s-"+s.story), filter("start/idea"), filter("start/" + strings.Repeat("unbroken", 20)), listed + "?tag=mood:wet", listed + "?repository=Scriptorium", listed + "?repository=" + strings.Repeat("unbroken", 20),
			home + "machines", opens(home+"agents", s.agent), opens(home+"members", "member-bo"), home + "status", opens(home+"status", "machine-4"), opens(home+"status", s.agent), listed + "/" + s.story, home + "acts/" + act.ID} {
			open(path)
			menu := []string{"a Active"}
			if path == home {
				menu = nil
			}
			for _, width := range []int{360, 819} {
				for _, scheme := range []string{"light", "dark"} {
					c.Look(width, 900, scheme, "reduce")
					c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"'); document.fonts.ready.then(() => true)", nil)
					at := fmt.Sprintf("%s at %d pixels, %s", path, width, scheme)
					var shown []string
					if c.Run(menuShown, &shown); !slices.Equal(shown, menu) {
						t.Errorf("%s: of the menu, the labels and the search %q is shown, and not %q", at, shown, menu)
					}
					var over []string
					c.Run(`[document.documentElement, ...document.querySelectorAll('.table-scroll')].filter(e => e.scrollWidth > e.clientWidth)
						.concat([...document.querySelectorAll('.opened')].filter(e => e.getBoundingClientRect().right > innerWidth)).map(e => e.localName + '.' + e.className)`, &over)
					if len(over) != 0 {
						t.Errorf("%s: wider than the screen: %q", at, over)
					}
					var opened int
					if c.Run("document.querySelectorAll('.opened').length", &opened); (opened == 1) != strings.Contains(path, "open=") {
						t.Errorf("%s: %d rows are open", at, opened)
					}
					if path != home {
						continue
					}
					var now struct {
						Title     string
						Groups    []string
						Below     bool
						Age, Asks bool
					}
					c.Run(`(() => {
						const groups = [...document.querySelectorAll('.group')], box = e => e.getBoundingClientRect(), bar = document.querySelector('#refresh');
						return {Title: document.querySelector('h1').innerText, Groups: groups.map(e => e.querySelector('h2').innerText.replace(/\s*\d+$/, '')),
							Below: groups.every((e, i) => e.querySelector('tr.row, .empty').checkVisibility() && (i === 0 || box(groups[i - 1]).bottom <= box(e).top)),
							Age: /^Shown .+ ago/.test(bar.innerText), Asks: bar.querySelector('button').checkVisibility()};
					})()`, &now)
					if now.Title != "Active" || !slices.Equal(now.Groups, []string{"Actions", "Running", "Next"}) || !now.Below || !now.Age || !now.Asks {
						t.Errorf("%s: it shows %+v", at, now)
					}
				}
				c.Run("window.passed = new Set()", nil)
				reached, refresh := []string(nil), false
				for {
					c.Press("Tab")
					var at struct {
						End, Refresh bool
						Menu         string
					}
					c.Run(`(() => {
						const e = document.activeElement, end = e === document.body || passed.has(e);
						passed.add(e);
						return {End: end, Refresh: e.matches('#refresh button'), Menu: !end && e.closest('.views, .labels, .find') ? e.localName + ' ' + e.innerText.trim() : ''};
					})()`, &at)
					if at.End {
						break
					}
					refresh = refresh || at.Refresh
					if at.Menu != "" {
						reached = append(reached, at.Menu)
					}
				}
				if !refresh || !slices.Equal(reached, menu) {
					t.Errorf("%s at %d pixels: the keyboard reaches the refresh %t, and of the menu, the labels and the search %q, and not %q", path, width, refresh, reached, menu)
				}
			}
		}
		for _, path := range []string{home + "machines", home + "status"} {
			open(path)
			c.Click(".views a")
			c.Wait("location.pathname === '" + home + "' && document.querySelector('h1').innerText === 'Active'")
		}
	}
}

func TestActiveLeadsToStatusOnANarrowScreenOnly(t *testing.T) {
	t.Parallel()
	w := layout(t)
	c, _ := w.chromium(home)
	base := originOf(c)
	for _, width := range []int{360, 819, 820, 1440} {
		for _, scheme := range []string{"light", "dark"} {
			w.chosen(c, base, home, scheme, width)
			at := fmt.Sprintf("at %d pixels, %s", width, scheme)
			var found struct {
				Shown         int
				Beside, Thumb bool
				Menu          []string
			}
			c.Run(`(() => {
				const box = e => e.getBoundingClientRect(), all = [...document.querySelectorAll('main a')].filter(e => e.innerText.trim() === 'Status' && e.checkVisibility());
				const title = box(document.querySelector('h1')), link = all[0] && box(all[0]);
				return {Shown: all.length, Beside: !!link && link.left >= title.left + 60 && link.left - title.left < 200 && Math.abs(link.top + link.bottom - title.top - title.bottom) < 8,
					Thumb: !!link && link.width >= 44 && link.height >= 44 && link.right <= innerWidth && document.elementFromPoint(link.left + 3, link.top + 3) === all[0] && document.elementFromPoint(link.right - 3, link.bottom - 3) === all[0],
					Menu: [...document.querySelectorAll('.views a')].filter(e => e.checkVisibility()).map(e => e.firstChild.data.trim())};
			})()`, &found)
			narrow := width < 820
			if narrow && (found.Shown != 1 || !found.Beside || !found.Thumb) || !narrow && (found.Shown != 0 || !slices.Contains(found.Menu, "Machines") || !slices.Contains(found.Menu, "Agents")) {
				t.Errorf("%s: the way to Status is %+v", at, found)
			}
			var bad []string
			if c.Run(unreadable, &bad); len(bad) != 0 {
				t.Errorf("%s: these are below 4.5:1: %q", at, bad)
			}
			c.Run("window.passed = new Set()", nil)
			reached := false
			for !reached {
				c.Press("Tab")
				var on struct{ End, Status, Seen bool }
				c.Run(`(() => {
					const e = document.activeElement, s = getComputedStyle(e), end = e === document.body || passed.has(e);
					passed.add(e);
					return {End: end, Status: e.innerText.trim() === 'Status', Seen: s.outlineStyle !== 'none' && parseFloat(s.outlineWidth) >= 2};
				})()`, &on)
				if on.End {
					break
				}
				if reached = on.Status; reached && !on.Seen {
					t.Errorf("%s: Status has the keyboard and does not show it", at)
				}
			}
			if reached != narrow {
				t.Errorf("%s: the keyboard reaches Status: %t", at, reached)
			}
			if reached {
				c.Press("Enter")
				c.Wait("location.pathname === '" + home + "status' && document.querySelector('h1').innerText === 'Status'")
			}
		}
	}
}

func TestStatusIsReadOnAPhoneWithoutScriptsAndByTheKeyboard(t *testing.T) {
	t.Parallel()
	w := busy(t)
	c, _ := w.chromium(home)
	base := originOf(c)
	c.Scripts(false)
	c.Look(360, 800, "light", "reduce")
	c.Open(base + home)
	c.Wait("document.querySelector('.to-status')")
	press := func(selector, then string) {
		t.Helper()
		reached := false
		for i := 0; i < 60 && !reached; i++ {
			c.Press("Tab")
			c.Run(fmt.Sprintf("document.activeElement.matches(%q) && getComputedStyle(document.activeElement).outlineStyle === 'solid'", selector), &reached)
		}
		if !reached {
			t.Fatalf("the keyboard does not reach %s, or does not show it", selector)
		}
		c.Press("Enter")
		c.Wait(then)
		fits := false
		if c.Run("document.documentElement.scrollWidth <= innerWidth", &fits); !fits {
			t.Errorf("after %s the page is wider than the screen", selector)
		}
	}
	press(".to-status", "location.pathname === '"+home+"status' && document.querySelector('#agent-scribe')")
	press("#machine-4 .turn", "document.querySelector('#machine-4 + tr.detail')?.innerText.includes('Works on')")
	press("#agent-scribe .turn", "document.querySelector('#agent-scribe + tr.detail')?.innerText.includes('Fallback') && !document.querySelector('#machine-4 + tr.detail')")
	press(".views a", "location.pathname === '"+home+"' && document.querySelector('h1').innerText === 'Active'")
}

func TestTheMenuIsReadableAndReachedByTheKeyboardInBothThemes(t *testing.T) {
	t.Parallel()
	w := layout(t)
	for id, tags := range map[string][]string{"sto_wet": {"mood:wet"}, "sto_also": {"mood:wet", "alone"}} {
		w.raise(id, tags...)
	}
	c, _ := w.chromium(home)
	base := originOf(c)
	for path, marked := range map[string]string{home: "Active", listed + "?tag=mood%3Awet": "Stories"} {
		for _, scheme := range []string{"light", "dark"} {
			w.chosen(c, base, path, scheme, 1440)
			at := path + ", " + scheme
			var bad []string
			if c.Run(unreadable, &bad); len(bad) != 0 {
				t.Errorf("%s: these are below 4.5:1: %q", at, bad)
			}
			var menu struct {
				Marked string
				Beside bool
				Links  []string
			}
			c.Run(`(() => {
				const box = e => e.getBoundingClientRect(), first = document.querySelector('.views a'), counts = first.querySelectorAll('.count');
				return {Marked: document.querySelector('.views [aria-current]').firstChild.data.trim(),
					Beside: counts.length === 1 && counts[0].innerText === '3 / 1 / 2' && box(counts[0]).top >= box(first).top && box(counts[0]).right <= box(first).right,
					Links: [...document.querySelectorAll('.views a')].map(e => e.innerText)};
			})()`, &menu)
			if menu.Marked != marked || !menu.Beside || len(menu.Links) != 9 {
				t.Errorf("%s: the menu is %+v", at, menu)
			}
			c.Run("(() => { const e = document.querySelector('.views'); e.tabIndex = -1; e.focus(); })()", nil)
			for _, want := range menu.Links {
				c.Press("Tab")
				var on struct {
					Text string
					Seen bool
				}
				c.Run("(e => ({Text: e.innerText, Seen: getComputedStyle(e).outlineStyle !== 'none' && parseFloat(getComputedStyle(e).outlineWidth) >= 2}))(document.activeElement)", &on)
				if on.Text != want || !on.Seen {
					t.Errorf("%s: the keyboard is at %q, and not at %q, and shows it: %t", at, on.Text, want, on.Seen)
				}
			}
			reached := false
			for range 80 {
				c.Press("Tab")
				if c.Run("document.activeElement.matches('.labels summary')", &reached); reached {
					break
				}
			}
			if !reached {
				t.Fatalf("%s: the keyboard does not reach the other tags", at)
			}
			c.Press("Enter")
			c.Wait("[...document.querySelectorAll('.labels details[open] a')].some(e => e.checkVisibility() && e.innerText.startsWith('tag:alone'))")
		}
	}
}

func TestTheHeadingOperationsLooksLikeTheHeadingTagsAndNotLikeAnEntry(t *testing.T) {
	t.Parallel()
	w := layout(t)
	w.raise("sto_tagged", "mood:wet")
	c, _ := w.chromium(home)
	base := originOf(c)
	for _, scheme := range []string{"light", "dark"} {
		w.chosen(c, base, home, scheme, 1440)
		var got struct {
			Found, Between, Link bool
			Look, Tags           []string
			Colour, Entry        string
			Cursor               string
		}
		c.Run(`(() => {
			const named = (within, name) => [...document.querySelectorAll(within + ' h2')].find(e => e.textContent === name);
			const heading = named('.views', 'Operations'), tags = named('.labels', 'Tags');
			if (!heading || !tags) return {};
			const links = [...document.querySelectorAll('.views a')], box = e => e.getBoundingClientRect(), at = links.findIndex(e => e.innerText.startsWith('Stories'));
			const look = e => { const s = getComputedStyle(e); return [s.fontFamily, s.fontSize, s.fontWeight, s.letterSpacing, s.textTransform, s.color, s.paddingLeft]; };
			return {Found: true, Between: box(links[at]).bottom <= box(heading).top && box(heading).bottom <= box(links[at + 1]).top, Link: Boolean(heading.querySelector('a, button') || heading.closest('a, button')),
				Look: look(heading), Tags: look(tags), Colour: getComputedStyle(heading).color, Entry: getComputedStyle(links[at + 1]).color, Cursor: getComputedStyle(heading).cursor};
		})()`, &got)
		if !got.Found || !got.Between || got.Link || !slices.Equal(got.Look, got.Tags) || !slices.Contains(got.Look, "uppercase") || got.Colour == got.Entry || got.Cursor == "pointer" {
			t.Errorf("%s: the heading Operations is %+v", scheme, got)
		}
	}
}

func TestAWindowThatIsMadeNarrowerOrWiderFollowsWithoutAReload(t *testing.T) {
	t.Parallel()
	w := layout(t)
	w.raise("sto_tagged", "mood:wet")
	w.raise("sto_also", "mood:wet")
	c, asked := w.chromium(home)
	base := originOf(c)
	for path, narrow := range map[string][]string{home: nil, home + "machines": {"a Active"}} {
		c.Look(1440, 900, "light", "reduce")
		c.Open(base + path)
		c.Wait("location.pathname === '" + path + "' && document.querySelector('#refresh button:not([hidden])')")
		c.Run("window.stays = true", nil)
		before := asked.Load()
		for _, width := range []int{1440, 819, 820, 1440} {
			c.Look(width, 900, "light", "reduce")
			var shown []string
			c.Run(menuShown, &shown)
			if width < 820 {
				if !slices.Equal(shown, narrow) {
					t.Errorf("%s at %d pixels: of the menu, the labels and the search %q is shown, and not %q", path, width, shown, narrow)
				}
				continue
			}
			var left bool
			c.Run(`(() => {
				const box = e => e.getBoundingClientRect(), links = [...document.querySelectorAll('.views a')], edge = box(document.querySelector('.entries')).left;
				return links.length > 5 && links.every(e => e.checkVisibility()) && new Set(links.map(e => Math.round(box(e).left))).size === 1
					&& ['.views', '.labels'].every(s => document.querySelector(s).checkVisibility() && box(document.querySelector(s)).right <= edge)
					&& document.querySelector('.labels a').checkVisibility() && document.querySelector('.find input').checkVisibility() && document.documentElement.scrollWidth <= innerWidth;
			})()`, &left)
			if !left {
				t.Errorf("%s at %d pixels: the menu and the labels are not on the left with the search beside them: %q", path, width, shown)
			}
		}
		var stays bool
		if c.Run("window.stays === true", &stays); !stays || asked.Load() != before {
			t.Errorf("%s: the page is the same one %t, and the server was asked %d times", path, stays, asked.Load()-before)
		}
	}
}

func TestAnActionIsReadAndAnsweredFromActiveOnANarrowScreen(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	doing, deciding, allowing := w.asks("sto_1", errand), w.asks("sto_2", choosing), w.asks("sto_3", permit)
	c, _ := w.chromium(home)
	base := originOf(c)
	c.Look(360, 800, "light", "reduce")
	c.Open(base + home)
	for _, s := range []struct {
		id, option, button, answer string
		action                     uint64
		says                       []string
	}{
		{"sto_1", "", "Done", "done", doing, append([]string{errand.Reason}, errand.Steps...)},
		{"sto_2", "3", "Choose", "3", deciding, []string{choosing.Reason, "Black", "It is dear.", "Blue", "It fades.", "Red", "It shouts."}},
		{"sto_3", "", "Always allow", "always", allowing, []string{permit.Reason, permit.Act, permit.Target, permit.Refused, "only once it is reviewed"}},
	} {
		w.source.acts = nil
		c.Wait("location.pathname === '" + home + "' && document.querySelector('#s-" + s.id + "') && document.querySelector('#refresh button:not([hidden])')")
		c.Click("#s-" + s.id + " td:last-child")
		c.Wait("document.querySelector('#s-" + s.id + " + tr.detail .reply')")
		var at struct{ Path, Text string }
		c.Run("({Path: location.pathname, Text: document.querySelector('.opened').innerText})", &at)
		if at.Path != home {
			t.Errorf("%s opens at %s, and not in its place", s.id, at.Path)
		}
		for _, want := range append(s.says, s.button) {
			if !strings.Contains(at.Text, want) {
				t.Errorf("%s does not show %q when it is open: %s", s.id, want, at.Text)
			}
		}
		if s.option != "" {
			c.Click(".reply input[value='" + s.option + "']")
		}
		c.Run(fmt.Sprintf("[...document.querySelectorAll('.reply button')].find(e => e.textContent === %q).id = 'chosen'", s.button), nil)
		c.Click("#chosen")
		c.Wait("location.pathname === '" + atNow + "' && document.readyState === 'complete'")
		if len(w.source.acts) != 1 {
			t.Fatalf("%s of %s sent %+v", s.button, s.id, w.source.acts)
		}
		if a := w.source.acts[0]; a.What != cloud.ActReply || a.About != s.id || a.For != s.action || a.Answer != s.answer {
			t.Errorf("%s of %s sent %+v", s.button, s.id, a)
		}
		var shown []string
		if c.Run(menuShown, &shown); len(shown) != 0 {
			t.Errorf("after the answer to %s Active shows %q of the menu, the labels and the search", s.id, shown)
		}
		c.Open(base + opens(needs, w.last().ID))
		c.Wait("document.querySelector('.opened .asked a')")
		c.Click(".opened .asked a")
		c.Wait("location.pathname.includes('/acts/') && document.querySelector('.views')")
		if c.Run(menuShown, &shown); !slices.Equal(shown, []string{"a Active"}) {
			t.Errorf("on the page of the answer to %s the way on is %q, and not Active alone", s.id, shown)
		}
		c.Click(".views a")
	}
	c.Wait("location.pathname === '" + home + "'")
}

func TestAnAnswerIsTakenBackOnANarrowScreenWithTheKeyboardAndWithoutScripts(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.source.beat(working(4, "nuc"))
	w.asks("sto_1", choosing)
	c, _ := w.chromium(home)
	base := originOf(c)
	c.Scripts(false)
	c.Look(360, 800, "light", "reduce")
	c.Open(base + needs + "?open=sto_1")
	c.Wait("document.querySelector('.reply')")
	c.Click(".reply button")
	fits := func(when string) {
		t.Helper()
		ok := false
		if c.Run("document.documentElement.scrollWidth <= innerWidth", &ok); !ok {
			t.Errorf("%s the page is wider than the screen", when)
		}
	}
	reach := func(selector string) {
		t.Helper()
		var at struct{ Reached, Seen bool }
		for i := 0; i < 60 && !at.Reached; i++ {
			c.Press("Tab")
			c.Run(fmt.Sprintf("({Reached: document.activeElement === document.querySelector(%q), Seen: getComputedStyle(document.activeElement).outlineStyle === 'solid'})", selector), &at)
		}
		if !at.Reached || !at.Seen {
			t.Fatalf("Tab reaches %s: %t, and its outline is seen: %t", selector, at.Reached, at.Seen)
		}
	}
	c.Wait("location.pathname === '" + atNow + "' && document.readyState === 'complete' && !document.querySelector('#s-sto_1')")
	reply := w.last()
	w.carries(reply)
	for _, path := range []string{listed + "/sto_1", home + "acts/" + reply.ID, opens(listed, "sto_1"), opens(needs, reply.ID)} {
		c.Open(base + path)
		c.Wait(fmt.Sprintf("location.pathname + location.search === %q && document.querySelector('form[action$=\"/back\"] button')", path))
		fits(path)
	}
	c.Open(base + atNow)
	c.Wait("location.pathname === '" + atNow + "' && document.querySelector('.group h2 a')")
	reach(".group h2 a")
	c.Press("Enter")
	c.Wait("location.pathname === '" + needs + "' && document.querySelector('#" + reply.ID + "')")
	fits("with the row closed")
	reach("#" + reply.ID + " .turn")
	c.Press("Enter")
	c.Wait("document.querySelector('.opened form button')")
	reach(".opened form button")
	c.Press("Enter")
	c.Wait("location.pathname === '" + atNow + "' && document.querySelector('#s-sto_1')")
	fits("once it was pressed")
	w.carries(w.last())
	c.Open(base + opens(atNow, "s-sto_1"))
	c.Wait("document.querySelectorAll('.reply input[type=radio]').length === 3")
	fits("after it was taken back")
}

func TestAC16NoCellOfAViewRunsIntoTheNext(t *testing.T) {
	w := layout(t)
	w.raise("sto_26a729d0")
	w.must(w.book.Move("sto_26a729d0", "attic", "", "no ink", patron))
	c, _ := w.chromium(home)
	for _, width := range []int{400, 820, 1440} {
		c.Look(width, 900, "light", "reduce")
		var at struct {
			IDs, Steps int
			Over       []string
		}
		c.Run(`document.fonts.ready.then(() => {
			const cells = [...document.querySelectorAll('.entries .row td')], over = [];
			for (const cell of cells) {
				const right = cell.getBoundingClientRect().right, walk = document.createTreeWalker(cell, NodeFilter.SHOW_TEXT);
				while (walk.nextNode()) {
					const text = document.createRange();
					text.selectNodeContents(walk.currentNode);
					let end = text.getBoundingClientRect().right;
					for (let box = walk.currentNode.parentElement; box !== cell.parentElement; box = box.parentElement) {
						if (getComputedStyle(box).textOverflow === 'ellipsis') end = Math.min(end, box.getBoundingClientRect().right);
					}
					if (end > right + 0.5) over.push(cell.textContent.trim());
				}
			}
			for (const badge of document.querySelectorAll('.entries .row .badge')) if (badge.getClientRects()[0].height > 24) over.push(badge.textContent + ' is broken');
			return {IDs: document.querySelectorAll('.entries .row .id').length, Steps: document.querySelectorAll('.entries .row .badge').length, Over: over};
		})`, &at)
		if at.IDs < 4 || at.Steps < 3 || len(at.Over) != 0 {
			t.Errorf("AC16: at %d pixels %d entries and %d steps are shown, and these run over: %q", width, at.IDs, at.Steps, at.Over)
		}
	}
}

const whoseTurn = `(() => {
	const canvas = document.createElement('canvas');
	canvas.width = canvas.height = 1;
	const ink = canvas.getContext('2d', {willReadFrequently: true}), box = e => e.getBoundingClientRect(), bad = [], names = {};
	const probe = document.createElement('div');
	probe.style.color = 'var(--state-waiting)';
	document.body.append(probe);
	const amber = getComputedStyle(probe).color;
	probe.remove();
	for (const row of document.querySelectorAll('tr.row')) {
		const say = what => bad.push(row.id + ': ' + what), cell = row.querySelector('.who'), name = cell.querySelector('.name');
		if (!name || !name.checkVisibility()) { say('it does not say whose turn it is'); continue; }
		const text = document.createRange();
		text.selectNodeContents(name);
		if (box(text).right > box(cell).right + 0.005 || box(cell).right > innerWidth || cell.scrollWidth > cell.clientWidth) say('its who is cut');
		if ((getComputedStyle(name).color === amber) !== (name.innerText === 'operator')) say(name.innerText + ' has the colour ' + getComputedStyle(name).color);
		if (innerWidth === 360 && box(cell).bottom > box(row.querySelector('.says')).top + 1) say('its who is not in the first line');
		if (box(row.querySelector('.updated')).left < box(cell).right) say('its who runs into the age');
		names[row.id.slice(2)] = name.innerText;
	}
	for (const e of [document.documentElement, ...document.querySelectorAll('.table-scroll')]) if (e.scrollWidth > e.clientWidth) bad.push(e.localName + ' is wider than the screen');
	for (const e of document.querySelectorAll('.opened')) if (box(e).right > innerWidth) bad.push('the opened row is wider than the screen');
	return {Names: names, Bad: bad};
})()`

func TestWhoIsWholeOnEveryWidthAndAmberForTheOperator(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.looksFirst()
	const long = " which goes on for as long as it may go on, and then for a while longer, so that no screen is wide enough"
	for id, call := range map[string]engine.Call{"sto_1": errand, "sto_2": choosing, "sto_3": errand, "sto_4": choosing} {
		call.Title += long
		if action := w.asks(id, call); id < "sto_3" {
			w.must(w.book.Release(action, itsKey+long+strings.Repeat("unbroken", 20), keeper))
		}
	}
	c, _ := w.chromium(home)
	base := originOf(c)
	all := map[string]string{"sto_1": "operator", "sto_2": "operator", "sto_3": engine.ForOrchestrator, "sto_4": engine.ForOrchestrator}
	for path, want := range map[string]map[string]string{home: all, opens(home, "sto_1"): all, needs: all, opens(needs, "sto_3"): all,
		listed + "/sto_1": {"sto_1": "operator"}, listed + "/sto_4": {"sto_4": engine.ForOrchestrator}} {
		for _, width := range []int{360, 820, 1440} {
			for _, scheme := range []string{"light", "dark"} {
				w.chosen(c, base, path, scheme, width)
				var at struct {
					Names map[string]string
					Bad   []string
				}
				if c.Run(whoseTurn, &at); !maps.Equal(at.Names, want) || len(at.Bad) != 0 {
					t.Errorf("%s at %d pixels, %s: it names %v, and not %v, and %q", path, width, scheme, at.Names, want, at.Bad)
				}
				var bad []string
				if c.Run(unreadable, &bad); len(bad) != 0 {
					t.Errorf("%s at %d pixels, %s: these are below 4.5:1: %s", path, width, scheme, strings.Join(bad, ", "))
				}
				if dir := os.Getenv("SATELLE_TEST_SHOTS"); dir != "" {
					c.Shoot(filepath.Join(dir, fmt.Sprintf("who-%s-%d-%s.png", strings.NewReplacer("/", "-", "?", "-").Replace(strings.Trim(path, "/")), width, scheme)))
				}
			}
		}
	}
}

func TestAnActionIsAnsweredByKeyboardWithoutScriptsOnANarrowScreenInBothThemes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.looksFirst()
	w.apply(questioned)
	question := w.wonders("sto_1")
	w.must(w.book.Release(question, "yes It scans well.", conductor))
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
		w.source.acts = nil
		w.chosen(c, base, home, scheme, 360)
		reach("the question", "#s-sto_1 .turn")
		c.Press("Enter")
		c.Wait("document.querySelector('.opened .reply')")
		c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
		var at struct {
			Fits, Kind bool
			Largest    []string
		}
		c.Run(`(() => { const size = e => parseFloat(getComputedStyle(e).fontSize), all = [...document.querySelectorAll('.opened *, #s-sto_1 *')].filter(e => [...e.childNodes].some(n => n.nodeType === 3 && n.textContent.trim())),
			most = Math.max(...all.map(size));
			return {Fits: document.documentElement.scrollWidth <= innerWidth, Kind: (e => e.scrollWidth <= e.clientWidth)(document.querySelector('#s-sto_1 .stage')), Largest: all.filter(e => size(e) === most).map(e => e.textContent)}; })()`, &at)
		if !at.Fits || !at.Kind || !slices.Equal(at.Largest, []string{"Does Title of sto_1 please?"}) {
			t.Errorf("%s: the opened action fits the screen: %t, its kind is whole: %t, and its largest type is %q", scheme, at.Fits, at.Kind, at.Largest)
		}
		var bad []string
		if c.Run(unreadable, &bad); len(bad) != 0 {
			t.Errorf("%s: these are below 4.5:1: %s", scheme, strings.Join(bad, ", "))
		}
		if dir := os.Getenv("SATELLE_TEST_SHOTS"); dir != "" {
			c.Shoot(filepath.Join(dir, "question-"+scheme+".png"))
		}
		reach("the button No", ".reply button[value=no]")
		c.Press("Enter")
		c.Wait("document.activeElement === document.querySelector('.reply textarea')")
		if len(w.source.acts) != 0 {
			t.Errorf("%s: No without a word sent %+v", scheme, w.source.acts)
		}
		reach("the button Yes", ".reply button[value=yes]")
		c.Press("Enter")
		c.Wait("location.pathname === '" + atNow + "' && document.readyState === 'complete'")
		if len(w.source.acts) != 1 || w.source.acts[0].What != cloud.ActAnswer || w.source.acts[0].For != question || w.source.acts[0].Answer != "yes" || w.source.acts[0].Reason != "" {
			t.Errorf("%s: Yes sent %+v", scheme, w.source.acts)
		}
	}
}

func TestAWarningIsClearedByKeyboardWithoutScriptsOnANarrowScreenInBothThemes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first, silent := working(4, "home"), working(5, "nuc-of-the-northern-abbey-and-its-daughter-houses")
	first.Agents, silent.Gone = limited("spare", time.Now().Add(time.Hour)), true
	first.Offer = offers("2.3.32", "0123abcd", 6, 6, `,"lacks":{"tool quill":"it is not installed"}`)
	silent.Offer = first.Offer
	w.source.beat(first, silent)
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
		w.source.cleared = nil
		w.chosen(c, base, home, scheme, 360)
		c.Wait("!document.querySelector('.issues button:not(.turn), .issues form')")
		reach("the row", "#issue-away-5 .turn")
		c.Press("Enter")
		c.Wait("document.readyState === 'complete' && document.querySelector('#issue-away-5 + tr.detail')")
		c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
		var at struct {
			Fits  bool
			Names []string
			Bad   []string
		}
		c.Run(`(() => {
			const buttons = [...document.querySelectorAll('.issues .opened form button')], bad = [];
			for (const e of buttons) {
				e.scrollIntoView({block: 'center'});
				const row = e.closest('tr').getBoundingClientRect(), at = e.getBoundingClientRect();
				if (at.height < 24 || at.width < 24 || at.left < row.left || at.right > row.right || at.top < row.top || at.bottom > row.bottom) bad.push('it is small or not in its row');
				if (document.elementFromPoint(at.left + at.width / 2, at.top + at.height / 2) !== e) bad.push('something lies on it');
				for (const other of e.closest('tr').querySelectorAll('p, dd')) {
					const by = other.getBoundingClientRect();
					if (by.left < at.right && by.right > at.left && by.top < at.bottom && by.bottom > at.top) bad.push('it lies on ' + other.className);
				}
			}
			return {Fits: document.documentElement.scrollWidth <= innerWidth, Names: buttons.map(e => e.ariaLabel), Bad: bad};
		})()`, &at)
		if !at.Fits || len(at.Bad) != 0 {
			t.Errorf("%s: the page fits the screen: %t, and of the buttons %q", scheme, at.Fits, at.Bad)
		}
		w.equal(scheme+": the names of the buttons", at.Names, "Clear nuc-of-the-northern-abbey-and-its-daughter-houses: no answer")
		if dir := os.Getenv("SATELLE_TEST_SHOTS"); dir != "" {
			c.Shoot(filepath.Join(dir, "issues-"+scheme+".png"))
		}
		var bad []string
		if c.Run(unreadable, &bad); len(bad) != 0 {
			t.Errorf("%s: these are below 4.5:1: %s", scheme, strings.Join(bad, ", "))
		}
		reach("the button Clear", "#issue-away-5 + tr.detail form button")
		c.Press("Enter")
		c.Wait("location.pathname === '" + atNow + "' && document.readyState === 'complete' && !document.querySelector('#issue-away-5') && document.querySelector('#issue-limit-scribe')")
		reach("the link to what was cleared", "a[href='?cleared=1']")
		c.Press("Enter")
		c.Wait("document.readyState === 'complete' && document.querySelector('#issue-away-5 .waits')?.textContent.startsWith('cleared, ') && !document.querySelector('.issues form button')")
		c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"')", nil)
		if c.Run(unreadable, &bad); len(bad) != 0 {
			t.Errorf("%s, with what was cleared: these are below 4.5:1: %s", scheme, strings.Join(bad, ", "))
		}
		if dir := os.Getenv("SATELLE_TEST_SHOTS"); dir != "" {
			c.Shoot(filepath.Join(dir, "cleared-"+scheme+".png"))
		}
	}
}

func TestAMarkedActionStandsFirstAndColoursTheNumberOfActionsWhileItIsOpen(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.looksFirst()
	var actions []uint64
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
		actions = append(actions, w.asks(id, errand))
	}
	c, _ := w.chromium(home)
	base := originOf(c)
	looks := func(when, colour string, backs int, want ...string) {
		t.Helper()
		for _, path := range []string{home, needs} {
			for _, scheme := range []string{"light", "dark"} {
				w.chosen(c, base, path, scheme, 1440)
				var at struct {
					Rows, Got []string
					Want      string
				}
				c.Run(fmt.Sprintf(`(() => {
					const probe = document.createElement('div');
					document.body.append(probe);
					const [want, muted] = ['%s', '--muted'].map(name => { probe.style.color = 'var(' + name + ')'; return getComputedStyle(probe).color; });
					probe.remove();
					return {Rows: [...document.querySelectorAll('tr.row[id^=s-]')].map(e => e.id.slice(2)),
						Got: [...document.querySelectorAll('.views a[href$="/needs"] .count > span')].map((e, i) => { const got = getComputedStyle(e).color; return i ? (got === muted ? 'quiet' : got) : got === want ? 'right' : got; }), Want: want};
				})()`, colour), &at)
				if numbers := []string{"right", "quiet"}[:1+min(backs, 1)]; !slices.Equal(at.Rows, want) || !slices.Equal(at.Got, numbers) {
					t.Errorf("%s: %s, %s: the rows are %q, and not %q, and the numbers are %q, and the first is not %s", when, path, scheme, at.Rows, want, at.Got, at.Want)
				}
			}
		}
	}
	looks("with none marked", "--muted", 0, "sto_1", "sto_2", "sto_3", "sto_4")
	w.must(w.book.Release(actions[3], itsKey, keeper))
	w.must(w.book.Release(actions[1], itsKey, keeper))
	looks("with two marked", "--state-waiting", 0, "sto_2", "sto_4", "sto_1", "sto_3")
	answers := func(i int) {
		a := cloud.Act{ID: idOf(i), By: "ann", What: cloud.ActReply, About: fmt.Sprintf("sto_%d", i+1), For: actions[i], Answer: engine.ReplyDone, Made: time.Now()}
		w.source.acts = append(w.source.acts, a)
		w.carries(a)
	}
	answers(3)
	looks("with one of the marked answered", "--state-waiting", 1, "sto_2", "sto_1", "sto_3")
	answers(1)
	looks("with the marked ones answered", "--muted", 2, "sto_1", "sto_3")
}

func TestTheFirstNumberOfActiveIsAmberOnlyWhileAnActionWaitsForTheOperator(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.looksFirst()
	w.create("sto_next", engine.Created{Title: "Ode"})
	w.toInking("sto_next")
	c, _ := w.chromium(home)
	base := originOf(c)
	looks := func(when, numbers, first string) {
		t.Helper()
		for _, scheme := range []string{"light", "dark"} {
			w.chosen(c, base, home, scheme, 1440)
			var at struct {
				Numbers string
				Colours []string
			}
			c.Run(`(() => {
				const probe = document.createElement('div'), names = {};
				document.body.append(probe);
				for (const name of ['muted', 'state-waiting']) { probe.style.color = 'var(--' + name + ')'; names[getComputedStyle(probe).color] = name; }
				probe.remove();
				const count = document.querySelector('.views a .count');
				return {Numbers: count.innerText, Colours: [...count.children].map(e => names[getComputedStyle(e).color] || 'another')};
			})()`, &at)
			if want := []string{first, "muted", "muted"}; at.Numbers != numbers || !slices.Equal(at.Colours, want) {
				t.Errorf("%s, %s: the numbers are %s in %q, and not %s in %q", when, scheme, at.Numbers, at.Colours, numbers, want)
			}
		}
	}
	looks("with no action", "0 / 0 / 1", "muted")
	action := w.asks("sto_1", errand)
	looks("with an action of the orchestrator", "1 / 0 / 1", "muted")
	w.must(w.book.Release(action, itsKey, keeper))
	looks("once it is passed on to the operator", "1 / 0 / 1", "state-waiting")
	w.must(w.book.Reply(action, engine.ReplyDone, "", patron))
	looks("once the operator answered", "0 / 0 / 1", "muted")
	w.apply(func(set *engine.Set) { set.People = map[string][]string{"ann": {"patron"}} })
	w.asks("sto_2", errand)
	looks("where the operator is asked first", "1 / 0 / 1", "state-waiting")
}

func TestALabelNamesItsTopicWhereTheHeadingsAreHidden(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.looksFirst()
	w.apply(func(set *engine.Set) {
		wishing(set)
		set.Actions = &engine.Actions{First: engine.ForOrchestrator}
	})
	w.must(w.book.Release(w.asks("sto_1", errand), itsKey, keeper))
	w.create("sto_2", engine.Created{Title: "Ode"})
	w.start("sto_2")
	w.pleads("ask_1", "A wish", "", engine.Origin{})
	w.source.crew = staffed()
	scribe := cloud.Agent{Name: "scribe", Program: "quill", Model: "goose", State: cloud.Failing, Reason: "nobody is signed in", Checked: beaten}
	w.source.hosts = []cloud.Host{{ID: 4, Machine: "nuc", Prime: true, Serves: true, Seen: beaten, Agents: []cloud.Agent{scribe}, Offer: offers("2.3.32", "0123abcd", 6, 6, "")},
		{ID: 5, Machine: "shed", Gone: true, Seen: beaten, Offer: offers("2.3.32", "0123abcd", 6, 6, "")}}
	c, _ := w.chromium(home)
	base := originOf(c)
	for path, want := range map[string]map[string]string{
		home:              {"s-sto_1": "action: who:", "s-sto_2": "step:", "issue-fails-scribe": "issue: machine:"},
		home + "machines": {"machine-4": "role:"},
		home + "agents":   {"agent-scribe": "state: machine:"},
		home + "status":   {"machine-4": "role:", "machine-5": "state: role:", "agent-scribe": "state: machine:"},
		membersAt:         {"member-bo": "role:", "invitation-7": "state: role:"},
		asked:             {"s-ask_1": "status:"},
	} {
		for _, width := range []int{400, 1440} {
			w.chosen(c, base, path, "light", width)
			var got map[string]string
			c.Run(`Object.fromEntries([...document.querySelectorAll('tr.row')].map(row => [row.id, [...row.querySelectorAll('[data-label]')].filter(e => e.checkVisibility())
				.map(e => getComputedStyle(e, '::before').content).filter(shown => shown !== 'none').map(shown => shown.replaceAll('"', '')).join(' ')]))`, &got)
			for id, topics := range want {
				if width == 1440 {
					topics = ""
				}
				if topic, there := got[id]; !there || topic != topics {
					t.Errorf("at %d pixels %s of %s names the topics %q, and not %q", width, id, path, topic, topics)
				}
			}
		}
	}
}

const crowd = 30

func lengthy(t *testing.T) *world {
	t.Helper()
	w := laid(t, func(set *engine.Set) {
		set.Epics = &engine.Epics{Tag: "aim"}
		set.Repositories = nil
		for i := range crowd {
			set.Repositories = append(set.Repositories, fmt.Sprintf("shelf-%02d", i))
		}
	})
	host := working(4, "nuc")
	for i := range crowd {
		id := fmt.Sprintf("sto_%02d", i)
		w.create(id, engine.Created{Title: "Title of " + id, Tags: []string{fmt.Sprintf("aim:%02d", i), "aim:14"}})
		_, err := w.book.Ask(id, errand, keeper)
		w.must(err)
		host.Agents = append(host.Agents, cloud.Agent{Name: fmt.Sprintf("scribe-%02d", i), Program: "quill", Model: "goose", State: cloud.Working, Checked: beaten})
	}
	w.source.hosts = []cloud.Host{host}
	return w
}

const recorded = `document.addEventListener('click', e => {
	const line = e.target.closest('tbody')?.querySelector('tr.row');
	if (line) sessionStorage.setItem('line', JSON.stringify({id: line.id, top: line.getBoundingClientRect().top, at: location.pathname + location.search}));
}, true)`

const (
	movedBy = "(l => document.getElementById(l.id).getBoundingClientRect().top - l.top)(JSON.parse(sessionStorage.getItem('line')))"
	painted = "new Promise(done => requestAnimationFrame(() => requestAnimationFrame(() => done(true))))"
	settled = "!document.querySelector('#refresh [aria-disabled]')"
)

func unmoved(t *testing.T, c *browsertest.Chromium, what string) {
	t.Helper()
	by := 0.0
	c.Run(painted, nil)
	if c.Run(movedBy, &by); math.Abs(by) > 1 {
		t.Errorf("%s: the line moved by %.1f pixels", what, by)
	}
}

func stands(key string, open bool) string {
	return fmt.Sprintf(`(row => row?.querySelector('.turn').ariaExpanded === '%t' && Boolean(row.nextElementSibling?.matches('.detail')) === %[1]t)(document.getElementById('%s'))`, open, key)
}

func TestAPressedLineStaysWhereItIsInEveryList(t *testing.T) {
	t.Parallel()
	w := lengthy(t)
	c, _ := w.chromium(home)
	base := originOf(c)
	c.Before(recorded)
	c.Look(1200, 500, "light", "no-preference")
	for path, keys := range map[string][]string{
		home:            {"s-sto_12", "s-sto_15", "s-sto_09", "s-sto_24"},
		needs:           {"s-sto_12", "s-sto_15", "s-sto_09", "s-sto_24"},
		listed:          {"s-sto_12", "s-sto_15", "s-sto_09", "s-sto_29"},
		epics:           {"epic-14", "in-14:sto_12", "in-14:sto_05", "epic-29"},
		performance:     {"repository-shelf-12", "repository-shelf-15", "repository-shelf-09", "repository-shelf-29"},
		home + "agents": {"agent-scribe-12", "agent-scribe-15", "agent-scribe-09", "agent-scribe-29"},
	} {
		c.Open(base + path)
		c.Wait("location.pathname === '" + path + "' && document.querySelector('#refresh button:not([hidden])') && !document.querySelector('.detail')")
		c.Run("window.stays = true", nil)
		press := func(key string, open bool) {
			t.Helper()
			c.Click(`[id="` + key + `"] td:last-child`)
			c.Wait(settled + " && " + stands(key, open))
			what := fmt.Sprintf("%s: %s, open %t", path, key, open)
			unmoved(t, c, what)
			fits := false
			if c.Run(fmt.Sprintf(`(row => { const at = row.getBoundingClientRect(), detail = row.nextElementSibling;
				return stays && scrollY > 0 && at.top >= 0 && at.bottom <= innerHeight && (!%t || Math.abs(detail.getBoundingClientRect().top - at.bottom) <= 1); })(document.getElementById('%s'))`, open, key), &fits); !fits {
				t.Errorf("%s: the line is not in view on the same page with its row below it", what)
			}
		}
		middle, last := keys[0], keys[len(keys)-1]
		for _, key := range keys {
			press(key, true)
		}
		for _, key := range keys {
			c.Wait(stands(key, true))
		}
		press(last, false)
		press(middle, false)
	}
}

func TestALinkToAnOpenRowShowsItBelowTheLinesBeforeIt(t *testing.T) {
	t.Parallel()
	w := lengthy(t)
	c, _ := w.chromium(listed)
	base := originOf(c)
	c.Look(1200, 500, "light", "no-preference")
	const row = "s-sto_14"
	seen := func(what string, open bool) {
		t.Helper()
		c.Wait("scrollY > 0 && " + stands(row, open))
		c.Run("document.fonts.ready.then(() => true)", nil)
		in := false
		if c.Run(`(() => { const rows = [...document.querySelectorAll('tr.row')], i = rows.findIndex(e => e.id === '`+row+`'), at = rows[i].getBoundingClientRect();
			return rows[i - 2].getBoundingClientRect().top >= 0 && at.top > innerHeight / 10 && at.bottom < innerHeight * 9 / 10; })()`, &in); !in {
			t.Errorf("%s: the row is not in view below the lines before it", what)
		}
	}
	c.Click("#" + row + " .turn")
	c.Wait(stands(row, true))
	address := ""
	if c.Run("document.URL", &address); !strings.Contains(address, "open=sto_14") {
		t.Fatalf("the address %s does not name the open row", address)
	}
	follow := func(to string) {
		t.Helper()
		c.Open(base + home + "agents")
		c.Wait("location.pathname.endsWith('/agents')")
		c.Open(to)
	}
	follow(address)
	seen("the address of the open row", true)
	follow(base + opens(listed, row))
	seen("an address without a fragment", true)
	c.Scripts(false)
	follow(address)
	seen("without scripts the address of the open row", true)
	c.Click("#" + row + " .turn")
	seen("without scripts a row that is closed", false)
	c.Click("#" + row + " .turn")
	seen("without scripts a row that is opened", true)
}

func TestTheArrowAndTheBrowserLeadBackToTheSamePlaceInTheList(t *testing.T) {
	t.Parallel()
	w := lengthy(t)
	for name, switches := range map[string][]string{"as it is": nil, "without its page cache": {"--disable-features=BackForwardCache"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, _ := w.chromium(listed, switches...)
			base := originOf(c)
			c.Before(recorded)
			c.Look(1200, 500, "light", "no-preference")
			c.Open(base + listed + "?tag=aim:14")
			ready := "location.pathname === '" + listed + "' && document.querySelector('#refresh button:not([hidden])') && " + settled
			c.Wait(ready)
			press := func(key string, open bool) {
				t.Helper()
				c.Click("#" + key + " .turn")
				c.Wait(settled + " && " + stands(key, open))
			}
			there := func(what string) {
				t.Helper()
				c.Run("document.querySelector('#s-sto_14 + .detail .open-story').click()", nil)
				c.Wait("location.pathname.endsWith('/stories/sto_14') && document.querySelector('.back')")
				above := false
				if c.Run("document.querySelector('.back').getBoundingClientRect().bottom <= document.querySelector('h1').getBoundingClientRect().top && !document.querySelector('#s-sto_12')", &above); !above {
					t.Errorf("%s: the page of the story does not stand alone with the arrow above its title", what)
				}
			}
			back := func(what string) {
				t.Helper()
				c.Wait(ready + " && " + stands("s-sto_14", true))
				unmoved(t, c, what)
				same := false
				if c.Run("location.pathname + location.search === JSON.parse(sessionStorage.getItem('line')).at", &same); !same {
					t.Errorf("%s: it is another list", what)
				}
			}
			both := func(what string) {
				t.Helper()
				there(what)
				c.Click(".back")
				back(what + ", by the arrow")
				there(what)
				c.Run("setTimeout(() => history.back())", nil)
				back(what + ", by the browser")
			}
			press("s-sto_14", true)
			c.Run("scrollBy({top: 37, behavior: 'instant'})", nil)
			both("from the middle")
			press("s-sto_29", true)
			press("s-sto_29", false)
			both("from below the end of the list")
		})
	}
}

func TestARepositoryIsChosenAndReadByTheKeyboardWithoutScripts(t *testing.T) {
	t.Parallel()
	w := housed(t)
	c, _ := w.chromium(home)
	base := originOf(c)
	c.Scripts(false)
	const loft = listed + "?repository=loft"
	for _, scheme := range []string{"light", "dark"} {
		is := func(what, script string) {
			t.Helper()
			ok := false
			if c.Run("Boolean("+script+")", &ok); !ok {
				t.Errorf("%s, %s: it is not so that %s", scheme, what, script)
			}
		}
		press := func(what, element, then string) {
			t.Helper()
			reached := false
			for i := 0; i < 80 && !reached; i++ {
				c.Press("Tab")
				c.Run("(e => "+element+" && getComputedStyle(e).outlineStyle !== 'none' && parseFloat(getComputedStyle(e).outlineWidth) >= 2)(document.activeElement)", &reached)
			}
			if !reached {
				t.Fatalf("%s: the keyboard does not reach %s, or does not show it", scheme, what)
			}
			c.Press("Enter")
			c.Wait(then)
		}
		readable := func(what string) {
			t.Helper()
			var bad []string
			if c.Run(unreadable, &bad); len(bad) != 0 {
				t.Errorf("%s, %s: these are below 4.5:1: %q", scheme, what, bad)
			}
		}
		w.chosen(c, base, home, scheme, 1440)
		is("the menu", `(() => {
			const box = name => [...document.querySelectorAll('.mail nav h2')].find(e => e.textContent === name).getBoundingClientRect();
			return box('Operations').bottom < box('Repos').top && box('Repos').bottom < box('Tags').top;
		})()`)
		press("the entry of loft", "e.matches('.views a') && e.innerText.startsWith('loft')", "location.search === '?repository=loft' && document.querySelector('.views [aria-current]')?.innerText.startsWith('loft') && document.querySelector('h1').innerText === 'Stories of loft'")
		w.chosen(c, base, loft, scheme, 1440)
		readable("the repository")
		press("a row", "e.matches('#s-sto_ode .turn')", "document.querySelector('#s-sto_ode + tr.detail') && new URLSearchParams(location.search).get('repository') === 'loft'")
		w.chosen(c, base, loft, scheme, 360)
		readable("the repository on a phone")
		is("on a phone", "document.querySelector('h1').innerText === 'Stories of loft' && ['h1', '.tabs a', '#s-sto_ode'].every(e => document.querySelector(e).checkVisibility()) && document.documentElement.scrollWidth <= innerWidth")
		press("the way back", "e.matches('.picked .chip') && e.innerText.startsWith('repository')", "location.pathname === '"+listed+"' && !new URLSearchParams(location.search).has('repository') && document.querySelector('h1').innerText === 'Stories' && document.querySelector('#s-sto_psalm')")
	}
}

func TestWhatAListOffersIsReachedInItsOpenedRowByKeyboardWithoutScripts(t *testing.T) {
	t.Parallel()
	for _, scheme := range []string{"light", "dark"} {
		t.Run(scheme, func(t *testing.T) {
			t.Parallel()
			w := stocked(t)
			answer := w.last().ID
			c, _ := w.chromium(home)
			base := originOf(c)
			c.Scripts(false)
			reach := func(selector string) {
				t.Helper()
				for range 120 {
					c.Press("Tab")
					var at struct{ There, Seen bool }
					c.Run(fmt.Sprintf("(e => ({There: e.matches(%q), Seen: getComputedStyle(e).outlineStyle !== 'none' && parseFloat(getComputedStyle(e).outlineWidth) >= 2}))(document.activeElement)", selector), &at)
					if at.There {
						if !at.Seen {
							t.Errorf("%s has the keyboard and does not show it", selector)
						}
						return
					}
				}
				t.Fatalf("the keyboard does not reach %s", selector)
			}
			for _, on := range []struct {
				path, key, button string
				reason            bool
				then              string
			}{
				{plants, "schedule-dust", "form:has(.why) button", true, "document.querySelector('#schedule-dust + tr.detail .asked')?.textContent.includes('hold schedule dust')"},
				{wanted, "s-sto_90", "form:has(.why) button", true, "document.querySelector('#s-sto_90 .says')?.textContent.includes('waits for a machine')"},
				{home + "slack", "channel-C1", "form button", false, "!document.querySelector('#channel-C1') && document.querySelector('[name=channel]')"},
				{needs, answer, ".asked button", false, "location.pathname === '" + atNow + "' && document.querySelector('#s-sto_told')"},
			} {
				w.chosen(c, base, on.path, scheme, 360)
				reach("#" + on.key + " .turn")
				c.Press("Enter")
				detail := "#" + on.key + " + tr.detail "
				c.Wait("document.readyState === 'complete' && document.querySelector('" + detail + "')")
				c.Run("document.documentElement.setAttribute('data-theme', '"+scheme+"'); document.fonts.ready.then(() => true)", nil)
				var bad []string
				if c.Run(unreadable, &bad); len(bad) != 0 {
					t.Errorf("%s: these are below 4.5:1: %q", on.path, bad)
				}
				if c.Run("[document.documentElement, ...document.querySelectorAll('.table-scroll, .panel')].filter(e => e.scrollWidth > e.clientWidth).map(e => e.localName + '.' + e.className)", &bad); len(bad) != 0 {
					t.Errorf("%s: wider than there is room: %q", on.path, bad)
				}
				if dir := os.Getenv("SATELLE_TEST_SHOTS"); dir != "" {
					c.Shoot(filepath.Join(dir, "opened-"+on.key+"-"+scheme+".png"))
				}
				if on.reason {
					reach(detail + ".why input")
					c.Type("the broom is away")
				}
				reach(detail + on.button)
				c.Press("Enter")
				c.Wait("document.readyState === 'complete' && " + on.then)
			}
		})
	}
}
