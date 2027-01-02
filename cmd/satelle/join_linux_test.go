package main

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func (w *world) servesUntilAllIsSent() {
	w.t.Helper()
	w.serve()
	w.until("this machine is prime, has taken the settings over and everything is sent", func() bool {
		if len(w.entries("", "running.taken")) == 0 {
			return false
		}
		var s work.Status
		w.json(&s, "status")
		h, known := thisHost(s.Joined)
		return known && h.Prime && s.Joined.Unsent == 0
	})
	w.kill()
}

func TestJoinAsksWhatTheMachineDoesAndChangesItLaterWithoutJoiningAgain(t *testing.T) {
	t.Parallel()
	w, c := newWorld(t), newCloud(t)
	w.ok("login", c.URL)
	join := []string{"join", "--no-service"}
	w.refused("say what this machine does for the factory: satelle join --as lead|work|own|watch", join...)
	w.refused("satelle COMMAND", "join", "--as", "paint")
	w.refused("join as lead and run satelle serve first", "join", "--as", "work", "--no-service")
	if _, err := os.Stat(w.path("runtime/joined.json")); err == nil {
		t.Fatal("a join that was refused is kept")
	}

	const first, later = "Type one of them: ", "Type one of them, or nothing to keep "
	w.tells(w.talks(join, first, "paint\n", first, "\n", first, "lead\n"), "What does this machine do for the factory?",
		"it can be prime, which hands the work out, and it works; it needs the right manage", "it takes any step; it needs the right change",
		"it takes only steps of stories that you contribute to; it needs the right contribute", "it takes no step, and you use the commands and the screen; it needs the right see",
		"joined to "+c.URL+" as trial", "this machine does lead: ")
	w.servesUntilAllIsSent()
	ledger := w.ok("log")
	does := func(want string) {
		t.Helper()
		var s work.Status
		w.json(&s, "status")
		if h, known := thisHost(s.Joined); !known || h.ID != 1 || h.Does != want || len(s.Joined.Hosts) != 1 || s.Joined.Unsent != 0 || w.ok("log") != ledger {
			t.Errorf("the machine is to do %s, and is %+v of %+v", want, h, s.Joined)
		}
		w.tells(w.ok("status"), "of ann, does "+want)
	}
	does(staff.Lead)
	w.tells(w.ok("join", "--as", "own", "--no-service"), "this machine does own: it takes only steps of stories that you contribute to")
	does(staff.Own)
	w.tells(w.ok(join...), "this machine does own: ")
	does(staff.Own)

	c.mu.Lock()
	c.rights = []string{staff.Contribute, staff.See}
	c.mu.Unlock()
	w.refused("lead needs the right manage", "join", "--as", "lead", "--no-service")
	does(staff.Own)
	w.tells(w.talks(join, later+"own: ", "work\n", later+"own: ", "watch\n"), "work needs the right change", "this machine does watch: ")
	does(staff.Watch)
	w.tells(w.talks(join, later+"watch: ", "\n"), "this machine does watch: ")
	does(staff.Watch)
}

func TestJoinSaysThatEventsWhichNeverReachedTheServerAreSetAside(t *testing.T) {
	t.Parallel()
	w, c := newWorld(t), newCloud(t)
	w.ok("login", c.URL)
	w.ok("join", "--as", "lead", "--no-service")
	w.servesUntilAllIsSent()
	w.story("one", "Do it")
	var s work.Status
	w.json(&s, "status")
	n := s.Joined.Unsent
	if n == 0 {
		t.Fatal("the story was sent without serve")
	}
	c.mu.Lock()
	c.events["trial"] = ledger.Append(c.events["trial"], ledger.Event{At: "2026-12-22T00:00:00Z", Actor: "ann", ActorKind: ledger.KindPerson, Operation: "noted", Evidence: "{}"})
	c.mu.Unlock()
	w.tells(w.ok("join", "--as", "lead", "--no-service"), "serve sends 0 events",
		fmt.Sprintf("never reached the server before another machine was prime: %d; serve sets them aside", n))
}

func TestJoinSaysWhenTheServerKnowsNothingOfWhatAMachineDoes(t *testing.T) {
	t.Parallel()
	w, c := newWorld(t), newCloud(t)
	c.old = true
	w.ok("login", c.URL)
	if out := w.ok("join", "--as", "lead", "--no-service"); !strings.Contains(out, "joined to "+c.URL) {
		t.Errorf("a machine that leads does not join a server of the release before:\n%s", out)
	}
	w.servesUntilAllIsSent()
	kept := w.read("../factory/.satelle/runtime/joined.json")
	w.refused("the server does not know what a machine does; it needs a newer release", "join", "--as", "watch", "--no-service")
	if now := w.read("../factory/.satelle/runtime/joined.json"); now != kept || kept == "" {
		t.Errorf("a join that was refused changed\n%s\nto\n%s", kept, now)
	}
}
