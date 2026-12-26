package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
)

func TestThePersonStartsStopsAndSwitchesRemotesWithACommand(t *testing.T) {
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

func (w *world) rents(farOn, nearOn string) {
	w.t.Helper()
	const rest = "check = \"box\"\nstart = \"box\"\nstop = \"box\"\nlimit = 1\nafter = \"1m\"\nidle = \"10m\"\nlife = \"8h\"\nsilent = \"10m\"\nevery = \"1m\"\nscript_time = \"5m\"\ntries = 3\n"
	w.script(w.path("scripts/box"), "true")
	w.write(w.path("remotes.toml"), "[remotes.far]\n"+farOn+rest+"[remotes.near]\n"+nearOn+rest)
	w.commit(w.factory, "Remotes")
	w.ok("apply")
}

func TestRemoteOnSaysWhichRemotesTheirSettingKeepsOff(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write(w.path("runtime/joined.json"), `{"Server":"`+nowhere+`","Name":"trial","Hosts":[{"id":1,"this":true,"prime":true}]}`)
	w.rents("", "")
	w.ok("setting", "remotes.near.on=false", "too", "dear")
	const near, started = "remotes.near.on is false, and only satelle setting remotes.near.on=true REASON switches it on", "remotes are started when work waits"
	w.refused("remote near is off: "+near, "remote", "start", "near")
	w.refused("switched on already: "+near, "remote", "on")
	w.ok("remote", "off")
	w.refused("remotes are switched off", "remote", "start", "far")
	if out := w.ok("remote", "on"); !strings.Contains(out, started) || !strings.Contains(out, near) {
		t.Errorf("with one that its setting has off, remote on says\n%s", out)
	}
	w.refused("remote near is off: "+near, "remote", "start", "near")
	w.ok("remote", "start", "far")

	w.ok("setting", "remotes.far.on=false", "too", "dear")
	w.ok("remote", "off")
	if out := w.ok("remote", "on"); strings.Contains(out, started) || !strings.Contains(out, "remotes.far.on and remotes.near.on are false, and only satelle setting remotes.far.on=true remotes.near.on=true REASON switches them on") {
		t.Errorf("with all of them off by their settings, remote on says\n%s", out)
	}
}

func TestStatusSaysWhoOrWhatSwitchedARemoteOffAndWhen(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	me, err := host.Username()
	w.must(err)
	began := time.Now().Add(-time.Second)
	w.rents("", "")
	w.ok("setting", "remotes.near.on=false", "too", "dear")
	when := func(what string, s *engine.Switched, reason string) string {
		t.Helper()
		if s == nil {
			t.Fatalf("status does not hold %s", what)
		}
		if s.By != me || s.Reason != reason || s.At.Before(began) || s.At.After(time.Now()) {
			t.Errorf("status holds %s as %+v", what, *s)
		}
		return "by " + me + " at " + s.At.UTC().Format(time.RFC3339)
	}
	says := func(want ...string) {
		t.Helper()
		lines := strings.Split(w.ok("status"), "\n")
		for _, line := range want {
			if !slices.Contains(lines, "  "+line) {
				t.Errorf("status does not say %q:\n%s", line, strings.Join(lines, "\n"))
			}
		}
	}
	all := w.status().Remotes.Names
	if len(all) != 2 || !all[0].On || all[0].Setting != nil || all[0].Person != nil || all[1].On || all[1].Person != nil {
		t.Fatalf("status holds %+v", all)
	}
	setting := when("the setting", all[1].Setting, "too dear")
	says("far is on, and has 0 of 1 machines by remotes.toml", "near is off: remotes.near.on is false, "+setting+": too dear. It has 0 of 1 machines by remotes.toml")

	w.ok("remote", "off", "for", "today")
	all = w.status().Remotes.Names
	if all[0].On || all[0].Setting != nil || all[1].On || all[1].Setting == nil {
		t.Fatalf("status holds %+v", all)
	}
	person := when("the person", all[0].Person, "for today")
	says("far is off: switched off "+person+": for today. It has 0 of 1 machines by remotes.toml",
		"near is off: remotes.near.on is false, "+setting+": too dear; switched off "+person+": for today. It has 0 of 1 machines by remotes.toml")
}
