package web_test

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func (l *large) one(text string, args ...any) (value string) {
	l.t.Helper()
	if err := l.sql().QueryRow(l.t.Context(), text, args...).Scan(&value); err != nil {
		l.t.Fatalf("%s: %v", text, err)
	}
	return value
}

func TestTheListStaysWhenAStoredTypeChanges(t *testing.T) {
	t.Parallel()
	c := copied(t, true, "v2.9.8")
	l := &large{Stage: c.Stage, t: t}
	f := joined(t, signedIn(t, c.servers[0], c.hub, c.browser), "north")
	for i := range 3 {
		f.story(fmt.Sprintf("sto_%d", i), fmt.Sprintf("Ode %d", i))
	}
	f.send()
	cloudtest.Exec(t, c.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, 'south' FROM cloud.accounts")
	cloudtest.Hold(t, c.Owner, 2, grown(t, 40, 10, 100, time.Now()))
	c.Settle()
	staffs(t, c.Owner)
	cloudtest.Exec(t, c.Owner, `UPDATE cloud.live_items SET state = state || '{"Rhyme": "of another program"}', tale = tale || '{"Rhyme": "of another program"}' WHERE factory = 2`,
		`UPDATE cloud.live SET state = state || '{"Rhyme": "of another program"}' WHERE factory = 2`)
	const rows = "SELECT string_agg(to_jsonb(i)::text, '' ORDER BY id) FROM cloud.live_items i"
	before := l.one(rows)
	if bytes := l.one("SELECT coalesce(string_agg(table_name || '.' || column_name, ' '), '') FROM information_schema.columns WHERE table_schema = 'cloud' AND table_name LIKE 'live%' AND (data_type = 'bytea' OR column_name = 'form')"); bytes != "" {
		t.Errorf("the live rows hold bytes that only a program reads, or a key made from its types: %s", bytes)
	}

	c.starts("v2.9.9")
	c.Settle()
	if after := l.one(rows); after != before {
		t.Errorf("a program with other types leaves the rows\n%s\nand not\n%s", after, before)
	}
	if rounds, read := c.reports[1].metric("satelle_database_statements_total", "fill"), c.reports[1].metric("satelle_database_rows_total", "fill"); rounds == 0 || read != 0 {
		t.Errorf("a program with other types reads %v events or rows again in %v statements", read, rounds)
	}
	c.opensAll(1, "south", "with rows of other types", func(path, body string) {
		if strings.Contains(body, "is behind") {
			t.Errorf("with rows of other types %s is behind:\n%s", path, body)
		}
	})
	cloudtest.Exec(t, c.Owner, `UPDATE cloud.live_items SET state = state || '{"Rhyme": "of a later program"}' WHERE id = 'sto_1'`)
	f.must(f.book.Describe("sto_1", "", []string{"mood:wet"}, patron))
	f.send()
	if kept := l.one("SELECT state->>'Rhyme' || ' ' || array_to_string(tags, ' ') FROM cloud.live_items WHERE id = 'sto_1'"); kept != "of a later program mood:wet" {
		t.Errorf("after an event the row that a later program wrote holds %q", kept)
	}
	for server := range c.servers {
		for _, path := range []string{"/f/north/", "/f/north/stories"} {
			if body := c.page(server, path); !strings.Contains(body, `>Stories <span class="count">3</span>`) || strings.Contains(body, isRead) || strings.Contains(body, "is behind") {
				t.Errorf("copy %d does not show the menu on %s at once:\n%s", server, path, body)
			}
		}
		if tile := tileFor("north", c.page(server, "/f/")); !strings.Contains(tile, `<dd>3</dd>`) || strings.Contains(tile, isRead) || strings.Contains(tile, "Behind") {
			t.Errorf("copy %d does not show the numbers at once:\n%s", server, tile)
		}
		body := c.page(server, "/f/north/stories")
		for i := range 3 {
			if !strings.Contains(body, fmt.Sprintf("Ode %d</a>", i)) {
				t.Errorf("copy %d does not show Ode %d:\n%s", server, i, body)
			}
		}
		if strings.Contains(body, "This list is behind") || !strings.Contains(body, "mood") {
			t.Errorf("copy %d does not read the rows to their end:\n%s", server, body)
		}
	}
}

func TestAFactoryWhoseLiveRowsWereNeverFilledIsFilledFromItsEvents(t *testing.T) {
	t.Parallel()
	c := copied(t, true, "", "")
	l := &large{Stage: c.Stage, t: t}
	events := map[string][]ledger.Event{"south": grown(t, 4, 10, 100, time.Now()), "north": grown(t, 600, 10, 100, time.Now())}
	for i, name := range []string{"south", "north"} {
		cloudtest.Exec(t, c.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, '"+name+"' FROM cloud.accounts")
		cloudtest.Hold(t, c.Owner, int64(i+1), events[name])
		if name == "south" {
			c.Settle()
		}
	}
	staffs(t, c.Owner)
	so := regexp.MustCompile(fmt.Sprintf(`So far (\d+) of the %d events`, len(events["north"])))
	cloudtest.Exec(t, c.Owner, "CREATE FUNCTION cloud.halts() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_advisory_xact_lock_shared(1); RETURN NEW; END $$",
		"CREATE TRIGGER halts BEFORE UPDATE ON cloud.replays FOR EACH ROW WHEN (OLD.reached > 0) EXECUTE FUNCTION cloud.halts()")
	halts, goesOn := cloudtest.Connect(t, c.Owner), false
	defer halts.Close(context.Background())
	if _, err := halts.Exec(t.Context(), "SELECT pg_advisory_lock(1)"); err != nil {
		t.Fatal(err)
	}
	c.Still = false
	c.starts("")
	c.starts("")
	var seen []int
	testutil.Until(t, 5*time.Millisecond, "the factory is filled", func() bool {
		if body := c.page(0, "/f/south/stories"); strings.Contains(body, isRead) || !strings.Contains(body, "The title of a story") {
			t.Errorf("while another factory is filled this one shows:\n%s", body)
		}
		body := c.page(1, "/f/north/workflows")
		m := so.FindStringSubmatch(body)
		if m == nil {
			return !strings.Contains(body, isRead)
		}
		n, _ := strconv.Atoi(m[1])
		if len(seen) != 0 && n < seen[len(seen)-1] {
			t.Errorf("the factory is read up to %d after %v", n, seen)
		}
		seen = append(seen, n)
		if n > 0 && !goesOn {
			if _, err := halts.Exec(t.Context(), "SELECT pg_advisory_unlock(1)"); err != nil {
				t.Fatal(err)
			}
			goesOn = true
		}
		return false
	}, func() string { return fmt.Sprint(seen) })
	if len(seen) == 0 || seen[len(seen)-1] == 0 {
		t.Errorf("the pages of the factory said that it is read up to %v", seen)
	}
	if held := l.one("SELECT string_agg(sequence::text, ' ' ORDER BY factory) || ' ' || (SELECT count(*) FROM cloud.replays) FROM cloud.live WHERE filled IS NOT NULL"); held != fmt.Sprintf("%d %d 2", len(events["south"]), len(events["north"])) {
		t.Errorf("the rows are filled up to, and their fillings are, %s", held)
	}
	c.opensAll(0, "north", "after the filling", func(string, string) {})
}

func TestTheServerTakesTheNamesOfFilesOfTheReleaseBeforeAwayWhenItStarts(t *testing.T) {
	t.Parallel()
	c := copied(t, true, "")
	l := &large{Stage: c.Stage, t: t}
	f := joined(t, signedIn(t, c.servers[0], c.hub, c.browser), "north")
	f.story("sto_1", "Ode to rain")
	f.send()
	c.Settle()
	cloudtest.Exec(t, c.Owner, "INSERT INTO cloud.live_revisions (factory, item, event, id, base, change, paths) SELECT factory, id, 1, 'before', '', '', '{verses/ode.txt}' FROM cloud.live_items")
	const named = "SELECT coalesce(sum(cardinality(paths)), 0)::text FROM cloud.live_revisions"
	if n := l.one(named); n != "1" {
		t.Fatalf("%s files are named before the server starts, and not 1", n)
	}
	c.Still = false
	c.starts("")
	testutil.Until(t, 5*time.Millisecond, "no file is named", func() bool { return l.one(named) == "0" }, func() string { return l.one(named) })
}
