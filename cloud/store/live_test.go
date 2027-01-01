package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

type heldLedger struct{ events []ledger.Event }

func (w *heldLedger) Read(after uint64) ([]ledger.Event, error) {
	return w.events[min(after, uint64(len(w.events))):], nil
}

func (w *heldLedger) Append(events []ledger.Event) error {
	w.events = append(w.events, events...)
	return nil
}

var (
	owner    = engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{"patron"}}
	lifeFrom = time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
)

func aLife(t *testing.T) (applied ledger.Event, waits, works []ledger.Event) {
	t.Helper()
	kept, now := &heldLedger{}, lifeFrom
	book, err := engine.Open(kept, "nut", func() time.Time { return now })
	must(t, err)
	set, err := engine.Load("../pages/testdata/factory")
	must(t, err)
	set.People = map[string][]string{"ann": {"patron"}}
	_, err = book.Apply(set, owner)
	must(t, err)
	must(t, book.Create("sto_1", engine.Created{Title: "A sonnet", Text: "Fourteen lines.", Revision: engine.Revision{ID: "rev"}}, owner))
	born := len(kept.events)
	due, err := book.Due()
	must(t, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == "sto_1" && a.Kind == engine.KindCommand })
	if i < 0 {
		t.Fatalf("no command is due: %+v", due)
	}
	must(t, book.Do(due[i], engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}, "nut"))
	return kept.events[0], kept.events[1:born], kept.events[born:]
}

func ledgerOf(t *testing.T, stories, atWork int) (events []ledger.Event) {
	t.Helper()
	applied, waits, works := aLife(t)
	events = ledger.Append(nil, applied)
	add := func(n int, all []ledger.Event) {
		for _, e := range all {
			e.Subject = named(n)
			events = ledger.Append(events, e)
		}
	}
	for n := range stories {
		add(n, waits)
	}
	for n := range atWork {
		add(n, works)
	}
	return events
}

func named(n int) string { return fmt.Sprintf("sto_%08x", n) }

func tags(t *testing.T, events []ledger.Event, n int, tag string) []ledger.Event {
	t.Helper()
	data, err := json.Marshal(map[string][]string{"Added": {tag}})
	must(t, err)
	return ledger.Append(events, ledger.Event{At: lifeFrom.Add(time.Minute).Format(time.RFC3339Nano), Actor: "ann", ActorKind: ledger.KindPerson, Host: "nut", Operation: engine.OpTagged, Subject: named(n), Evidence: string(data)})
}

func (s stage) holds(t *testing.T, hub *store.Hub, who store.Machine, events []ledger.Event) {
	t.Helper()
	_, err := hub.Join(t.Context(), who, "trial", events[0], "")
	must(t, err)
	for some := range slices.Chunk(events[1:], 500) {
		_, err := hub.Add(t.Context(), who, "trial", 0, some)
		must(t, err)
	}
}

func (s stage) stands(t *testing.T, conn *pgx.Conn) (sequence, last int64, tags []string, stopped *int64, fault *string) {
	t.Helper()
	must(t, conn.QueryRow(t.Context(), "SELECT l.sequence, (SELECT max(sequence) FROM cloud.events), i.tags, i.stopped, i.fault FROM cloud.live l JOIN cloud.live_items i USING (factory) WHERE i.id = $1", named(0)).Scan(&sequence, &last, &tags, &stopped, &fault))
	return sequence, last, tags, stopped, fault
}

