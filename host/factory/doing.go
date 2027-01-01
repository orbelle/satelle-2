package factory

import (
	"bytes"
	"cmp"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	reading = "reads"
	editing = "edits"
	running = "runs"
	writing = "writes"

	quiet     = 5 * time.Minute
	ShownMost = 100
	PrintMost = 64 << 10
)

var terminalCodes = regexp.MustCompile(`\x1b(?:\][^\x07\x1b]*(?:\x07|\x1b\\)|\[[0-?]*[ -/]*[@-~]|[ -/]*[0-Z\\^-~])`)

type Activity struct {
	Did   string    `json:",omitempty"`
	At    time.Time `json:",omitzero"`
	Heard time.Time
}

func (a *Activity) hears(did string) {
	a.Heard = time.Now()
	if did != "" {
		a.Did, a.At = did, a.Heard
	}
}

type Doing struct {
	Event uint64 `json:"event"`
	What  string `json:"what,omitempty"`
	Ago   int64  `json:"ago"`
	Heard int64  `json:"heard"`
}

func (f *Factory) shown(text string) string {
	if text == "" {
		return ""
	}
	text = Veil(text)
	text = regexp.MustCompile(regexp.QuoteMeta(f.Runtime())+`/(?:sessions/[^/\s]+/checkout|work/[^/\s]+)/`).ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, f.Root+"/", "")
	text = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, text)
	return firstOf(strings.Join(strings.Fields(text), " "), ShownMost)
}

func firstOf(text string, most int) string {
	all := []rune(text)
	return string(all[:min(len(all), most)])
}

func (f *Factory) printed(path string) (a Activity, err error) {
	file, err := os.Open(path)
	if err != nil {
		return a, err
	}
	defer file.Close()
	about, err := file.Stat()
	if err != nil {
		return a, err
	}
	from := max(0, about.Size()-PrintMost)
	text, err := io.ReadAll(io.NewSectionReader(file, from, PrintMost))
	if err != nil {
		return a, err
	}
	if from != 0 {
		text = text[bytes.IndexAny(text, "\r\n")+1:]
	}
	text = text[:bytes.LastIndexAny(text, "\r\n")+1]
	whole := Veil(terminalCodes.ReplaceAllString(string(text), ""))
	a = Activity{At: about.ModTime(), Heard: about.ModTime()}
	for _, line := range slices.Backward(strings.FieldsFunc(whole, func(r rune) bool { return r == '\r' || r == '\n' })) {
		if a.Did = f.shown(line); a.Did != "" {
			break
		}
	}
	return a, nil
}

func (f *Factory) Doing(now time.Time) (all []Doing) {
	type run struct {
		item  string
		event uint64
		child *Child
	}
	var runs []run
	each := map[string]int{}
	f.Share.Mu.Lock()
	for _, h := range f.Share.Hands {
		if h.Phase == AtProcess && h.Child != nil && h.Action.Kind != engine.KindCheck {
			runs = append(runs, run{h.Action.Item, cmp.Or(h.Action.Event(), h.Lease.Event), h.Child})
			each[h.Action.Item]++
		}
	}
	f.Share.Mu.Unlock()
	since := func(at time.Time) int64 { return max(0, now.Sub(at).Milliseconds()) }
	for _, r := range runs {
		r.child.saying.Lock()
		did := r.child.Doing
		r.child.saying.Unlock()
		if r.child.Session == "" {
			var err error
			if did, err = f.printed(filepath.Join(r.child.Scratch, "out")); err != nil {
				continue
			}
		}
		d := Doing{Event: r.event, What: firstOf(did.Did, ShownMost/each[r.item]), Heard: since(did.Heard)}
		if d.What != "" {
			d.Ago = since(did.At)
		}
		all = append(all, d)
	}
	return all
}
