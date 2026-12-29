package cloudtest_test

import (
	"errors"
	"io"
	"log"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

func TestWhatAServiceAsksIsCountedApartFromWhatItAsksByTheClock(t *testing.T) {
	t.Parallel()
	d := cloudtest.Migrated(t)
	address, asked := cloudtest.Asks(t, d.Server)
	conn := cloudtest.Connect(t, address)
	defer conn.Close(t.Context())
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	costs := func(when string, statements, least int) {
		t.Helper()
		if got := asked.Take(); got.Statements != statements || got.Bytes < least || got.Bytes > least+300 || got.Rounds != 0 || got.Looks != 0 {
			t.Errorf("%s cost %+v, and not %d statements and a little over %d bytes", when, got, statements, least)
		}
	}
	const size = 10_000
	read := func(row pgx.Row) {
		t.Helper()
		var text string
		must(row.Scan(&text))
		if text != strings.Repeat("a", size) {
			t.Fatalf("the answer has %d bytes", len(text))
		}
	}
	const large = "SELECT repeat('a', $1)"
	const byTheClock = large + " FROM cloud.version"
	costs("a connection", 0, 0)
	read(conn.QueryRow(t.Context(), large, size))
	costs("the first question", 1, size)
	read(conn.QueryRow(t.Context(), large, size))
	costs("the same one again", 1, size)
	must(pgx.BeginFunc(t.Context(), conn, func(tx pgx.Tx) error {
		read(tx.QueryRow(t.Context(), large, size))
		read(tx.QueryRow(t.Context(), large, size))
		if got := asked.Seen(); got != (cloudtest.Cost{}) {
			t.Errorf("a transaction that is open is counted as %+v", got)
		}
		return nil
	}))
	costs("a transaction with two of them", 4, 2*size)
	must(conn.Ping(t.Context()))
	costs("a ping", 0, 0)

	through := d
	through.Server = address
	server := through.Open(t, cloudtest.Ann, log.New(io.Discard, "", 0))
	defer server.Close()
	session, err := server.SignIn(t.Context(), cloudtest.Ann.Subject, cloudtest.Ann.Email)
	must(err)
	cloudtest.Exec(t, d.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, 'north' FROM cloud.accounts")
	person, err := server.Session(t.Context(), session)
	must(err)
	hub, err := store.OpenHub(t.Context(), address, nil)
	must(err)
	defer hub.Close()
	asked.Take()
	const rounds, looks = 3, 2
	for range rounds {
		_, err := server.Behind(t.Context(), "form", "program")
		must(err)
		_, err = server.Unfilled(t.Context())
		must(err)
	}
	for range looks {
		_, _, _, err := server.Look(t.Context(), person.ID, person.In("north"), "form")
		must(err)
	}
	_, err = hub.Known(t.Context())
	must(err)
	must(hub.Tell(t.Context(), cloud.Copy{Health: cloud.Health{Name: "satelle-server"}, ID: "one"}))
	got := asked.Take()
	if largest := got.LargestByTheClock; largest == 0 || largest >= size {
		t.Errorf("the largest answer to a question of the clock has %d bytes", largest)
	}
	if got.LargestByTheClock = 0; got != (cloudtest.Cost{Rounds: rounds, Looks: looks}) {
		t.Errorf("what is asked by the clock is counted as %+v", got)
	}

	_, err = server.Hosts(t.Context(), person.ID, "north")
	must(err)
	alone := asked.Take()
	if _, _, _, err := server.Look(t.Context(), person.ID, store.Access{}, "form"); !errors.Is(err, cloud.ErrNotFound) {
		t.Fatalf("a look at no factory gives %v", err)
	}
	_, err = server.Hosts(t.Context(), person.ID, "north")
	must(err)
	if got := asked.Take(); alone.Statements != 2 || got.Statements != 2 || got.Looks != 1 {
		t.Errorf("the machines that a page asks for are counted as %+v, and after a look that failed as %+v", alone, got)
	}

	must(pgx.BeginFunc(t.Context(), conn, func(tx pgx.Tx) error {
		read(tx.QueryRow(t.Context(), byTheClock, size))
		read(tx.QueryRow(t.Context(), large, size))
		return nil
	}))
	costs("a transaction that asks more than the clock does", 4, 2*size)
	read(conn.QueryRow(t.Context(), byTheClock, size))
	if got := asked.Take(); got.Statements != 0 || got.LargestByTheClock < size {
		t.Errorf("a large answer to a question of the clock is counted as %+v", got)
	}
	read(conn.QueryRow(t.Context(), large, size))
	costs("a question after them", 1, size)
}
