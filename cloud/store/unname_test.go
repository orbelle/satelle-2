package store_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func filesOf(n int) (paths []string) {
	for i := range n {
		paths = append(paths, fmt.Sprintf("copies/attic/verses/ode-%04d.txt", i))
	}
	return paths
}

func finishedSteps(t *testing.T, files int) []ledger.Event {
	t.Helper()
	const steps = 6
	all := map[string]engine.Step{"kept": {Park: true}}
	for i := range steps {
		all[fmt.Sprint("verse", i)] = engine.Step{Command: "hum", Pass: fmt.Sprint("verse", i+1), Fail: "kept"}
	}
	all[fmt.Sprint("verse", steps)] = engine.Step{Person: "patron", Pass: "sung"}
	all["sung"] = engine.Step{End: true}
	picky := engine.Workflow{Name: "picky", Start: "read", Steps: map[string]engine.Step{"read": {Command: "hum", Pass: "sung", Fail: "read", When: engine.When{Paths: []string{"copies/**"}}}, "sung": {End: true}}}
	set := &engine.Set{Workflows: map[string]engine.Workflow{"song": {Name: "song", Start: "verse0", Steps: all}, "picky": picky},
		Rules: engine.Rules{Default: "song"}, People: map[string][]string{"ann": {"patron"}}}
	kept := &heldLedger{}
	book, err := engine.Open(kept, "nut", func() time.Time { return lifeFrom })
	must(t, err)
	_, err = book.Apply(set, owner)
	must(t, err)
	must(t, book.Create(named(0), engine.Created{Title: "A song", Text: "Six verses.", Revision: engine.Revision{ID: "r"}}, owner))
	satelle := engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}
	for i := range steps {
		for _, kind := range []engine.Kind{engine.KindCommand, engine.KindMove} {
			due, err := book.Due()
			must(t, err)
			at := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == named(0) && a.Kind == kind })
			if at < 0 {
				t.Fatalf("no %s is due after %d steps: %+v", kind, i, due)
			}
			must(t, book.Do(due[at], satelle, "nut"))
			if kind == engine.KindCommand {
				r := due[at].Answer(engine.Passed, "")
				r.After = &engine.Revision{ID: fmt.Sprint("r", i)}
				must(t, book.Finish(r, satelle))
			}
		}
	}
	must(t, book.Create(named(1), engine.Created{Title: "A reading", Workflow: "picky"}, owner))
	paths := filesOf(files)
	patches := slices.Repeat([]engine.FileChange{{To: "0123456789abcdef0123456789abcdef01234567", Patch: "fedcba9876543210"}}, files)
	var events []ledger.Event
	for _, e := range kept.events {
		if e.Operation == engine.OpFinished {
			var r engine.Result
			must(t, json.Unmarshal([]byte(e.Evidence), &r))
			r.After.Paths, r.After.Files = paths, patches
			text, err := json.Marshal(r)
			must(t, err)
			e.Evidence = string(text)
		}
		events = ledger.Append(events, e)
	}
	return events
}

func TestAnItemWithoutARepositoryStaysSmallAfterSixStepsOf1700Files(t *testing.T) {
	t.Parallel()
	const most = 100_000
	s := open(t)
	account, _ := s.ann(t)
	events := finishedSteps(t, 1700)
	s.holds(t, s.hub, s.host(t, account), events)
	conn := connect(t, s.Owner)
	id := named(0)
	if step := column(t, conn, "SELECT stands FROM cloud.live_items WHERE stopped IS NULL AND id = '"+id+"'"); !slices.Equal(step, []string{"verse6"}) {
		t.Fatalf("the item is at %q", step)
	}
	rows := count(t, conn, "SELECT (SELECT octet_length(i::text) FROM cloud.live_items i WHERE i.id = '"+id+"') + (SELECT coalesce(sum(octet_length(r::text)), 0) FROM cloud.live_revisions r WHERE r.item = '"+id+"')")
	if rows >= most {
		t.Errorf("its live rows take %d bytes", rows)
	}
	book, err := engine.Open(&heldLedger{events}, "nut", func() time.Time { return lifeFrom })
	must(t, err)
	all, err := book.Keep()
	must(t, err)
	at := slices.IndexFunc(all.Items, func(it engine.KeptItem) bool { return it.ID == id })
	if size := len(all.Items[at].Whole); size == 0 || size >= most {
		t.Errorf("its state takes %d bytes", size)
	}
}

func TestTheRowsOfAnItemWithoutARepositoryLoseTheNamesOfFilesOfTheReleaseBefore(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	who := s.host(t, account)
	events := finishedSteps(t, 1)
	s.holds(t, s.hub, who, events)
	conn := connect(t, s.Owner)
	_, err := conn.Exec(t.Context(), "INSERT INTO cloud.live_revisions (factory, item, event, id, base, change, paths) SELECT factory, id, 1, 'rev', '', '', $1 FROM cloud.live_items", filesOf(1700))
	must(t, err)
	cloudtest.Exec(t, s.Owner, `UPDATE cloud.live_items SET state = state || '{"Revision": "1:rev"}'`)
	names := func(when string) {
		t.Helper()
		for n, want := range []int64{0, 1700} {
			if got := count(t, conn, "SELECT coalesce(sum(cardinality(paths)), 0) FROM cloud.live_revisions WHERE item = '"+named(n)+"'"); got != want {
				t.Errorf("%s the rows of story %d name %d files and not %d", when, n, got, want)
			}
		}
	}
	must(t, s.server.Unname(t.Context()))
	names("at once")
	more := tags(t, tags(t, events, 0, "red"), 1, "red")
	_, err = s.hub.Add(t.Context(), who, "trial", 0, more[len(events):])
	must(t, err)
	names("after one more event")
	if got := column(t, conn, "SELECT id || ' ' || array_to_string(tags, ',') || ' ' || coalesce(fault, 'goes on') FROM cloud.live_items ORDER BY id"); !slices.Equal(got, []string{named(0) + " red goes on", named(1) + " red goes on"}) {
		t.Errorf("after one more event of each story their rows are %q", got)
	}
}
