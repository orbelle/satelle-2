package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func eventful(t *testing.T, stories int) []ledger.Event {
	t.Helper()
	kept, now := &heldLedger{ledgerOf(t, stories, 3)}, lifeFrom.Add(time.Minute)
	book, err := engine.Open(kept, "nut", func() time.Time {
		now = now.Add(time.Second)
		return now
	})
	must(t, err)
	satelle, first := engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}, func(a engine.Action) bool { return a.Item == named(0) }
	must(t, book.Finish(book.Begun(first)[0].Answer(engine.Passed, ""), satelle))
	for range 2 {
		due, err := book.Due()
		must(t, err)
		must(t, book.Do(due[slices.IndexFunc(due, first)], satelle, "nut"))
	}
	set, err := engine.Load("../pages/testdata/factory")
	must(t, err)
	set.People = map[string][]string{"ann": {"patron"}}
	set.Workflows["sweeping"] = engine.Workflow{Name: "sweeping", Start: "sweep", Steps: map[string]engine.Step{"sweep": {Command: "sweep", Pass: "swept"}, "swept": {End: true}}}
	set.Schedules = map[string]engine.Schedule{
		"audit": {Workflow: "sweeping", Every: engine.Duration(6 * time.Hour), On: engine.OnFactory, Repository: "attic"},
		"dust":  {Workflow: "sweeping", Every: engine.Duration(6 * time.Hour), On: engine.OnFactory, Repository: "attic"},
	}
	set.Criteria = &engine.Criteria{Match: `(?m)^- (V\d):`}
	critic := set.Gates["critic"]
	critic.Criteria = true
	set.Gates["critic"] = critic
	_, err = book.Apply(set, owner)
	must(t, err)
	must(t, book.Create(named(stories), engine.Created{Title: "An ode", Text: "- V1: It scans.", Revision: engine.Revision{ID: "ode"}}, owner))
	for judged := false; !judged; {
		due, err := book.Due()
		must(t, err)
		a := due[slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == named(stories) && a.Kind != engine.KindWait })]
		must(t, book.Do(a, satelle, "nut"))
		if a.Kind == engine.KindMove {
			continue
		}
		r := a.Answer(engine.Passed, "read")
		r.Session = "ses-" + a.Gate
		judged = len(a.Criteria) != 0
		for _, name := range a.Criteria {
			r.Criteria = append(r.Criteria, engine.Criterion{Name: name, Verdict: engine.Met, Shown: "each line"})
		}
		must(t, book.Finish(r, satelle))
	}
	must(t, book.HoldSchedule("dust", "The broom is broken.", engine.Actor{Name: "quill", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}))
	last := stories - 1
	must(t, book.Move(named(last), "binned", "", "It does not rhyme.", owner))
	for n, id := range []string{"one", "two"} {
		must(t, book.Revise(named(last-1-n), engine.Revision{ID: id, Base: "base", Change: "change", Paths: []string{"ode.txt"}, Files: []engine.FileChange{{To: "ode.txt", Patch: "+rain"}}}, owner))
	}
	must(t, book.Describe(named(last-2), "", []string{"mood:wet"}, owner))
	must(t, book.Strayed([]engine.Past{{Repository: "attic", Branch: "main", Commit: "c0", Author: "bob", At: now, Subject: "By hand"}, {Repository: "attic", Branch: "main", Commit: "c1", Author: "bob", At: now, Subject: "By foot"}}, satelle))
	must(t, book.Explain(kept.events[len(kept.events)-1].Sequence, "", "A trial of the bell.", owner))
	for _, wrong := range []string{"The broom is broken.", "The attic is dark."} {
		must(t, book.Troubled([]engine.Trouble{{Key: wrong, Kind: engine.KindLimit, Title: wrong}}, func(engine.Trouble) bool { return false }, satelle))
	}
	refused := func(operation, subject, evidence string) {
		now = now.Add(time.Second)
		kept.events = ledger.Append(kept.events, ledger.Event{At: now.Format(time.RFC3339Nano), Actor: "ann", ActorKind: ledger.KindPerson, Host: "nut", Operation: operation, Subject: subject, Evidence: evidence})
	}
	refused(engine.OpTagged, named(1), `{"Added": 5}`)
	refused(engine.OpApplied, "", "[]")
	refused(engine.OpTagged, named(2), `{"Added": ["mood:dry"]}`)
	return kept.events
}

func (s stage) stores(t *testing.T, who store.Machine, factory string, events []ledger.Event) {
	t.Helper()
	_, err := s.hub.Join(t.Context(), who, factory, events[0], "")
	must(t, err)
	for _, e := range events[1:] {
		_, err := s.hub.Add(t.Context(), who, factory, 0, []ledger.Event{e})
		must(t, err)
	}
}

