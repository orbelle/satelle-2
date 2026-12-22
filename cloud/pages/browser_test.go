package pages_test

import (
	"cmp"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/web/assets"
)

func (w *world) chromium(path string) (*browsertest.Chromium, *atomic.Int64) {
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
	c := browsertest.NewChromium(w.t)
	c.Look(1600, 1000, "light", "no-preference")
	c.Open(ts.URL + path)
	return c, asked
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
	const open, shut = "document.querySelector('#s-sto_6 + tr.detail')", "!document.querySelector('tr.detail')"
	c.Wait(shut)
	c.Click("#s-sto_6 td:nth-child(5)")
	c.Wait(open)
	c.Click("#s-sto_6 .turn")
	c.Wait("document.URL.includes('shut=sto_6') && " + shut)
	c.Run("document.querySelector('#s-sto_6 a').focus()", nil)
	c.Press("Enter")
	c.Wait("document.URL.includes('open=sto_6') && " + open)
	c.Run("document.querySelector('#s-sto_6 .turn').focus()", nil)
	c.Press("Enter")
	c.Wait("document.URL.includes('shut=sto_6') && " + shut)
	c.Click(`#s-sto_6 .chip[value="epic:night"]`)
	c.Wait("document.URL.includes('tag=epic%3Anight') && document.URL.includes('category=verse') && document.querySelectorAll('tr.row').length === 1")
	c.Run("document.querySelector('input[name=q]').focus()", nil)
	c.Press("Enter")
	c.Wait("document.URL.includes('q=&') && document.querySelectorAll('tr.row').length === 1 && !document.querySelector('tr.detail')")
}

const unreadable = `(() => {
	const canvas = document.createElement('canvas');
	canvas.width = canvas.height = 1;
	const ink = canvas.getContext('2d', {willReadFrequently: true});
	const light = () => {
		const [r, g, b] = Array.from(ink.getImageData(0, 0, 1, 1).data).map(v => v / 255).map(v => v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
		return 0.2126 * r + 0.7152 * g + 0.0722 * b;
	};
	const fill = colour => { ink.fillStyle = colour; ink.fillRect(0, 0, 1, 1); };
	const bad = [];
	for (const e of document.querySelectorAll('.tabs *, .search *, .picked *, .rows *')) {
		if (![...e.childNodes].some(n => n.nodeType === 3 && n.textContent.trim())) continue;
		const over = [];
		for (let up = e; up; up = up.parentElement) over.unshift(getComputedStyle(up).backgroundColor);
		over.forEach(fill);
		const under = light();
		fill(getComputedStyle(e).color);
		const text = light();
		const ratio = (Math.max(text, under) + 0.05) / (Math.min(text, under) + 0.05);
		if (ratio < 4.5) bad.push(e.className + ' ' + e.textContent.trim() + ' ' + ratio.toFixed(2));
	}
	return bad;
})()`

func TestTheListIsReadableAC5(t *testing.T) {
	c, _ := gallery(t).chromium("/f/fac_1/stories?category=verse&open=sto_1")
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
	c.Run("document.querySelector('.tabs a').focus()", nil)
	missing := map[string]bool{"INPUT": true, "chip standard": true, "chip clear": true, "table-scroll": true, "copies": true, "turn": true, "chip kv-category": true, "status": true}
	for range 60 {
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
	t.Logf("AC5: %s", strings.Join(shots, " "))
}
