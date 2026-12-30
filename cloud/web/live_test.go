package web_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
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
	c := copied(t, true, "")
	l := &large{Stage: c.Stage, t: t}
	f := joined(t, signedIn(t, c.servers[0], c.hub, c.browser), "north")
	for i := range 3 {
		f.story(fmt.Sprintf("sto_%d", i), fmt.Sprintf("Ode %d", i))
	}
	f.send()
	c.Settle()
	const rows = "SELECT string_agg(to_jsonb(i)::text, '' ORDER BY id) FROM cloud.live_items i"
	before := l.one(rows)
	if bytes := l.one("SELECT coalesce(string_agg(table_name || '.' || column_name, ' '), '') FROM information_schema.columns WHERE table_schema = 'cloud' AND table_name LIKE 'live%' AND (data_type = 'bytea' OR column_name = 'form')"); bytes != "" {
		t.Errorf("the live rows hold bytes that only a program reads, or a key made from its types: %s", bytes)
	}

	c.starts(" of a program with other types")
	c.Settle()
	if after := l.one(rows); after != before {
		t.Errorf("a program with other types leaves the rows\n%s\nand not\n%s", after, before)
	}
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

func TestTheLiveRowsAreFilledFromTheStateThatAnEarlierReleaseWrote(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"v2.3.349", "v2.3.350", "v2.3.353", "v2.3.359"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			c := copied(t, true, " of the next release")
			l := &large{Stage: c.Stage, t: t}
			cloudtest.Exec(t, c.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, 'north' FROM cloud.accounts")
			cloudtest.StateOf(t, c.Owner, version)
			var last ledger.Event
			if err := json.Unmarshal([]byte(l.one("SELECT event FROM cloud.events ORDER BY sequence DESC LIMIT 1")), &last); err != nil {
				t.Fatal(err)
			}
			events := []ledger.Event{last}
			for range 3000 {
				events = ledger.Append(events, last)
			}
			cloudtest.Hold(t, c.Owner, 1, events[1:])
			c.Round()
			if made := l.one("SELECT count(*) || ' ' || count(*) FILTER (WHERE made) FROM cloud.states"); made != "2 1" {
				t.Fatalf("the states and those that are made are %s, and not 2 and 1", made)
			}
			if reached := l.one("SELECT (filled IS NOT NULL) || ' ' || sequence FROM cloud.live"); reached != fmt.Sprintf("true %d", events[len(events)-1].Sequence) {
				t.Errorf("the rows are filled and at %s, and the ledger is at %d", reached, events[len(events)-1].Sequence)
			}
			if held := l.one("SELECT (SELECT count(*) FROM cloud.live_items) || ' ' || (SELECT count(DISTINCT id) FROM cloud.state_items)"); strings.Fields(held)[0] != strings.Fields(held)[1] {
				t.Errorf("the stories in the live rows and those of the ledger are %s", held)
			}
			for _, story := range []string{"sto_00000002", "sto_e0000001"} {
				if body := c.page(0, "/f/north/stories?ended=1&q="+story); !strings.Contains(body, `data-id="`+story+`"`) || !strings.Contains(body, "The title of a story") || strings.Contains(body, "This list is behind") {
					t.Errorf("the list does not show %s:\n%s", story, body)
				}
			}
		})
	}
}