type liveRow map[string]any

func allLive(t *testing.T, conn *pgx.Conn, factory int64) map[string][]liveRow {
	t.Helper()
	all := map[string][]liveRow{}
	for _, table := range column(t, conn, `SELECT relname::text FROM pg_class WHERE relnamespace = 'cloud'::regnamespace AND relkind = 'r' AND (relname = 'live' OR starts_with(relname, 'live_')) ORDER BY 1`) {
		rows, err := conn.Query(t.Context(), "SELECT jsonb_strip_nulls(to_jsonb(r)) FROM cloud."+table+" r WHERE factory = $1 ORDER BY to_jsonb(r)::text COLLATE \"C\"", factory)
		must(t, err)
		all[table], err = pgx.CollectRows(rows, pgx.RowTo[liveRow])
		must(t, err)
	}
	return all
}

func keyOf(row liveRow) string {
	return fmt.Sprint(row["kind"], " ", row["value"], " ", row["id"], " ", row["item"], " ", row["name"], " ", row["version"], " ", row["base"], " ", row["event"])
}

func same(t *testing.T, when string, got, want map[string][]liveRow, last uint64) {
	t.Helper()
	delete(want, "live_sections")
	apart := func(table string, rows []liveRow) (texts map[string]string, events map[string]float64) {
		texts, events = map[string]string{}, map[string]float64{}
		for _, row := range rows {
			row, at := maps.Clone(row), row["event"]
			for _, own := range []string{"filled", "filling", "written_by"} {
				delete(row, own)
			}
			if table == "live_items" || table == "live_schedules" {
				delete(row, "event")
				events[keyOf(row)] = at.(float64)
			}
			text, err := json.Marshal(row)
			must(t, err)
			texts[keyOf(row)] = string(text)
		}
		return texts, events
	}
	for table := range want {
		rows, events := apart(table, got[table])
		before, least := apart(table, want[table])
		for key, text := range before {
			if rows[key] != text {
				t.Errorf("%s the row %q of %s is\n%s\nand not\n%s", when, key, table, rows[key], text)
			}
		}
		for key := range rows {
			if _, there := before[key]; !there {
				t.Errorf("%s %s has the row %q, which the ledger does not give", when, table, key)
			}
		}
		for key, at := range events {
			if at < least[key] || at > float64(last) {
				t.Errorf("%s the row %q of %s is of event %v, and not of one from %v to %d", when, key, table, at, least[key], last)
			}
		}
	}
}

func damages(t *testing.T, conn *pgx.Conn, factory int64) {
	t.Helper()
	for _, statement := range []string{
		"UPDATE cloud.live SET state = '{}', places = places + 7, version = 'wrong', named = 1, stopped = NULL, fault = NULL WHERE factory = $1",
		"UPDATE cloud.live_items SET title = 'wrong', open = NOT open, state = '{}', closed = NULL, stopped = NULL WHERE factory = $1 AND place % 3 = 0",
		"UPDATE cloud.live_revisions SET base = 'wrong', paths = '{}' WHERE factory = $1 AND id = 'one'",
		"UPDATE cloud.live_schedules SET state = '{}' WHERE factory = $1 AND name = 'dust'",
		"UPDATE cloud.live_sets SET source = 'wrong', looks = '{}' WHERE factory = $1",
		`INSERT INTO cloud.live_items SELECT (jsonb_populate_record(i, '{"id": "sto_wrong", "place": 99999}')).* FROM cloud.live_items i WHERE factory = $1 LIMIT 1`,
		`INSERT INTO cloud.live_revisions SELECT (jsonb_populate_record(r, '{"item": "sto_wrong"}')).* FROM cloud.live_revisions r WHERE factory = $1 LIMIT 1`,
		`INSERT INTO cloud.live_events SELECT (jsonb_populate_record(e, '{"item": "sto_wrong"}')).* FROM cloud.live_events e WHERE factory = $1 LIMIT 1`,
		`INSERT INTO cloud.live_schedules SELECT (jsonb_populate_record(s, '{"name": "wrong"}')).* FROM cloud.live_schedules s WHERE factory = $1 LIMIT 1`,
		`INSERT INTO cloud.live_sets SELECT (jsonb_populate_record(s, '{"version": "wrong"}')).* FROM cloud.live_sets s WHERE factory = $1 LIMIT 1`,
	} {
		_, err := conn.Exec(t.Context(), statement, factory)
		must(t, err)
	}
	for table := range allLive(t, conn, factory) {
		if table != "live" && table != "live_sections" {
			_, err := conn.Exec(t.Context(), "DELETE FROM cloud."+table+" WHERE ctid = (SELECT min(ctid) FROM cloud."+table+" WHERE factory = $1)", factory)
			must(t, err)
		}
	}
}