func TestAnEventAndItsLiveRowsAreStoredTogetherOrNotAtAll(t *testing.T) {
	t.Parallel()
	for _, login := range []string{"satelle-hub", "satelle-server"} {
		t.Run(login, func(t *testing.T) {
			t.Parallel()
			s := open(t)
			hub := s.hub
			if login == "satelle-server" {
				var err error
				hub, err = store.OpenHub(t.Context(), s.Server, nil)
				must(t, err)
				t.Cleanup(hub.Close)
			}
			account, _ := s.ann(t)
			who := s.host(t, account)
			events := ledgerOf(t, 2, 1)
			s.holds(t, hub, who, events)
			conn, other := connect(t, s.Owner), connect(t, s.Owner)
			cloudtest.Exec(t, s.Owner, "INSERT INTO cloud.acts (factory, id, account, principal, subject, act) SELECT id, 'act_1', account, 'ann', 'x', '{}' FROM cloud.factories")
			next := tags(t, events, 0, "red")
			next[len(next)-1].Session = "act_1"
			next = ledger.Append(events, next[len(next)-1])
			lock, err := other.Begin(t.Context())
			must(t, err)
			_, err = lock.Exec(t.Context(), "SELECT FROM cloud.acts FOR UPDATE")
			must(t, err)
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() {
				_, err := hub.Add(ctx, who, "trial", 0, next[len(events):])
				done <- err
			}()
			for deadline := time.Now().Add(testutil.Patience); count(t, conn, "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%UPDATE cloud.acts%'") == 0; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the event is not held up after its rows were written")
				}
			}
			cancel()
			if err := <-done; err == nil {
				t.Fatal("the event was stored although its transaction ended before its commit")
			}
			must(t, lock.Rollback(t.Context()))
			if sequence, last, tags, _, _ := s.stands(t, conn); last != int64(len(events)) || sequence != last || len(tags) != 0 {
				t.Errorf("after a transaction that ended before its commit the ledger is at %d, its rows at %d, and the story has the tags %q", last, sequence, tags)
			}
			_, err = hub.Add(t.Context(), who, "trial", 0, next[len(events):])
			must(t, err)
			if sequence, last, tags, _, _ := s.stands(t, conn); last != int64(len(next)) || sequence != last || !slices.Equal(tags, []string{"red"}) {
				t.Errorf("after the commit the ledger is at %d, its rows at %d, and the story has the tags %q", last, sequence, tags)
			}
		})
	}
}

func countsLiveRows(t *testing.T, owner string) (take func() map[string]int64) {
	t.Helper()
	cloudtest.Exec(t, owner, "CREATE TABLE cloud.written (name text)",
		"CREATE FUNCTION cloud.writes() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER AS $$ BEGIN INSERT INTO cloud.written VALUES (TG_TABLE_NAME); RETURN NULL; END $$",
		`DO $$ DECLARE name text; BEGIN
			FOR name IN SELECT tablename FROM pg_tables WHERE schemaname = 'cloud' AND tablename LIKE 'live%' LOOP
				EXECUTE format('CREATE TRIGGER writes AFTER INSERT OR UPDATE OR DELETE ON cloud.%I FOR EACH ROW EXECUTE FUNCTION cloud.writes()', name);
			END LOOP;
		END $$`)
	conn := connect(t, owner)
	return func() map[string]int64 {
		t.Helper()
		rows, err := conn.Query(t.Context(), "WITH taken AS (DELETE FROM cloud.written RETURNING name) SELECT name, count(*) FROM taken GROUP BY name")
		must(t, err)
		all, name, n := map[string]int64{}, "", int64(0)
		_, err = pgx.ForEachRow(rows, []any{&name, &n}, func() error {
			all[name] = n
			return nil
		})
		must(t, err)
		return all
	}
}

