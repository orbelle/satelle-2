package main

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func TestAC6ThePersonStartsStopsAndSwitchesRemotesWithACommand(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for _, name := range []string{"far", "far-key"} {
		w.script(w.path("scripts/"+name), "echo a-key-for-work")
	}
	w.edit("satelle.toml", "[people]", `[remotes.far]
check = "far"
start = "far"
stop = "far"
key = "FAR_KEY"
most = 1
after = "1m"
idle = "10m"
life = "8h"
silent = "10m"
every = "1m"
limit = "5m"
tries = 3

[secrets.FAR_KEY]
command = "far-key"

[people]`)
	w.commit(w.factory, "A remote")
	w.ok("apply")
	w.refused("has not joined a server", "remote", "start", "far")
	if out := w.ok("status"); !strings.Contains(out, "\nremotes\n  none is started: this factory has not joined a server") {
		t.Errorf("AC6: status does not say why none is started:\n%s", out)
	}

	w.write(w.path("runtime/joined.json"), `{"Server":"`+nowhere+`","Name":"trial","Hosts":[{"id":1,"this":true,"prime":true}]}`)
	w.refused(`"moon" is not an applied remote`, "remote", "start", "moon")
	id, _, _ := strings.Cut(w.ok("remote", "start", "far"), " ")
	w.refused("has 1 of 1 machines", "remote", "start", "far")
	runs := w.status().Remotes.Runs
	if len(runs) != 1 || runs[0].ID != id || runs[0].Name != "far" || !runs[0].Comes() {
		t.Fatalf("AC6: status holds the remotes %+v and not %s", runs, id)
	}
	if out := w.ok("status"); !strings.Contains(out, id) || !strings.Contains(out, "is coming") || !strings.Contains(out, "runs for less than a minute") {
		t.Errorf("AC6: status does not list %s:\n%s", id, out)
	}

	w.ok("remote", "stop", id, "too", "dear")
	if r := w.status().Remotes.Runs[0]; r.Ending.IsZero() || r.Why != "too dear" {
		t.Errorf("AC6: it is not being stopped: %+v", r)
	}
	w.refused("is being stopped already", "remote", "stop", id)
	w.ok("remote", "off", "for", "today")
	w.refused("switched off already", "remote", "off")
	w.refused("remotes are switched off", "remote", "start", "far")
	if !w.status().Remotes.Off {
		t.Error("AC6: status does not say that remotes are off")
	}
	w.ok("remote", "on")
	if w.status().Remotes.Off {
		t.Error("AC6: remotes are still off")
	}
	w.refused("satelle COMMAND", "remote")
	for _, did := range []string{engine.OpRemoteStarted, engine.OpRemoteEnding, engine.OpRemoteSwitched} {
		if out := w.ok("log"); !strings.Contains(out, strings.TrimPrefix(did, "engine.")) {
			t.Errorf("AC6: the log does not hold %s:\n%s", did, out)
		}
	}
}