func numberOf(t *testing.T, conn *pgx.Conn, name string) (id int64) {
	t.Helper()
	must(t, conn.QueryRow(t.Context(), "SELECT id FROM cloud.factories WHERE name = $1", name).Scan(&id))
	return id
}

func (s stage) replays(t *testing.T, factory int64, rest func()) error {
	t.Helper()
	run, err := s.server.Replay(t.Context(), factory)
	must(t, err)
	return run(t.Context(), rest)
}

func (s stage) replay(t *testing.T, factory int64) store.Replay {
	t.Helper()
	all, err := s.server.Replays(t.Context())
	must(t, err)
	return all[slices.IndexFunc(all, func(r store.Replay) bool { return r.Factory == factory })]
}

func leftOver(t *testing.T, conn *pgx.Conn) []string {
	t.Helper()
	return column(t, conn, "SELECT relname::text FROM pg_class WHERE relnamespace = 'cloud'::regnamespace AND relkind = 'r' AND starts_with(relname, 'remade')")
}

func TestAReplayGivesEachLiveTableAndColumnWhatTheLedgerGives(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	who := s.host(t, account)
	events := eventful(t, 520)
	s.stores(t, who, "trial", events)
	s.stores(t, who, "other", eventful(t, 5))
	conn := connect(t, s.Owner)
	trial, other := numberOf(t, conn, "trial"), numberOf(t, conn, "other")
	want := allLive(t, conn, trial)
	for table, rows := range want {
		if len(rows) == 0 {
			t.Errorf("no event of this test gives %s a row", table)
		}
		for _, name := range column(t, conn, "SELECT column_name::text FROM information_schema.columns WHERE table_schema = 'cloud' AND is_nullable = 'YES' AND column_name NOT IN ('filled', 'filling') AND table_name = '"+table+"'") {
			if !slices.ContainsFunc(rows, func(row liveRow) bool { return row[name] != nil }) {
				t.Errorf("no event of this test gives %s.%s a value", table, name)
			}
		}
	}
	const whole = "SELECT to_jsonb(l)::text || (SELECT string_agg(to_jsonb(i)::text, '' ORDER BY id) FROM cloud.live_items i WHERE i.factory = l.factory) FROM cloud.live l WHERE factory = "
	others, untouched := allLive(t, conn, other), column(t, conn, whole+fmt.Sprint(other))

	damages(t, conn, trial)
	must(t, s.replays(t, trial, func() {}))
	same(t, "after the replay", allLive(t, conn, trial), want, uint64(len(events)))
	if now := allLive(t, conn, other); fmt.Sprint(now) != fmt.Sprint(others) || !slices.Equal(column(t, conn, whole+fmt.Sprint(other)), untouched) {
		t.Errorf("the replay of one factory changed the rows of another to\n%v\nfrom\n%v", now, others)
	}
	if r := s.replay(t, trial); r.Ended == nil || r.Fault != "" || r.Reached != uint64(len(events)) || r.Last != r.Reached {
		t.Errorf("the replay that ended is said to be %+v", r)
	}
	if left := leftOver(t, conn); len(left) != 0 {
		t.Errorf("the replay left %q", left)
	}
	next := tags(t, events, 7, "red")
	_, err := s.hub.Add(t.Context(), who, "trial", 0, next[len(events):])
	must(t, err)
	if got := column(t, conn, fmt.Sprintf("SELECT array_to_string(tags, ' ') || ' ' || event FROM cloud.live_items WHERE factory = %d AND id = '%s'", trial, named(7))); !slices.Equal(got, []string{fmt.Sprintf("red %d", len(next))}) {
		t.Errorf("an event after the replay leaves its story as %q", got)
	}
}

