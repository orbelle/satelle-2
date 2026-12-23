package pages_test

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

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

func TestAC16NowAndTheWaitingStoriesLookAsKept(t *testing.T) {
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
	c.Run("localStorage.setItem('satelle-refresh', 'off')", nil)
	keep := os.Getenv("SATELLE_TEST_PICTURES") != ""
	for name, path := range map[string]string{"now": home, "waiting": home + "start/idea"} {
		for _, width := range []int{1440, 400} {
			for _, scheme := range []string{"light", "dark"} {
				c.Look(width, 900, scheme, "reduce")
				c.Open(base + path)
				c.Wait("location.pathname === '" + path + "' && document.querySelector('#refresh button:not([hidden])')")
				c.Run(`(() => {
					const root = document.documentElement;
					root.setAttribute('data-theme', '`+scheme+`');
					root.style.setProperty('--mono', '"Space Grotesk"');
					document.querySelector('#refresh input').checked = true;
					for (const e of document.querySelectorAll('time')) { e.removeAttribute('data-ago'); e.textContent = '5m'; }
					for (const e of document.querySelectorAll('[data-theme-toggle]')) e.style.visibility = 'hidden';
					return document.fonts.ready.then(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(() => done(true)))));
				})()`, nil)
				file := fmt.Sprintf("%s-%d-%s.png", name, width, scheme)
				kept := filepath.Join("testdata", "pictures", file)
				if keep {
					w.must(os.MkdirAll(filepath.Dir(kept), 0o755))
					c.Shoot(kept)
					continue
				}
				made := filepath.Join(t.TempDir(), file)
				c.Shoot(made)
				if why := differs(pictured(t, made), pictured(t, kept)); why != "" {
					dir, err := os.MkdirTemp("", "satelle-pictures")
					w.must(err)
					shown := filepath.Join(dir, file)
					c.Shoot(shown)
					t.Errorf("AC16: %s does not look as %s: %s; it looks as %s", path, kept, why, shown)
				}
			}
		}
	}
}