func TestAnEventWritesOnlyTheLiveRowsItTouches(t *testing.T) {
	t.Parallel()
	var before string
	for _, stories := range []int{2000, 20000} {
		s := open(t)
		account, _ := s.ann(t)
		who := s.host(t, account)
		events := ledgerOf(t, stories, 50)
		s.holds(t, s.hub, who, events)
		conn := connect(t, s.Owner)
		if n := count(t, conn, "SELECT count(*) FROM cloud.live_items"); n != int64(stories) {
			t.Fatalf("%d of %d stories have a row", n, stories)
		}
		take := countsLiveRows(t, s.Owner)
		kept := &heldLedger{events}
		book, err := engine.Open(kept, "nut", func() time.Time { return lifeFrom.Add(time.Minute) })
		must(t, err)
		atWork, waiting := named(0), named(stories-1)
		must(t, book.Describe(atWork, "", []string{"mood:wet"}, owner))
		due, err := book.Due()
		must(t, err)
		i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == waiting && a.Kind == engine.KindCommand })
		if i < 0 {
			t.Fatalf("no command of %s is due", waiting)
		}
		satelle := engine.Actor{Name: "satelle", Kind: ledger.KindSatelle}
		must(t, book.Do(due[i], satelle, "nut"))
		must(t, book.Finish(due[i].Answer(engine.Passed, ""), satelle))
		question, err := book.Ask(waiting, engine.Call{Kind: engine.CallDecide, Title: "Which end?", Reason: "Both rhyme.", Options: []engine.Option{{Title: "The sad one", Follows: "It rains.", Recommended: true}, {Title: "The glad one", Follows: "It clears."}}}, engine.Actor{Name: "quill", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
		must(t, err)
		must(t, book.Reply(question, "1", "", owner))
		must(t, book.Move(waiting, "binned", "", "It does not rhyme.", owner))
		said, does := "", map[string]bool{}
		for _, e := range kept.events[len(events):] {
			_, err = s.hub.Add(t.Context(), who, "trial", 0, []ledger.Event{e})
			must(t, err)
			wrote := take()
			if wrote["live"] != 1 || wrote["live_items"] != 1 {
				t.Errorf("with %d stories %s wrote %v", stories, e.Operation, wrote)
			}
			said, does[e.Operation] = fmt.Sprintf("%s%s %v\n", said, e.Operation, wrote), true
		}
		for _, operation := range []string{engine.OpStarted, engine.OpFinished, engine.OpAsked, engine.OpReplied, engine.OpMoved} {
			if !does[operation] {
				t.Errorf("there was no %s among\n%s", operation, said)
			}
		}
		if before == "" {
			before = said
		} else if said != before {
			t.Errorf("with %d stories the events wrote %s, and with fewer %s", stories, said, before)
		}
	}
}

func TestTheEventsOfAFactoryAreNamedSoonThoughPostgresHasNotCountedThem(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	who := s.host(t, account)
	s.holds(t, s.hub, who, ledgerOf(t, 1, 0))
	cloudtest.Exec(t, s.Owner, "ALTER TABLE cloud.events SET (autovacuum_enabled = false)", "ALTER TABLE cloud.live_items SET (autovacuum_enabled = false)", "ALTER TABLE cloud.live_events SET (autovacuum_enabled = false)", "ANALYZE")
	const stories = 100
	var events []ledger.Event
	for _, e := range ledgerOf(t, stories, 0) {
		if e.Operation == engine.OpCreated {
			var c engine.Created
			must(t, json.Unmarshal([]byte(e.Evidence), &c))
			c.Text = strings.Repeat("<b>", 10000)
			data, err := json.Marshal(c)
			must(t, err)
			e.Evidence = string(data)
		}
		events = ledger.Append(events, e)
	}
	_, err := s.hub.Join(t.Context(), who, "grown", events[0], "")
	must(t, err)
	for some := range slices.Chunk(events[1:], 50) {
		_, err := s.hub.Add(t.Context(), who, "grown", 0, some)
		must(t, err)
	}
	conn := connect(t, s.Owner)
	const names = "SELECT count(*) FROM cloud.live_events v JOIN cloud.factories f ON f.id = v.factory WHERE f.name = 'grown'"
	before := count(t, conn, names)
	grown := count(t, conn, "SELECT id FROM cloud.factories WHERE name = 'grown'")
	cloudtest.Exec(t, s.Owner, fmt.Sprintf("DELETE FROM cloud.live_events WHERE factory = %d", grown), fmt.Sprintf("UPDATE cloud.live SET named = NULL WHERE factory = %d", grown))
	soon, cancel := context.WithTimeout(t.Context(), testutil.Patience)
	defer cancel()
	must(t, s.server.Fill(soon, store.Unfilled{Factory: grown, Filled: true}, func() {}))
	if n := count(t, conn, names); n != before || n < stories {
		t.Errorf("%d events are named, and %d were before", n, before)
	}
}

