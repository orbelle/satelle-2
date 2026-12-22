package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

func limited(t *testing.T, keys ...string) *Set {
	t.Helper()
	return loaded(t, edited(t, "factory.toml", "[depends]", "[waiting]\n"+strings.Join(keys, "\n")+"\n\n[depends]"))
}

func (w *world) intake() Intake {
	w.t.Helper()
	applied, state := w.fold()
	i := applied.Intake(state, w.now())
	if i == nil {
		w.t.Fatal("there is no limit")
	}
	return *i
}

func (w *world) reason(id string) string {
	w.t.Helper()
	for _, e := range w.store.events {
		if e.Subject == id && e.Operation == OpCreated {
			var c Created
			w.must(json.Unmarshal([]byte(e.Evidence), &c))
			return c.Reason
		}
	}
	w.t.Fatalf("%s was not created", id)
	return ""
}

func TestWaitingLimitIsSetByTheFactoryAC1(t *testing.T) {
	t.Parallel()
	set := limited(t, "min = 2", "max = 9", `last = "14d"`, `window = "7d"`, `categories = ["bug"]`, `tags = ["urgent"]`)
	got := set.Waiting
	if got.Min != 2 || got.Max != 9 || got.Last.String() != "336h0m0s" || got.Window.String() != "168h0m0s" ||
		!slices.Equal(got.Categories, []string{"bug"}) || !slices.Equal(got.Tags, []string{"urgent"}) {
		t.Fatalf("%+v", got)
	}
	w := newWorld(t, set)
	w.create("sto_1", Created{})
	w.create("art_1", Created{Workflow: "article"})
	w.refused(w.book.Create("sto_3", Created{}, owner), "waiting at the first step: 2, limit: 2, finished in the last 168h0m0s: 0")
	if i := w.intake(); i.Waiting != 2 || i.Limit != 2 {
		t.Fatalf("%+v", i)
	}

	free := newWorld(t, loaded(t, factoryDir))
	for _, id := range strings.Fields("a b c d e f g h i j") {
		free.create(id, Created{})
	}
	if applied, state := free.fold(); applied.Intake(state, free.now()) != nil {
		t.Fatal("a factory without the table has a limit")
	}
}

func TestWaitingLimitThatCannotWorkIsRefusedAC1(t *testing.T) {
	for _, keys := range [][]string{
		{"max = 9", `last = "1d"`, `window = "1d"`},
		{"min = 3", "max = 2", `last = "1d"`, `window = "1d"`},
		{"min = 1", "max = 2", `window = "1d"`},
		{"min = 1", "max = 2", `last = "1d"`},
	} {
		if _, err := Check(limited(t, keys...)); err == nil || !strings.HasPrefix(err.Error(), "waiting: ") {
			t.Errorf("%v: %v", keys, err)
		}
	}
	table := "[waiting]\nmin = 1\nmax = 2\nlast = \"1d\"\nwindow = \"1d\"\n"
	dir := edited(t, "factory.toml", "[depends]", table+"\n[depends]")
	if err := os.WriteFile(filepath.Join(dir, "more.toml"), []byte(table), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "table waiting is already written in factory.toml") {
		t.Fatal(err)
	}
}

func TestWaitingRateIsWhatCameToAPassingEndInTheWindowAC2(t *testing.T) {
	t.Parallel()
	w := newWorld(t, limited(t, "min = 1", "max = 9", `last = "4d"`, `window = "2d"`))
	w.create("sto_1", Created{})
	w.until("sto_1", "done")
	w.create("sto_2", Created{})
	w.until("sto_2", "done")
	w.create("sto_3", Created{})
	w.must(w.book.Move("sto_3", "cancelled", "", "not wanted", owner))
	w.until("sto_3", "cancelled")
	if _, state := w.fold(); !state.Items["tsk_00000001"].Ended {
		t.Fatal("the release has not ended")
	}
	if i := w.intake(); i.Finished != 2 || i.Limit != 4 || i.Waiting != 0 {
		t.Fatalf("%+v", i)
	}
	w.pass(48 * time.Hour)
	if i := w.intake(); i.Finished != 0 || i.Limit != 1 {
		t.Fatalf("after the window %+v", i)
	}
}

func TestWaitingLimitIsTheRateTimesTheLengthOfTimeAC2(t *testing.T) {
	day := Duration(24 * time.Hour)
	for _, c := range []struct {
		last           Duration
		finished, want int
	}{
		{14 * day, 0, 2},
		{14 * day, 1, 2},
		{14 * day, 3, 6},
		{10 * day, 3, 4},
		{14 * day, 6, 10},
		{100_000 * day, 1_000_000, 10},
	} {
		if got := (Waiting{Min: 2, Max: 10, Last: c.last, Window: 7 * day}).limit(c.finished); got != c.want {
			t.Errorf("%+v gives %d", c, got)
		}
	}
}

