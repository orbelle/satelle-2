package pages_test

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func pictured(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	picture, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return picture
}

func differs(got, want image.Image) string {
	const side, apart = 8, 24
	size := want.Bounds()
	if got.Bounds() != size {
		return fmt.Sprintf("it is %v, and not %v", got.Bounds().Max, size.Max)
	}
	mean := func(of image.Image, block image.Rectangle) (sum [3]int) {
		for y := block.Min.Y; y < block.Max.Y; y++ {
			for x := block.Min.X; x < block.Max.X; x++ {
				r, g, b, _ := of.At(x, y).RGBA()
				for i, v := range []uint32{r, g, b} {
					sum[i] += int(v >> 8)
				}
			}
		}
		for i := range sum {
			sum[i] /= block.Dx() * block.Dy()
		}
		return sum
	}
	all, other := 0, 0
	for y := 0; y < size.Max.Y; y += side {
		for x := 0; x < size.Max.X; x += side {
			block := image.Rect(x, y, x+side, y+side).Intersect(size)
			a, b := mean(got, block), mean(want, block)
			all++
			for i := range a {
				if max(a[i]-b[i], b[i]-a[i]) > apart {
					other++
					break
				}
			}
		}
	}
	if other*200 > all {
		return fmt.Sprintf("%d of its %d blocks have another colour", other, all)
	}
	return ""
}

const stilled = `(() => {
	const root = document.documentElement;
	root.setAttribute('data-theme', '%s');
	root.style.setProperty('--mono', '"Space Grotesk"');
	for (const e of document.querySelectorAll('time')) { e.removeAttribute('data-ago'); e.textContent = '5m'; }
	for (const e of document.querySelectorAll('[data-theme-toggle]')) e.style.visibility = 'hidden';
	const walk = document.createTreeWalker(document.querySelector('main'), NodeFilter.SHOW_TEXT);
	while (walk.nextNode()) walk.currentNode.data = walk.currentNode.data.replace(/\u2588/g, 'H').replace(/\u2591/g, 'o').replace(/[\u2191\u2193\u2713\u2717\u21a9\u2016\u25b6]/g, 'x');
	return document.fonts.ready.then(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(() => done(true)))));
})()`

func (w *world) looksAsKept(what, file string, shoot func(path string)) {
	w.t.Helper()
	kept := filepath.Join("testdata", "pictures", file)
	if os.Getenv("SATELLE_TEST_PICTURES") != "" {
		w.must(os.MkdirAll(filepath.Dir(kept), 0o755))
		shoot(kept)
		return
	}
	made := filepath.Join(w.t.TempDir(), file)
	shoot(made)
	if why := differs(pictured(w.t, made), pictured(w.t, kept)); why != "" {
		dir, err := os.MkdirTemp("", "satelle-pictures")
		w.must(err)
		shown := filepath.Join(dir, file)
		shoot(shown)
		w.t.Errorf("%s does not look as %s: %s; it looks as %s", what, kept, why, shown)
	}
}

func TestActiveAndTheWaitingStoriesLookAsKept(t *testing.T) {
	w := layout(t)
	for _, c := range []struct {
		id   string
		what engine.Created
	}{
		{"sto_ode", engine.Created{Title: "An ode to rain, in four stanzas", Category: "verse", Tags: []string{"mood:wet", "priority:high"}}},
		{"sto_ballad", engine.Created{Title: "A ballad on the length of titles, which goes on for as long as a title may go on", Category: "verse", Tags: []string{"mood:dry"}}},
		{"sto_preface", engine.Created{Title: "A preface", Category: "prose", Tags: []string{"after:sto_ode"}}},
	} {
		w.create(c.id, c.what)
		w.work(c.id)
		w.must(w.book.Move(c.id, "idea", "", "agreed", patron))
	}
	c, _ := w.chromium(home)
	base := ""
	c.Run("location.origin", &base)
	hide(c)
	for name, path := range map[string]string{"now": home, "waiting": filter("start/idea")} {
		for _, width := range []int{1440, 400} {
			for _, scheme := range []string{"light", "dark"} {
				c.Look(width, 900, scheme, "reduce")
				c.Open(base + path)
				c.Wait("location.pathname + location.search === '" + path + "' && document.querySelector('#refresh button:not([hidden])')")
				c.Run(fmt.Sprintf(stilled, scheme), nil)
				w.looksAsKept(path, fmt.Sprintf("%s-%d-%s.png", name, width, scheme), c.Shoot)
			}
		}
	}
}