func TestAnEventThatCannotBeWorkedInStopsItsStoryAlone(t *testing.T) {
	t.Parallel()
	s := open(t)
	s.hub.As("one")
	account, _ := s.ann(t)
	who := s.host(t, account)
	events := ledgerOf(t, 3, 0)
	s.holds(t, s.hub, who, events)
	conn := connect(t, s.Owner)
	breaks := func(all []ledger.Event, operation, subject, evidence string) []ledger.Event {
		return ledger.Append(all, ledger.Event{At: lifeFrom.Add(time.Minute).Format(time.RFC3339Nano), Actor: "ann", ActorKind: ledger.KindPerson, Host: "nut", Operation: operation, Subject: subject, Evidence: evidence})
	}
	adds := func(more []ledger.Event) {
		t.Helper()
		head, err := s.hub.Add(t.Context(), who, "trial", 0, more[len(events):])
		must(t, err)
		if events = more; head.Sequence != uint64(len(events)) {
			t.Fatalf("the ledger is at %d and not at %d", head.Sequence, len(events))
		}
	}
	type row struct {
		tags    []string
		stopped uint64
		program string
	}
	of := func(n int) (r row) {
		t.Helper()
		must(t, conn.QueryRow(t.Context(), "SELECT tags, coalesce(stopped, 0), coalesce(program, '') FROM cloud.live_items WHERE id = $1", named(n)).Scan(&r.tags, &r.stopped, &r.program))
		return r
	}
	whole := func() (sequence, stopped uint64, fault string) {
		t.Helper()
		must(t, conn.QueryRow(t.Context(), "SELECT sequence, coalesce(stopped, 0), coalesce(fault, '') FROM cloud.live").Scan(&sequence, &stopped, &fault))
		return sequence, stopped, fault
	}
	is := func(when string, n int, tags []string, stopped uint64) {
		t.Helper()
		if r := of(n); !slices.Equal(r.tags, tags) || r.stopped != stopped || (r.program == "") != (stopped == 0) {
			t.Errorf("%s, story %d is %+v, and not with the tags %q and stopped at %d", when, n, r, tags, stopped)
		}
	}

	more := breaks(tags(t, events, 0, "red"), engine.OpTagged, named(0), `{"Added": 5}`)
	at := uint64(len(more))
	adds(tags(t, tags(t, more, 0, "blue"), 1, "green"))
	is("after an event that the rules refuse", 0, []string{"red"}, at)
	is("after an event of another story that the rules refuse", 1, []string{"green"}, 0)
	adds(tags(t, tags(t, events, 0, "grey"), 2, "pink"))
	is("after later events", 0, []string{"red"}, at)
	is("after later events", 2, []string{"pink"}, 0)
	if sequence, stopped, _ := whole(); sequence != uint64(len(events)) || stopped != 0 {
		t.Errorf("the rows are at %d of %d, and stopped at %d", sequence, len(events), stopped)
	}

	var long strings.Builder
	for long.Len() < 12000 {
		long.WriteString(store.Secret())
	}
	_, waits, _ := aLife(t)
	waits[0].Subject = "sto_" + long.String()
	tooLong := len(events) + 1
	adds(tags(t, ledger.Append(events, waits[0]), 2, "white"))
	is("after an event whose row Postgres refuses", 2, []string{"pink", "white"}, 0)
	if sequence, stopped, fault := whole(); sequence != uint64(len(events)) || stopped != uint64(tooLong) || !strings.Contains(fault, "index") {
		t.Errorf("after an event whose row Postgres refuses the rows are at %d of %d, and stopped at %d: %s", sequence, len(events), stopped, fault)
	}
	adds(tags(t, breaks(events, engine.OpApplied, "", "[]"), 2, "black"))
	is("after an event about no story", 2, []string{"pink", "white", "black"}, 0)

	born := waits[0]
	bornAt := uint64(len(events) + 1)
	adds(breaks(events, engine.OpCreated, named(9), "{"))
	_, err := conn.Exec(t.Context(), "UPDATE cloud.events SET event = $1 WHERE sequence = $2", func() string {
		mended := events[bornAt-1]
		mended.Evidence, mended.Station = born.Evidence, born.Station
		text, err := json.Marshal(mended)
		must(t, err)
		return string(text)
	}(), int64(bornAt))
	must(t, err)

	must(t, func() error {
		_, err := conn.Exec(t.Context(), "UPDATE cloud.events SET event = replace(event, '{\\\"Added\\\": 5}', '{\\\"Added\\\": [\\\"gold\\\"]}') WHERE sequence = $1", at)
		return err
	}())
	s.server.As("one")
	if all, err := s.server.Unfilled(t.Context()); err != nil || len(all) != 0 {
		t.Errorf("the same program would try again: %v %v", all, err)
	}
	s.server.As("two")
	all, err := s.server.Unfilled(t.Context())
	if err != nil || len(all) != 1 {
		t.Fatalf("another program does not try again: %v %v", all, err)
	}
	must(t, s.server.Fill(t.Context(), all[0], func() {}))
	is("after another program", 0, []string{"red", "gold", "blue", "grey"}, 0)
	is("after another program", 2, []string{"pink", "white", "black"}, 0)
	is("after another program", 9, nil, 0)
	if n := count(t, conn, "SELECT count(*) FROM cloud.live WHERE state::text LIKE '%"+named(9)+"%'"); n != 0 {
		t.Error("the story whose beginning was worked in later is still said to be stopped")
	}
	if _, stopped, _ := whole(); stopped != uint64(tooLong) {
		t.Errorf("what no program can work in is stopped at %d and not at %d", stopped, tooLong)
	}
	if all, err := s.server.Unfilled(t.Context()); err != nil || len(all) != 0 {
		t.Errorf("the other program would try once more: %v %v", all, err)
	}
	_, err = s.hub.Add(t.Context(), who, "trial", 0, tags(t, events, 2, "late")[len(events):])
	must(t, err)
	is("after an event that the first program stored", 2, []string{"pink", "white", "black", "late"}, 0)
	if all, err := s.server.Unfilled(t.Context()); err != nil || len(all) != 0 {
		t.Errorf("the other program would try again after each event that the first one stores: %v %v", all, err)
	}
}

