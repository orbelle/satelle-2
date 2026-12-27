package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/ledger"
)

func farItem(factory string) cloud.ItemIn {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	return cloud.ItemIn{Factory: factory, Title: "Ode to rain", Text: "It pours.\n\x1b[2JIt stops.", Step: "inking",
		Results: []cloud.ItemResult{{Gate: "worthy", JudgedBy: "bob", Verdict: "passed", Reason: "it is worthy", At: at}},
		Log: []ledger.Event{{Sequence: 7, At: at.Format(time.RFC3339Nano), Actor: "bob", ActorKind: ledger.KindPerson, Operation: "engine.moved", Subject: "sto_far", Station: "idea",
			Evidence: `{"To":"inking","Reason":"raised for the rain\u001b[2J"}`}}}
}

func TestAnItemOfAnotherFactoryIsPrintedWithItsFactoryAndKeptNowhere(t *testing.T) {
	t.Parallel()
	w, server := newWorld(t), newCloud(t)
	south := cloud.ItemIn{Factory: "south", Title: "Ode to sun", Text: "It shines.", Step: "idea", LeftOut: "the results and the log"}
	server.items["sto_far"] = cloud.FoundItem{Factories: []cloud.ItemIn{farItem("north"), south}}
	w.ok("login", server.URL)
	w.ok("join", "--as", "lead", "--no-service")
	own := w.story("Part own", "a text")
	before := w.snapshot()

	story, log := w.ok("story", "show", "sto_far"), w.ok("log", "sto_far")
	both := []string{"north", "Ode to rain", "inking", "raised for the rain", "south", "Ode to sun", "left out: the results and the log"}
	w.tells(story, append(both, "It pours.", "worthy", "it is worthy", "bob", "It shines.")...)
	w.tells(log, both...)
	if strings.Contains(log, "It pours.") || strings.Contains(story+log, "\x1b") {
		t.Errorf("the log holds the text, or a control character is printed:\n%q\n%q", story, log)
	}
	for _, args := range [][]string{{"story", "show", "sto_far"}, {"log", "sto_far"}} {
		var found cloud.FoundItem
		w.json(&found, args...)
		if len(found.Factories) != 2 || found.Factories[0].Factory != "north" || found.Factories[1].Factory != "south" || len(found.Factories[0].Log) != 1 {
			t.Errorf("%v --json gives %+v", args, found)
		}
	}

	w.tells(w.ok("story", "show", own), "Part own", "a text")
	w.tells(w.ok("log", own), "created")
	server.mu.Lock()
	defer server.mu.Unlock()
	if want := slices.Repeat([]string{"sto_far"}, 4); !slices.Equal(server.asked, want) {
		t.Errorf("the server was asked for %q, and not for %q", server.asked, want)
	}
	if after := w.snapshot(); after != before {
		t.Errorf("reading changed the factory from\n%s\nto\n%s", before, after)
	}
}

func TestAnItemIsCalledMissingOnlyWhenOtherFactoriesWereLookedAt(t *testing.T) {
	t.Parallel()
	const none, unlooked = "there is no item sto_far", "this factory has no item sto_far, and other factories were not looked at: "
	for what, c := range map[string]struct {
		found cloud.FoundItem
		fails func(w *world, server *cloudStandIn)
		want  string
	}{
		"no factory has it":            {want: none + " in this factory, nor in another one that may be read from here"},
		"a key for one factory":        {found: cloud.FoundItem{Only: "trial"}, want: unlooked + "this machine is signed in with a key for the factory trial only"},
		"a ledger that cannot be read": {found: cloud.FoundItem{Unread: []string{"north", "south"}}, want: "sto_far was not found, and whether it exists is not known: the ledger of north, south could not be read now"},
		"a sign-in that is refused":    {fails: func(_ *world, server *cloudStandIn) { clear(server.hosts) }, want: "is no longer good"},
		"a machine that is signed out": {fails: func(w *world, _ *cloudStandIn) {
			w.must(os.RemoveAll(filepath.Join(w.stage, ".config/satelle/sign-ins")))
		}, want: "this machine is not signed in to"},
		"a server that does not answer": {fails: func(_ *world, server *cloudStandIn) { server.Close() }, want: "does not answer"},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			w, server := newWorld(t), newCloud(t)
			server.items["sto_far"] = c.found
			w.ok("login", server.URL)
			w.ok("join", "--as", "lead", "--no-service")
			if c.fails != nil {
				c.fails(w, server)
			}
			for _, args := range [][]string{{"story", "show", "sto_far"}, {"log", "sto_far"}} {
				out, err := w.run(args...)
				if err == nil || !strings.Contains(out, c.want) || c.fails != nil && !strings.Contains(out, unlooked) {
					t.Errorf("%v ends with %v and does not say %q:\n%s", args, err, c.want, out)
				}
				if strings.Contains(out, none) != strings.HasPrefix(c.want, none) {
					t.Errorf("%v is wrong about whether the item exists:\n%s", args, out)
				}
			}
		})
	}
}