func TestEventsThatComeWhileAReplayRunsAreStoredAndAreInItsRows(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	who := s.host(t, account)
	events := ledgerOf(t, 600, 0)
	s.holds(t, s.hub, who, events)
	conn := connect(t, s.Owner)
	factory := numberOf(t, conn, "trial")
	_, err := conn.Exec(t.Context(), "UPDATE cloud.live_items SET title = 'wrong'")
	must(t, err)
	var came []string
	must(t, s.replays(t, factory, func() {
		if len(came) == 3 {
			return
		}
		came = append(came, fmt.Sprintf("mood:%d", len(came)))
		more := tags(t, events, 0, came[len(came)-1])
		head, err := s.hub.Add(t.Context(), who, "trial", 0, more[len(events):])
		must(t, err)
		events = more
		if sequence, _, tags, _, _ := s.stands(t, conn); head.Sequence != uint64(len(events)) || sequence != int64(len(events)) || !slices.Equal(tags, came) {
			t.Errorf("while the replay runs event %d is stored as %d, and the rows are at %d with the tags %q", len(events), head.Sequence, sequence, tags)
		}
		if r := s.replay(t, factory); !r.Runs() || r.Reached == 0 || r.Last != uint64(len(events)) {
			t.Errorf("while it runs the replay is said to be %+v", r)
		}
	}))
	if sequence, last, tags, _, _ := s.stands(t, conn); len(came) == 0 || sequence != last || last != int64(len(events)) || !slices.Equal(tags, came) {
		t.Errorf("at the end the rows are at %d of %d, and the story has the tags %q of %q", sequence, last, tags, came)
	}
	if n := count(t, conn, "SELECT count(*) FROM cloud.live_items WHERE title = 'wrong'"); n != 0 {
		t.Errorf("%d rows are still wrong", n)
	}
}

func TestAReplayThatWasCutOffOrFailedLeavesTheRowsAndCanBeStartedAgain(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	events := ledgerOf(t, 600, 0)
	s.stores(t, s.host(t, account), "trial", events)
	conn := connect(t, s.Owner)
	factory := numberOf(t, conn, "trial")
	want := allLive(t, conn, factory)
	_, err := conn.Exec(t.Context(), "UPDATE cloud.live_items SET title = 'wrong'")
	must(t, err)
	damaged := allLive(t, conn, factory)
	fails := func(when string, err error, why string) {
		t.Helper()
		if r := s.replay(t, factory); err == nil || r.Ended == nil || r.Runs() || !strings.Contains(r.Fault, why) {
			t.Errorf("%s the replay says %v, and is said to be %+v", when, err, r)
		}
		if now := allLive(t, conn, factory); fmt.Sprint(now) != fmt.Sprint(damaged) {
			t.Errorf("%s the rows are not as they were", when)
		}
		if left := leftOver(t, conn); len(left) != 0 {
			t.Errorf("%s there is %q", when, left)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	run, err := s.server.Replay(t.Context(), factory)
	must(t, err)
	fails("after its program ended", run(ctx, cancel), "cut off")

	unread := func(sequence int, old, new, why string) {
		t.Helper()
		var text string
		must(t, conn.QueryRow(t.Context(), "SELECT event FROM cloud.events WHERE sequence = $1", sequence).Scan(&text))
		if !strings.Contains(text, old) {
			t.Fatalf("there is no %s in %s", old, text)
		}
		_, err := conn.Exec(t.Context(), "UPDATE cloud.events SET event = $1 WHERE sequence = $2", strings.Replace(text, old, new, 1), sequence)
		must(t, err)
		fails("after "+why, s.replays(t, factory, func() {}), why)
		_, err = conn.Exec(t.Context(), "UPDATE cloud.events SET event = $1 WHERE sequence = $2", text, sequence)
		must(t, err)
	}
	unread(550, "{", "[", "an event of the ledger cannot be read")
	last := len(events)
	unread(last, events[last-1].Hash, `\u0000`, fmt.Sprintf("event %d cannot be worked in", last))

	killed, err := s.server.Replay(t.Context(), factory)
	must(t, err)
	var refused cloud.Fault
	if _, err := s.server.Replay(t.Context(), factory); !errors.As(err, &refused) || refused.Status != http.StatusConflict {
		t.Errorf("a second replay beside one that runs is answered %v", err)
	}
	_, err = conn.Exec(t.Context(), "UPDATE cloud.replays SET told = told - interval '2 minutes'")
	must(t, err)
	if r := s.replay(t, factory); !r.CutOff || r.Runs() {
		t.Errorf("a replay whose program was killed is said to be %+v", r)
	}
	run, err = s.server.Replay(t.Context(), factory)
	must(t, err)
	must(t, killed(t.Context(), func() { t.Error("the replay that was taken over goes on") }))
	if r := s.replay(t, factory); !r.Runs() {
		t.Errorf("the replay that took over is said to be %+v", r)
	}
	must(t, run(t.Context(), func() {}))
	same(t, "after the replay that was started again", allLive(t, conn, factory), want, uint64(last))
	if _, err := s.server.Replay(t.Context(), factory+1); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("a replay of a factory that is not there is answered %v", err)
	}
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.live SET filled = NULL")
	if _, err := s.server.Replay(t.Context(), factory); !errors.As(err, &refused) || refused.Status != http.StatusConflict {
		t.Errorf("a replay before the first filling has ended is answered %v", err)
	}
}