func TestAStoppedStoryIsTriedAgainAlthoughANewerProgramWroteItsRowBefore(t *testing.T) {
	t.Parallel()
	s := open(t)
	s.hub.As("one")
	account, _ := s.ann(t)
	who := s.host(t, account)
	events := ledgerOf(t, 2, 0)
	s.holds(t, s.hub, who, events)
	conn := connect(t, s.Owner)
	adds := func(e ledger.Event) {
		t.Helper()
		events = ledger.Append(events, e)
		_, err := s.hub.Add(t.Context(), who, "trial", 0, events[len(events)-1:])
		must(t, err)
	}
	row := func() []string {
		t.Helper()
		return column(t, conn, "SELECT stopped || ' ' || program || ' ' || (event = (SELECT max(sequence) FROM cloud.events)) FROM cloud.live_items WHERE id = '"+named(0)+"'")
	}
	born := events[1]
	bad := born
	bad.Operation, bad.Evidence = engine.OpTagged, `{"Added": 5}`
	adds(bad)
	at := len(events)
	s.hub.As("two")
	born.Subject, born.Evidence = named(7), strings.Replace(born.Evidence, "{", `{"From":"`+named(0)+`",`, 1)
	adds(born)
	if got, want := row(), []string{fmt.Sprint(at, " one true")}; !slices.Equal(got, want) {
		t.Errorf("after an event of another story that changes it the stopped story is %q and not %q", got, want)
	}
	s.server.As("two")
	all, err := s.server.Unfilled(t.Context())
	if err != nil || len(all) != 1 {
		t.Fatalf("the newer program does not try again: %v %v", all, err)
	}
	must(t, s.server.Fill(t.Context(), all[0], func() {}))
	if got, want := row(), []string{fmt.Sprint(at, " two true")}; !slices.Equal(got, want) {
		t.Errorf("after the newer program tried in vain the story is %q and not %q", got, want)
	}
}

