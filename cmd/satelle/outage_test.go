package main

import (
	"bytes"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

const unheard = "http://127.0.0.1:1"

func (w *world) joined(until time.Time) {
	w.t.Helper()
	w.write(filepath.Join(w.stage, ".config", "satelle", "sign-ins", url.PathEscape(unheard)+".json"),
		fmt.Sprintf(`{"server":%q,"hub":%q,"principal":"ann","token":"a token"}`, unheard, unheard))
	w.write(w.path("runtime/joined.json"), fmt.Sprintf(`{"Server":%q,"Name":"trial","Sent":1,"Until":%q,"Hosts":[{"id":1,"machine":"nuc","this":true,"prime":true},{"id":2,"machine":"attic"}]}`,
		unheard, until.Format(time.RFC3339Nano)))
}

func TestStoryNewAndReviseSayThatTheyWaitForTheServer(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.joined(time.Now().Add(time.Hour))
	w.serve()
	w.until("serve knows that the server is away", func() bool { s := w.status(); return s.Serving && s.Joined.Away != nil })
	file := filepath.Join(w.stage, "story.toml")
	w.write(file, "title = \"kept\"\n")
	words := regexp.MustCompile(`^(sto_[0-9a-f]+) waits for the server, which has not answered since \d{4}-\d\d-\d\d \d\d:\d\d:\d\d; it is carried out when this machine is prime again$`)
	keeps := func(when string) string {
		t.Helper()
		said := words.FindStringSubmatch(w.ok("story", "new", file))
		if said == nil {
			t.Fatalf("AC4: %s satelle story new does not say that it waits", when)
		}
		if out := w.ok("story", "revise", said[1], file); !words.MatchString(out) {
			t.Errorf("AC4: %s satelle story revise says %q", when, out)
		}
		return said[1]
	}
	id := keeps("within the lease")
	w.joined(time.Now().Add(-time.Hour))
	keeps("after the lease")
	w.refused("move is refused here", "move", id, "cancelled")
	if out := w.ok("status"); !strings.Contains(out, id) || !strings.Contains(out, "the new story waits for the server, and is carried out when this machine is the orchestrator again") {
		t.Errorf("AC4: status does not show what is kept:\n%s", out)
	}
	if _, there := w.items()[id]; there {
		t.Error("AC4: the story is in the ledger while the server is away")
	}
	w.env = append(w.env, "SATELLE_ITEM=sto_caller")
	script := func(args ...string) (out, said string) {
		t.Helper()
		var fault bytes.Buffer
		cmd := w.command(args...)
		cmd.Stderr = &fault
		text, err := cmd.Output()
		if err != nil {
			t.Fatalf("AC4: a script's %v: %v\n%s", args, err, &fault)
		}
		return strings.TrimSpace(string(text)), strings.TrimSpace(fault.String())
	}
	for range 2 {
		raised, said := script("story", "new", file)
		if of := words.FindStringSubmatch(said); of == nil || of[1] != raised {
			t.Fatalf("AC4: satelle story new of a script prints %q and says %q", raised, said)
		}
		if out, said := script("story", "revise", raised, file); out != "" || !words.MatchString(said) {
			t.Errorf("AC4: satelle story revise of a script prints %q and says %q", out, said)
		}
	}
	w.stop()
}
