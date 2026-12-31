package host

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	reading = "reads"
	editing = "edits"
	running = "runs"
	writing = "writes"

	quiet     = 5 * time.Minute
	shownMost = 100
	printMost = 64 << 10
	doingFile = "doing.json"
)

var terminalCodes = regexp.MustCompile(`\x1b(?:\][^\x07\x1b]*(?:\x07|\x1b\\)|\[[0-?]*[ -/]*[@-~]|[ -/]*[0-Z\\^-~])`)

type activity struct {
	Did   string    `json:",omitempty"`
	At    time.Time `json:",omitzero"`
	Heard time.Time
}

func (a *activity) hears(did string) {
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

type Did struct {
	What      string
	At, Heard time.Time
}

type doingNow struct {
	At   time.Time
	Does []Doing
}

func (f *Factory) shown(text string) string {
	if text == "" {
		return ""
	}
	text = veil(text)
	text = regexp.MustCompile(regexp.QuoteMeta(f.runtime())+`/(?:sessions/[^/\s]+/checkout|work/[^/\s]+)/`).ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, f.Root+"/", "")
	text = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, text)
	return firstOf(strings.Join(strings.Fields(text), " "), shownMost)
}

func firstOf(text string, most int) string {
	all := []rune(text)
	return string(all[:min(len(all), most)])
}

func (f *Factory) printed(path string, hide func(string) string) (a activity, err error) {
	file, err := os.Open(path)
	if err != nil {
		return a, err
	}
	defer file.Close()
	about, err := file.Stat()
	if err != nil {
		return a, err
	}
	from := max(0, about.Size()-printMost)
	text, err := io.ReadAll(io.NewSectionReader(file, from, printMost))
	if err != nil {
		return a, err
	}
	if from != 0 {
		text = text[bytes.IndexAny(text, "\r\n")+1:]
	}
	text = text[:bytes.LastIndexAny(text, "\r\n")+1]
	whole := hide(terminalCodes.ReplaceAllString(string(text), ""))
	a = activity{At: about.ModTime(), Heard: about.ModTime()}
	for _, line := range slices.Backward(strings.FieldsFunc(whole, func(r rune) bool { return r == '\r' || r == '\n' })) {
		if a.Did = f.shown(line); a.Did != "" {
			break
		}
	}
	return a, nil
}

func (f *Factory) doing(now time.Time) (all []Doing) {
	type run struct {
		item  string
		event uint64
		child *child
	}
	var runs []run
	each := map[string]int{}
	f.share.mu.Lock()
	for _, h := range f.share.hands {
		if h.phase == atProcess && h.child != nil && h.action.Kind != engine.KindCheck {
			runs = append(runs, run{h.action.Item, cmp.Or(h.action.Event(), h.lease.Event), h.child})
			each[h.action.Item]++
		}
	}
	f.share.mu.Unlock()
	since := func(at time.Time) int64 { return max(0, now.Sub(at).Milliseconds()) }
	for _, r := range runs {
		r.child.saying.Lock()
		did := r.child.doing
		r.child.saying.Unlock()
		if r.child.session == "" {
			var err error
			if did, err = f.printed(filepath.Join(r.child.scratch, "out"), hidesIn(r.child.signIn)); err != nil {
				continue
			}
		}
		d := Doing{Event: r.event, What: firstOf(did.Did, shownMost/each[r.item]), Heard: since(did.Heard)}
		if d.What != "" {
			d.Ago = since(did.At)
		}
		all = append(all, d)
	}
	return all
}

func (f *Factory) noteDoing() error {
	now := time.Now()
	does := f.doing(now)
	if len(does) == 0 {
		if err := os.Remove(f.runtime(doingFile)); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	text, err := json.Marshal(doingNow{now, does})
	if err != nil {
		return err
	}
	part := f.runtime("doing.part")
	return errors.Join(writeFile(part, string(text)), os.Rename(part, f.runtime(doingFile)))
}

func (f *Factory) did(h cloud.Host, here bool) map[uint64]Did {
	now := doingNow{At: h.Seen}
	if here {
		data, _ := os.ReadFile(f.runtime(doingFile))
		json.Unmarshal(data, &now)
	} else {
		var said offer
		json.Unmarshal(h.Offer, &said)
		now.Does = said.Does
	}
	all := map[uint64]Did{}
	for _, d := range now.Does {
		before := func(ago int64) time.Time { return now.At.Add(-time.Duration(ago) * time.Millisecond) }
		all[d.Event] = Did{d.What, before(d.Ago), before(d.Heard)}
	}
	return all
}

func (f *Factory) sees(l Live, h cloud.Host, here bool) {
	all := f.did(h, here)
	for _, v := range l.Views {
		for _, e := range v.Entries {
			for _, w := range e.Runs {
				if d, ok := all[w.Event]; ok && f.worksAt(w.Worker) == h.ID {
					l.Does[w.Event] = d
				}
			}
		}
	}
}
