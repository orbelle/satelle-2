//go:build perf

package main

import (
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"
)

func TestTheBriefOfALargeFactoryEndsInTime(t *testing.T) {
	const least, size, old, words = 1_400_000_000, 1_450_000_000, 12000, "Ask before a deploy."
	w := newWorld(t).small("long", "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n",
		"satelle.toml", "name = \"long\"\n[session]\nskill = \"session\"\n[repositories.own]\npath = \".\"\nbranch = \"main\"\n", "skills/session.md", words+"\n")
	w.ok("apply")
	w.agesTo(old)
	last := w.grownBy(nil, size)
	w.ok("message", "tell", w.story("A story", "a text", `repository = "own"`), "Take the red one")
	db, err := sql.Open("sqlite", "file:"+w.path("runtime/ledger.db")+"?mode=ro")
	w.must(err)
	defer db.Close()
	var holds int64
	w.must(db.QueryRow("SELECT sum(length(event)) FROM events").Scan(&holds))
	if holds < least {
		t.Fatalf("the ledger has only %d bytes of JSON", holds)
	}
	w.ok("status")
	takes := func(what string) (said string, took time.Duration) {
		t.Helper()
		began := time.Now()
		said = w.brief(w.factory)
		took = time.Since(began)
		t.Logf("with a ledger of %d bytes of JSON and %d events, %s takes %s", holds, last, what, took.Round(time.Millisecond))
		return said, took
	}
	if other := os.Getenv("MEASURED_SATELLE"); other != "" {
		now := w.program
		w.program = other
		takes("the brief of " + other)
		w.program = now
	}
	said, took := takes("the brief")
	w.contains(said, words, "Take the red one")
	if took > soon || strings.Contains(said, listsLacking) {
		t.Errorf("the brief took %s:\n%s", took, said)
	}
	w.losesItsState()
	said, took = takes("the brief without a kept state")
	w.contains(said, words, listsLacking)
	if took > time.Second {
		t.Errorf("the words of the factory took %s", took)
	}
}
