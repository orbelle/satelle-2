package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/host"
)

func (w *world) briefInTime() string {
	w.t.Helper()
	cmd := w.command("brief")
	var fault strings.Builder
	cmd.Stderr = &fault
	late := time.AfterFunc(soon, func() { cmd.Process.Kill() })
	defer late.Stop()
	said, err := cmd.Output()
	if err != nil || fault.Len() != 0 {
		w.t.Fatalf("within %s the brief ends with %v\n%s", soon, err, fault.String())
	}
	return string(said)
}

func (w *world) hasWords(words string) {
	w.t.Helper()
	w.write(w.path("skills/session.md"), words+"\n")
	w.edit("satelle.toml", "[machine]", "[session]\nskill = \"session\"\n\n[machine]")
}

func (w *world) briefOfTheWholeLedger(words string) string {
	w.t.Helper()
	f, err := host.Open(w.factory)
	w.must(err)
	defer f.Close()
	s, err := f.Status(w.t.Context())
	w.must(err)
	return briefOf(s, w.factory, words)
}

func TestTheBriefSaysOfAKeptStateWhatTheWholeLedgerSays(t *testing.T) {
	t.Parallel()
	const words = "Ask before a deploy."
	w := newWorld(t, "satelle.toml", "[machine]\n", orchestrated, "workflows/factory.toml", "[depends]", takesRequests)
	w.hasWords(words)
	w.ownsPress()
	asks := w.story("Part asked", part("asked", "2", "2")+"\n"+asking)
	w.serve()
	w.action(asks)
	w.stop()
	w.ok("exception", "begin", "child", "--for", "1h", "the press is down")
	w.ok("status")
	w.ok("message", "tell", asks, "Take the red one")
	before := w.entries("", "")

	want := w.briefOfTheWholeLedger(words)
	w.contains(want, words, "Waits for the orchestrator: 1\n", "Take the red one", "is open for repository child")
	if said := w.brief(w.factory); said != want {
		t.Errorf("the brief is\n%s\nand of the whole ledger\n%s", said, want)
	}
	input := []byte(`{"conversationId":"a","rootConversationId":"a"}`)
	hooked, err := host.BriefFor("agy", input, want)
	w.must(err)
	cmd := w.command("brief", "--hook", "agy")
	cmd.Stdin = strings.NewReader(string(input))
	if said, err := cmd.Output(); err != nil || string(said) != hooked {
		t.Errorf("for agy the brief is %v\n%s\nand of the whole ledger\n%s", err, said, hooked)
	}
	if after := w.entries("", ""); !reflect.DeepEqual(after, before) {
		t.Errorf("the ledger held\n%+v\nand after the brief\n%+v", before, after)
	}
}

func TestTheBriefHidesTheSecretsThatTheFactoryNames(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "satelle.toml", "[machine]\n", "[machine]\n[secrets.NORTH]\ncommand = \"vet\"\n",
		"agents.toml", "[agents.coder]", "[agents.coder]\nsign_in = [\"SOUTH\"]")
	w.hasWords("The north says quartz-1234 and the south says basalt-5678.")
	w.commit(w.factory, "Words for a session")
	w.ok("apply")
	w.env = append(w.env, "NORTH=quartz-1234", "SOUTH=basalt-5678")
	w.ok("status")
	for _, lacks := range []bool{false, true} {
		if lacks {
			w.losesItsState()
		}
		said := w.brief(w.factory)
		w.contains(said, "The north says [hidden] and the south says [hidden].")
		if strings.Contains(said, listsLacking) != lacks {
			t.Errorf("without a kept state: %t, and the brief is\n%s", lacks, said)
		}
	}
}

func TestTheBriefNeedsNoEventBeforeTheKeptState(t *testing.T) {
	t.Parallel()
	w := newLong(t)
	w.ok("message", "tell", w.story("A story", "a text"), "Take the red one")
	w.readsForever(whileEarly)
	said := w.brief(w.factory)
	w.contains(said, "Take the red one")
	if strings.Contains(said, listsLacking) {
		t.Errorf("the brief lacks what waits:\n%s", said)
	}
}

func TestABriefThatCannotTellWhatWaitsSaysAllElseInTime(t *testing.T) {
	t.Parallel()
	const words = "Ask before a deploy."
	w := newWorld(t, "workflows/factory.toml", "[depends]", takesRequests)
	w.hasWords(words)
	w.ownsPress()
	w.ok("exception", "begin", "child", "--for", "1h", "the press is down")
	id := w.story("A story", "a text")
	w.ok("status")
	for _, text := range []string{"Take the red one", "Take the blue one", "Take both"} {
		w.ok("message", "tell", id, text)
	}
	w.readsForever(fmt.Sprintf("sequence = %d", len(w.entries("", ""))-1))
	other := w.reading("doctor")
	changes := func(text string) func() {
		return func() { w.onState(func(db *sql.DB) error { _, err := db.Exec(text); return err }) }
	}
	for _, c := range []struct {
		when  string
		comes func()
	}{
		{"what came after the state takes too long", func() {}},
		{"the state is damaged", changes("UPDATE head SET rest = x'00'")},
		{"the state is of another form", changes("UPDATE head SET form = 'another'")},
		{"there is no state", w.losesItsState},
	} {
		c.comes()
		t.Log("when " + c.when)
		said := w.briefInTime()
		w.contains(said, words, "satelle ask ITEM FILE", "this machine: lead, leads now", "is open for repository child", listsLacking)
		if strings.Contains(said, "Take the") || strings.Count(said, "satelle status shows it") != 1 {
			t.Errorf("the brief is\n%s", said)
		}
	}
	other.Alive()
}

func TestTheBriefDoesNotWaitLongForAServerThatDoesNotAnswer(t *testing.T) {
	t.Parallel()
	w, server := newWorld(t), newCloud(t)
	var silent atomic.Bool
	over := make(chan struct{})
	front := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if silent.Load() {
			select {
			case <-over:
			case <-r.Context().Done():
			}
			return
		}
		server.answers.ServeHTTP(rw, r)
	}))
	t.Cleanup(front.Close)
	t.Cleanup(func() { close(over) })
	server.names(front.URL)
	w.ok("login", front.URL)
	w.ok("join", "--as", "lead", "--no-service")
	w.ok("message", "tell", w.story("A story", "a text"), "Take the red one")
	w.ok("status")
	want := w.brief(w.factory)
	w.contains(want, "Take the red one", "this machine: worker")
	silent.Store(true)
	if said := w.briefInTime(); said != want {
		t.Errorf("the brief is\n%s\nand with a server that answers\n%s", said, want)
	}
	w.losesItsState()
	w.contains(w.briefInTime(), "this machine: worker", listsLacking)
}