func TestEventsStoredWithoutLiveRowsAreWorkedInByWhoComesNext(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, session := s.ann(t)
	who := s.host(t, account)
	events := ledgerOf(t, 3, 1)
	s.holds(t, s.hub, who, events)
	conn := connect(t, s.Owner)
	misses := func(when string, from int) {
		t.Helper()
		a, err := s.server.Services(t.Context(), s.access(t, session))
		must(t, err)
		want := cloud.LiveRows{Behind: uint64(len(events) - from)}
		if from < len(events) {
			want.Since, err = time.Parse(time.RFC3339Nano, events[from].At)
			must(t, err)
		}
		if a.LiveRows.Behind != want.Behind || !a.LiveRows.Since.Equal(want.Since) {
			t.Errorf("%s the rows are said to miss %+v, and not %+v", when, a.LiveRows, want)
		}
	}
	stores := func(n int) {
		t.Helper()
		from := len(events)
		for i := range n {
			events = tags(t, events, 0, fmt.Sprintf("mood:%d", i))
		}
		cloudtest.Exec(t, s.Owner, "ALTER TABLE cloud.events DISABLE TRIGGER USER")
		cloudtest.Hold(t, s.Owner, 1, events[from:])
		cloudtest.Exec(t, s.Owner, "ALTER TABLE cloud.events ENABLE TRIGGER USER")
	}
	reached := func(when string, want int, loaded *store.Live) {
		t.Helper()
		if loaded != nil {
			if loaded.Sequence != uint64(want) || loaded.Behind() != (want < len(events)) {
				t.Errorf("%s a load reads the rows at %d of %d", when, loaded.Sequence, len(events))
			}
		}
		if sequence, _, _, _, _ := s.stands(t, conn); sequence != int64(want) {
			t.Errorf("%s the rows are at %d, and not at %d", when, sequence, want)
		}
		misses(when, want)
	}
	loads := func() *store.Live {
		t.Helper()
		l, err := s.server.LiveOf(t.Context(), 1, false, "")
		must(t, err)
		defer l.Close()
		return l
	}
	stores(3)
	reached("after three such events", len(events), loads())

	stores(3)
	next := tags(t, events, 1, "red")
	_, err := s.hub.Add(t.Context(), who, "trial", 0, next[len(events):])
	must(t, err)
	events = next
	reached("after the next event of a program that writes them", len(events), nil)
	reached("after the next event of a program that writes them", len(events), loads())

	before := len(events)
	stores(1100)
	reached("after more such events than one load works in", before+500, loads())
	rounds, all := 0, []store.Unfilled(nil)
	for all, err = s.server.Unfilled(t.Context()); len(all) != 0 && rounds < 3; all, err = s.server.Unfilled(t.Context()) {
		must(t, s.server.Fill(t.Context(), all[0], func() { rounds++ }))
	}
	must(t, err)
	reached("after the rounds of the server", len(events), loads())
	if all, err := s.server.Unfilled(t.Context()); err != nil || len(all) != 0 {
		t.Errorf("the rounds go on with %v %v", all, err)
	}
	stores(2)
	misses("before anybody works two events in", len(events)-2)
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.live SET filled = NULL")
	misses("while the rows are not filled", 0)
	cloudtest.Exec(t, s.Owner, "SET session_replication_role = replica", "DELETE FROM cloud.live")
	misses("without rows", 0)
}