func TestWaitingRefusalSaysWhenToTryAgainAC3(t *testing.T) {
	week := Duration(7 * 24 * time.Hour)
	for want, i := range map[string]Intake{
		"try again in about 112h0m0s, when 2 of them have gone on":                         {Waiting: 5, Limit: 4, Finished: 3, Window: week},
		"try again in about 24h1m0s, when 1 of them have gone on":                          {Waiting: 4, Limit: 4, Finished: 1, Window: Duration(24*time.Hour + time.Second)},
		"try again when 1 of them have gone on; nothing finished, so no time can be given": {Waiting: 4, Limit: 4, Window: week},
	} {
		if got := i.again(); got != want {
			t.Errorf("%+v says %q, want %q", i, got, want)
		}
	}
}

type overtaken struct {
	*memory
	by func()
}

func (o *overtaken) Append(events []ledger.Event) error {
	if by := o.by; by != nil {
		o.by = nil
		by()
	}
	return o.memory.Append(events)
}

func TestWaitingLastPlaceIsNotTakenByTwoHostsAC3(t *testing.T) {
	t.Parallel()
	w := newWorld(t, limited(t, "min = 1", "max = 1", `last = "1d"`, `window = "1d"`))
	book, err := Open(&overtaken{w.store, func() { w.create("sto_1", Created{}) }}, "host-2", w.now)
	w.must(err)
	w.refused(book.Create("sto_2", Created{}, owner), "waiting at the first step: 1, limit: 1")
	if _, state := w.fold(); !slices.Equal(state.Order, []string{"sto_1"}) {
		t.Fatalf("%v", state.Order)
	}
}

func TestWaitingLimitLetsANamedCategoryOrTagInAndTheLedgerSaysSoAC4(t *testing.T) {
	t.Parallel()
	w := newWorld(t, limited(t, "min = 1", "max = 1", `last = "1d"`, `window = "1d"`, `categories = ["bug"]`, `tags = ["urgent"]`))
	w.create("sto_1", Created{Category: "bug", Tags: []string{"urgent"}})
	w.create("sto_2", Created{Category: "bug"})
	w.create("sto_3", Created{Category: "feature", Tags: []string{"small", "urgent"}, Reason: "it is asked for"})
	w.refused(w.book.Create("sto_4", Created{Category: "feature", Tags: []string{"small"}}, owner), "limit: 1")
	for id, want := range map[string]string{
		"sto_1": "",
		"sto_2": "let in above the limit, category = bug; waiting at the first step: 1, limit: 1, finished in the last 24h0m0s: 0",
		"sto_3": "it is asked for; let in above the limit, tag = urgent; waiting at the first step: 2, limit: 1, finished in the last 24h0m0s: 0",
	} {
		if got := w.reason(id); got != want {
			t.Errorf("%s: the ledger says %q, want %q", id, got, want)
		}
	}
}

func TestWaitingLimitNeverRefusesAStoryThatIsThereAC5(t *testing.T) {
	t.Parallel()
	w := newWorld(t, limited(t, "min = 9", "max = 9", `last = "1d"`, `window = "1d"`))
	w.exits("story-shape", 1, 1)
	w.create("sto_1", Created{})
	w.create("sto_2", Created{})
	w.create("art_1", Created{Workflow: "article"})
	w.until("art_1", "sign-off")
	_, err := w.book.Apply(limited(t, "min = 1", "max = 1", `last = "1d"`, `window = "1d"`), owner)
	w.must(err)
	if i := w.intake(); i.Waiting != 2 || i.Limit != 1 {
		t.Fatalf("%+v", i)
	}
	w.refused(w.book.Create("sto_3", Created{}, owner), "limit: 1")

	w.must(w.book.Finish(w.item("art_1").Open["editor#0"].Answer(Failed, "not yet"), owner))
	w.settle()
	if got := w.path("art_1"); !strings.HasPrefix(got, "draft pass sign-off fail draft") {
		t.Fatalf("it was not sent back: %s", got)
	}
	w.must(w.book.Move("sto_1", "blocked", "", "stop", owner))
	w.must(w.book.Move("sto_1", Prior, "", "go on", owner))
	w.must(w.book.Reword("sto_2", Created{Title: "two"}, owner))
	if one, two := w.item("sto_1"), w.item("sto_2"); one.Step != "backlog" || two.Step != "backlog" || two.Title != "two" {
		t.Fatalf("%+v\n%+v", one, two)
	}
	if i := w.intake(); i.Waiting != 2 {
		t.Fatalf("%+v", i)
	}
}

func TestAC7TrialsAreNotCountedAsWaitingOrFinished(t *testing.T) {
	t.Parallel()
	w := newWorld(t, allows(limited(t, "min = 1", "max = 9", `last = "4d"`, `window = "2d"`), "aaa", "backlog"))
	w.create("sto_1", Created{})
	w.try("sto_2", onTrial(t, "bbb"), Created{})
	if i := w.intake(); i.Waiting != 1 {
		t.Fatalf("%+v", i)
	}
	w.refused(w.book.Create("sto_3", Created{}, owner), "no new story is taken")
	w.must(w.book.Move("sto_1", "blocked", "", "stop", owner))
	w.settle()
	if it := w.item("sto_2"); !it.Ended || it.Trial.Result != Passed {
		t.Fatalf("%+v", it)
	}
	if i := w.intake(); i.Waiting != 0 || i.Finished != 0 {
		t.Fatalf("%+v", i)
	}
}
