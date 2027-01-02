package hosttest

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

func itemsOf(f *host.Factory) (items []engine.Item) {
	f.EachItem(func(it engine.Item) error {
		items = append(items, it)
		return nil
	})
	return items
}

func (w *Trial) Items() []engine.Item { return itemsOf(w.Factory) }

func (w *Trial) SaysAll(f *host.Factory) map[string]any {
	w.T.Helper()
	s, err := f.Status(w.T.Context())
	Must(w.T, err)
	s.Machine = nil
	text, err := json.Marshal(s)
	Must(w.T, err)
	told := map[string]any{"status": string(text)}
	for _, it := range itemsOf(f) {
		whole, err := f.Item(it.ID)
		Must(w.T, err)
		log, err := f.Log(it.ID)
		Must(w.T, err)
		told[it.ID], told["the log of "+it.ID] = whole, log
	}
	question := Asked(w.T, nil, `"stories":{},"actions":{},"messages":{},"releases":{},"runs":{},"machines":{},"events":{}`)
	last, err := f.Store.Last()
	Must(w.T, err)
	q := &factory.Inquiry{F: f.Base(), Store: &factory.Bounded{Store: f.Store, To: last}, Book: f.Book, Rights: factory.Rights{F: f.Base()}, At: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	Must(w.T, errors.Join(q.Meets(), q.Sees()))
	var answer bytes.Buffer
	Must(w.T, question.Tell().Whole(&q.Facts, false, &answer))
	var line ToldLine
	Must(w.T, json.Unmarshal(answer.Bytes(), &line))
	if len(line.Parts["stories"].Rows) == 0 || len(line.Parts["actions"].Rows) == 0 || len(line.Parts["runs"].Rows) == 0 {
		w.T.Fatalf("the question gets too little to compare: %+v", line.Parts)
	}
	told["the question"] = answer.String()
	return told
}

func (w *Trial) GoesLikeTheLedger(f *host.Factory) {
	w.T.Helper()
	all, err := host.Open(w.Root)
	Must(w.T, err)
	defer all.Close()
	says := func(f *host.Factory) map[string]any {
		said := w.SaysAll(f)
		f.Book.View(func(_ engine.Applied, state engine.State) { said["what landed"] = state.Landings("child") })
		sides, err := f.SetAsides()
		Must(w.T, err)
		noted, err := f.ToldNow()
		Must(w.T, err)
		said["what was set aside"], said["what was noted of agents"] = sides, noted
		return said
	}
	got, want := says(f), says(all)
	if len(want["what landed"].(engine.Landings).Landed) == 0 || len(want["what was set aside"].(query.Asides).Missed) == 0 || len(want["what was noted of agents"].(factory.Told).Of) == 0 {
		w.T.Fatalf("the ledger holds too little to compare: %v", want)
	}
	for what := range want {
		if !reflect.DeepEqual(got[what], want[what]) {
			w.T.Errorf("%s is\n%+v\nand by the whole ledger\n%+v", what, got[what], want[what])
		}
	}
}

func (w *Trial) ReadsLikeTheLedger(form string) *host.Factory {
	w.T.Helper()
	all, err := host.Open(w.Root)
	Must(w.T, err)
	defer all.Close()
	f, err := host.Read(w.Root, &factory.Opener{Command: "story ls", Form: form})
	Must(w.T, err)
	got, want := w.SaysAll(f), w.SaysAll(all)
	if len(want) < 5 {
		w.T.Fatalf("the ledger holds too little to compare: %v", want)
	}
	for what := range want {
		if !reflect.DeepEqual(got[what], want[what]) {
			w.T.Errorf("%s is\n%+v\nand by the whole ledger\n%+v", what, got[what], want[what])
		}
	}
	Must(w.T, f.Close())
	return f
}

func (w *Trial) KeptAt() (factory.StateHead, error) {
	s, err := factory.OpenShelf(w.Runtime(factory.StateFile))
	if err != nil {
		return factory.StateHead{}, err
	}
	defer s.Close()
	return s.StateHead, nil
}

type Damage struct {
	When string
	Does func()
	Why  string
}

func (w *Trial) Damages() []Damage {
	t, path := w.T, w.Runtime(factory.StateFile)
	changes := func(text string) func() {
		return func() {
			s, err := factory.OpenStoreAs(path, "rw")
			Must(t, err)
			defer s.Close()
			_, err = s.DB.Exec(text)
			Must(t, err)
		}
	}
	replaces := func(drop int, notes ...string) func() {
		return func() {
			mine, err := w.Store.Read(0)
			Must(t, err)
			common := mine[:len(mine)-drop]
			theirs := slices.Clone(common)
			for _, note := range notes {
				theirs = ledger.Append(theirs, ledger.Event{At: mine[0].At, Actor: "another", ActorKind: ledger.KindSatelle, Operation: "host.checked", Evidence: `{"Reason":"` + note + `"}`})
			}
			Must(t, w.Store.TakeOver(uint64(len(mine)), uint64(len(common)), theirs[len(common):]))
		}
	}
	const unread = "state.db cannot be opened or read: "
	return []Damage{
		{"nothing is kept", func() {}, `there is no state.db`},
		{"another program kept it", changes("UPDATE head SET form = 'another'"), `state.db is of another form: it has "another", and this program has "mine"`},
		{"an item is cut", changes("UPDATE bodies SET whole = substr(whole, 1, 20)"), unread},
		{"a row is cut", changes("UPDATE items SET row = substr(row, 1, 20)"), unread},
		{"the rest is cut", changes("UPDATE head SET rest = substr(rest, 1, 20)"), unread},
		{"what was set aside is cut", changes("UPDATE head SET aside = substr(aside, 1, 5)"), unread},
		{"a table is gone", changes("DROP TABLE sets"), unread},
		{"the acts are gone", changes("DROP TABLE acts"), unread},
		{"it is no database", func() { Write(t, path, "this is no database, and it is long enough to look at") }, unread},
		{"its events were replaced", replaces(1, "one", "two"), `state.db does not fit the ledger: it is of entry `},
		{"it is ahead of the ledger", replaces(2, "three"), `state.db does not fit the ledger: it is of entry `},
	}
}

func (w *Trial) Remade() (lines []string) {
	w.T.Helper()
	w.TellRemade(func(line string) { lines = append(lines, line) }, func(fault string) { w.T.Error(fault) })
	return lines
}

func (w *Trial) SaysOnceWhy(when, command, why string) string {
	w.T.Helper()
	lines := w.Remade()
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "the state was made again for satelle "+command+" at ") || !strings.Contains(lines[0], "Z: "+why) {
		w.T.Fatalf("when %s, the log gets %q, and not one line with %q", when, lines, why)
	}
	return lines[0]
}

func (w *Trial) ManyEventsCome() uint64 {
	w.T.Helper()
	events, err := w.Store.Read(0)
	Must(w.T, err)
	n := len(events)
	for range factory.StateAfter {
		events = ledger.Append(events, ledger.Event{At: events[0].At, Actor: "satelle", ActorKind: ledger.KindSatelle, Operation: "host.checked", Evidence: "{}"})
	}
	Must(w.T, w.Store.Append(events[n:]))
	return uint64(len(events))
}