func TestAFillingThatAnotherProgramHasEndedIsNotBegunAgain(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	s.holds(t, s.hub, s.host(t, account), ledgerOf(t, 3, 1))
	conn := connect(t, s.Owner)
	const rows = "SELECT string_agg(to_jsonb(l)::text || (SELECT string_agg(to_jsonb(i)::text, '' ORDER BY id) FROM cloud.live_items i), '') FROM cloud.live l"
	before := column(t, conn, rows)
	must(t, s.server.Fill(t.Context(), store.Unfilled{Factory: 1}, func() { t.Error("the stories are written again") }))
	if after := column(t, conn, rows); !slices.Equal(after, before) {
		t.Errorf("the rows are\n%s\nand were\n%s", after, before)
	}
}

func TestAVersionThatComesWithoutItsWorkflowsStopsNothing(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	who := s.host(t, account)
	events := ledgerOf(t, 1, 0)
	s.holds(t, s.hub, who, events)
	next := ledger.Append(events, ledger.Event{At: lifeFrom.Add(time.Minute).Format(time.RFC3339Nano), Actor: "ann", ActorKind: ledger.KindPerson, Host: "nut", Operation: engine.OpApplied, Subject: "later", Evidence: `{"Version":"later"}`})
	_, err := s.hub.Add(t.Context(), who, "trial", 0, tags(t, next, 0, "red")[len(events):])
	must(t, err)
	conn := connect(t, s.Owner)
	if fault := column(t, conn, "SELECT coalesce(fault, '') FROM cloud.live"); !slices.Equal(fault, []string{""}) {
		t.Errorf("the rows are stopped: %q", fault)
	}
	if sequence, last, tags, _, _ := s.stands(t, conn); sequence != last || !slices.Equal(tags, []string{"red"}) {
		t.Errorf("the rows are at %d of %d, and the story has the tags %q", sequence, last, tags)
	}
	if sets := column(t, conn, "SELECT version FROM cloud.live_sets WHERE looks IS NULL OR version IN ('', 'later')"); len(sets) != 0 {
		t.Errorf("a version without its workflows is kept: %q", sets)
	}
}

func TestTheNewestEventOfAStoryIsFoundForEachRowOfAPage(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	who := s.host(t, account)
	events := ledgerOf(t, 3, 0)
	s.holds(t, s.hub, who, events)
	begun := strings.Repeat("sto_", 25)
	at := time.Date(2026, 12, 30, 1, 2, 3, 0, time.UTC)
	adds := func(subject, evidence string) time.Time {
		t.Helper()
		at = at.Add(time.Hour)
		e := events[1]
		e.Operation, e.Subject, e.At, e.Evidence = engine.OpTagged, subject, at.Format(time.RFC3339Nano), evidence
		events = ledger.Append(events, e)
		_, err := s.hub.Add(t.Context(), who, "trial", 0, events[len(events)-1:])
		must(t, err)
		return at
	}
	want := map[string]time.Time{}
	want[named(0)] = adds(named(0), `{"Added": ["one"]}`)
	want[named(1)] = adds(named(1), `{"Added": ["one"]}`)
	want[begun+"a"] = adds(begun+"a", `{"Added": ["\"Subject\":\"`+named(0)+`\""]}`)
	want[begun+"b"] = adds(begun+"b", `{"Added": ["one"]}`)
	adds(strings.Repeat("s", 9000), `{"Added": ["one"]}`)
	want[begun+"c"] = time.Time{}
	var open []store.LiveEntry
	for _, id := range slices.Sorted(maps.Keys(want)) {
		open = append(open, store.LiveEntry{At: len(open), Key: "row of " + id, ID: id})
	}
	live, err := s.server.LiveOf(t.Context(), 1, false, "")
	must(t, err)
	defer live.Close()
	hits, err := live.Page(store.Stories{}, store.Stories{}, open, []int{0}, false, 0, 100)
	must(t, err)
	if len(hits) != len(open) {
		t.Fatalf("the page has %d rows, and not %d", len(hits), len(open))
	}
	for i, hit := range hits {
		if id := open[i].ID; hit.ID != open[i].Key || !hit.Last.Equal(want[id]) {
			t.Errorf("row %d is %s, last at %s, and not %s, last at %s", i, hit.ID, hit.Last, open[i].Key, want[id])
		}
	}
}