func TestEachKindOfRowLooksAsKeptClosedAndOpen(t *testing.T) {
	w := laid(t, func(set *engine.Set) {
		monday := set.Queues["monday"]
		monday.AtOnce = 0
		set.Queues["monday"] = monday
	})
	for id, what := range map[string]engine.Created{
		"sto_ode":      {Title: "An ode to rain, in four stanzas, which goes on for as long as an ode to rain may go on", Category: "verse", Repository: "abbey", Tags: []string{"mood:wet", "priority:high"}},
		"sto_ballad":   {Title: "A ballad on the length of titles, which goes on for as long as a title may go on", Category: "verse", Repository: "abbey", Tags: []string{"mood:dry", "after:sto_ode"}},
		"sto_epilogue": {Title: "An epilogue", Tags: []string{"after:sto_ballad"}},
		"sto_first":    {Title: "The first of a book"},
		"sto_second":   {Title: "The second of a book"},
		"sto_third":    {Title: "The third of a book"},
	} {
		w.create(id, what)
	}
	raise := func(id string) {
		w.work(id)
		w.must(w.book.Move(id, "idea", "", "agreed", patron))
	}
	queue := func(id string) {
		raise(id)
		w.finish(w.toPatron(id), engine.Passed, "", patron)
		w.start(id)
	}
	raise("sto_ode")
	w.toInking("sto_ode")
	w.must(w.book.Do(w.next("sto_ode"), machine, "host 4"))
	raise("sto_ballad")
	w.must(w.book.Move("sto_ballad", "attic", "", "the ink ran dry. It is on its way, and nobody knows for sure when it will be here, since the road over the hills is closed to every cart", patron))
	queue("sto_first")
	queue("sto_second")
	w.must(w.book.Do(w.offer(), patron, ""))
	queue("sto_third")
	scribe := cloud.Agent{Name: "scribe", Program: "quill", Model: "goose", Effort: "high", Fallback: "grumbler", State: cloud.Working, Checked: time.Now().Add(-125 * time.Minute)}
	w.source.hosts = []cloud.Host{
		{ID: 4, Machine: "ann-nuc", Signed: cloud.ByPerson, Principal: "ann", Prime: true, Serves: true, Seen: beaten, Agents: []cloud.Agent{scribe}, Offer: offers("2.3.32", "0123abcd", 6, 6, "")},
		{ID: 7, Machine: "ann-attic", Signed: cloud.ByKey, Principal: "ann", Serves: true, Seen: beaten, Agents: []cloud.Agent{scribe}, Offer: offers("2.3.32", "0123abcd", 2, 2, "")},
	}
	c, _ := w.chromium(home)
	base := originOf(c)
	for name, at := range map[string][2]string{
		"story": {home, "s-sto_ode"}, "waits": {home, "s-sto_ballad"}, "task": {listed + "?kind=task", "s-tsk_1"},
		"queue": {home + "needs", "queue-monday"}, "machine": {home + "machines", "machine-4"}, "agent": {home + "agents", "agent-scribe"},
	} {
		opened := opens(at[0], at[1])
		if name == "machine" {
			opened = opens(standing, at[1])
		}
		for state, path := range map[string]string{"closed": at[0], "open": opened} {
			for _, width := range []int{1440, 400} {
				for _, scheme := range []string{"light", "dark"} {
					w.chosen(c, base, path, scheme, width)
					c.Run(fmt.Sprintf(stilled, scheme), nil)
					w.looksAsKept(path, fmt.Sprintf("row-%s-%s-%d-%s.png", name, state, width, scheme), func(to string) { c.ShootOf("#of-"+at[1], to) })
				}
			}
		}
	}
}

func TestAnEpicLooksAsKeptClosedAndOpen(t *testing.T) {
	w := pressed(t)
	c, _ := w.chromium(epics)
	base := originOf(c)
	for state, path := range map[string]string{"closed": epics, "open": epics + "?open=epic-web"} {
		for _, width := range []int{1440, 400} {
			for _, scheme := range []string{"light", "dark"} {
				w.chosen(c, base, path, scheme, width)
				c.Run(fmt.Sprintf(stilled, scheme), nil)
				w.looksAsKept(path, fmt.Sprintf("row-epic-%s-%d-%s.png", state, width, scheme), func(to string) { c.ShootOf("#of-epic-web", to) })
			}
		}
	}
}

func TestThePerformancePageLooksAsKept(t *testing.T) {
	w := aided(t)
	w.leaf("sto_7", "leaf", "loft", 23, 0, 0, 1)
	w.leaf("sto_8", "leak", "loft", 23, 2, 2, 3)
	path := opens(performance, "repository-loft")
	c, _ := w.chromium(path)
	base := originOf(c)
	for _, width := range []int{1440, 400} {
		for _, scheme := range []string{"light", "dark"} {
			w.chosen(c, base, path, scheme, width)
			c.Run("scrollTo({top: 0, behavior: 'instant'})", nil)
			c.Run(fmt.Sprintf(stilled, scheme), nil)
			w.looksAsKept(path, fmt.Sprintf("performance-%d-%s.png", width, scheme), c.Shoot)
		}
	}
}