func TestTheValuesOfStoriesAreThoseTheyHaveAndTheNewestComeFirst(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	who, events := s.host(t, account), ledgerOf(t, 4, 0)
	s.holds(t, s.hub, who, events)
	conn := connect(t, s.Owner)
	for i, change := range []struct {
		story               int
		operation, evidence string
		tags                []string
	}{
		{0, engine.OpTagged, `{"Added":["mood:wet","long"]}`, []string{"mood:wet", "long"}},
		{2, engine.OpTagged, `{"Added":["mood:dry","mood:wet"]}`, []string{"mood:dry", "mood:wet", "long"}},
		{2, engine.OpTagged, `{"Added":["mood:hot"],"Removed":["mood:wet"]}`, []string{"mood:dry", "mood:hot", "mood:wet", "long"}},
		{2, engine.OpTagged, `{"Added":["mood:dry"],"Removed":["mood:dry"]}`, []string{"mood:hot", "mood:dry", "mood:wet", "long"}},
		{0, engine.OpTagged, `{"Removed":["long"]}`, []string{"mood:hot", "mood:dry", "mood:wet"}},
		{3, engine.OpDescribed, `{"Category":"prose"}`, []string{"mood:hot", "mood:dry", "mood:wet"}},
		{3, engine.OpDescribed, `{"Category":"verse"}`, []string{"mood:hot", "mood:dry", "mood:wet"}},
	} {
		events = ledger.Append(events, ledger.Event{At: lifeFrom.Add(time.Duration(i+1) * time.Minute).Format(time.RFC3339Nano), Actor: "ann", ActorKind: ledger.KindPerson, Host: "nut", Operation: change.operation, Subject: named(change.story), Evidence: change.evidence})
		_, err := s.hub.Add(t.Context(), who, "trial", 0, events[len(events)-1:])
		must(t, err)
		if got := column(t, conn, "SELECT value FROM cloud.live_values WHERE kind = 'tag' ORDER BY place DESC, at"); !slices.Equal(got, change.tags) {
			t.Errorf("after %s of story %d the tags are %q, and not %q", change.evidence, change.story, got, change.tags)
		}
		const newest = "SELECT 'category ' || category || ' ' || max(place) FROM cloud.live_items WHERE category <> '' GROUP BY category ORDER BY 1"
		if got, want := column(t, conn, "SELECT 'category ' || value || ' ' || place FROM cloud.live_values WHERE kind = 'category' ORDER BY 1"), column(t, conn, newest); !slices.Equal(got, want) {
			t.Errorf("after %s of story %d there is %q, and not %q", change.evidence, change.story, got, want)
		}
	}
}

func TestAFactoryWithoutAnEventIsLeftAloneAndFilledOnceItHasSome(t *testing.T) {
	t.Parallel()
	s := open(t)
	s.ann(t)
	conn := connect(t, s.Owner)
	cloudtest.Exec(t, s.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, 'trial' FROM cloud.accounts")
	u := store.Unfilled{Factory: numberOf(t, conn, "trial")}
	must(t, s.server.Fill(t.Context(), u, func() {}))
	if n := count(t, conn, "SELECT count(*) FROM cloud.replays"); n != 0 {
		t.Errorf("a factory without an event is replayed %d times", n)
	}
	cloudtest.Hold(t, s.Owner, u.Factory, ledgerOf(t, 3, 0))
	must(t, s.server.Fill(t.Context(), u, func() {}))
	if n := count(t, conn, "SELECT count(*) FROM cloud.live l WHERE filled IS NOT NULL AND 3 = (SELECT count(*) FROM cloud.live_items i WHERE i.factory = l.factory)"); n != 1 {
		t.Errorf("once it has events %d factories are filled", n)
	}
}
