package main

import (
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

func (s *cloudStandIn) stands(said *cloud.Services) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.services = said
}

func joinedWorld(t *testing.T) (*world, *cloudStandIn) {
	t.Helper()
	w, server := newWorld(t), newCloud(t)
	w.ok("login", server.URL)
	w.ok("join", "--as", "lead", "--no-service")
	return w, server
}

func copyOf(name string) cloud.CopyStands {
	return cloud.CopyStands{Name: name, Version: "2.4.1", Heard: time.Date(2026, 12, 30, 9, 17, 21, 0, time.UTC), Database: true}
}

func hubThat(answers bool) cloud.HubStands { return cloud.HubStands{Answers: &answers} }

func TestTheServicesOfTheServerArePrintedWithTheSignInOfTheMachineAndNothingChanges(t *testing.T) {
	t.Parallel()
	w, server := joinedWorld(t)
	w.env = append(w.env, "TZ=UTC")
	took, slow, hubTook := 1.8, 20.5, 3.1
	at := time.Date(2026, 12, 30, 8, 2, 11, 0, time.UTC)
	first, second, gone := copyOf(cloud.ServerName), copyOf(cloud.HubName), copyOf(cloud.ServerName)
	first.Commit, first.Machine = "4be1c02", "box-1"
	first.Vitals = cloud.Vitals{Started: at, DatabaseMS: &took, Errors: []cloud.Errors{{Route: "GET /v1/head", Shows: "SQLSTATE 57014", Count: 2}, {Route: "tell", Shows: "status 503", Count: 7}}}
	second.Version, second.Commit = "2.4.2", "77aa01f"
	second.Vitals = cloud.Vitals{Started: at.Add(time.Minute), DatabaseMS: &slow, Errors: []cloud.Errors{}}
	gone.Version, gone.Silent, gone.Heard = "2.3.0", true, at.Add(-time.Hour)
	hub := hubThat(true)
	hub.MS = &hubTook
	want := cloud.Services{Factory: "trial", Copies: []cloud.CopyStands{first, second, gone}, Hub: hub, LiveRows: cloud.LiveRows{Behind: 3, Since: at.Add(time.Hour)}}
	server.stands(&want)
	signIn := ".config/satelle/sign-ins/" + url.PathEscape(server.URL) + ".json"
	kept, before := w.read(signIn), w.snapshot()
	var signed struct{ Token string }
	w.must(json.Unmarshal([]byte(kept), &signed))

	p := w.prints("", "services")
	if p.code != 0 || p.err != "" {
		t.Errorf("it ends with %d and says %q", p.code, p.err)
	}
	var lines []string
	for line := range strings.Lines(p.out) {
		lines = append(lines, strings.Join(strings.Fields(line), " "))
	}
	if got, all := strings.Join(lines, "\n"), `satelle-server 2.4.1 on box-1
commit 4be1c02
started 2026-12-30 08:02:11
last heard 2026-12-30 09:17:21
database answers in 1.8 ms
errors 2 of GET /v1/head: SQLSTATE 57014
errors 7 of tell: status 503
satelle-hub 2.4.2
commit 77aa01f
started 2026-12-30 08:03:11
last heard 2026-12-30 09:17:21
database answers in 20.5 ms
errors none
satelle-server 2.3.0
commit not known
started not told
last heard 2026-12-30 07:02:11, silent, and the rest is what it said last
database answers
errors not told
satelle-hub answers in 3.1 ms
live data of trial: 3 events behind since 2026-12-30 09:02:11`; got != all {
		t.Errorf("it prints\n%s\nand not\n%s", got, all)
	}
	j := w.prints("", "services", "--json")
	var got cloud.Services
	if err := json.Unmarshal([]byte(j.out), &got); err != nil || j.code != 0 || j.err != "" || !reflect.DeepEqual(got, want) {
		t.Errorf("--json ends with %d %q %v and gives\n%s", j.code, j.err, err, j.out)
	}
	if signed.Token == "" || strings.Contains(p.out+j.out, signed.Token) {
		t.Error("the sign-in is printed, or was not found")
	}
	if w.read(signIn) != kept || w.snapshot() != before {
		t.Error("the command changed the sign-in or the factory")
	}
}

func TestTheCodeOfServicesSaysWhetherTheyDoWellOrCouldNotBeAsked(t *testing.T) {
	t.Parallel()
	w, server := joinedWorld(t)
	here, hub := copyOf(cloud.ServerName), copyOf(cloud.HubName)
	silent, blind := hub, hub
	silent.Silent, silent.Database = true, false
	blind.Database = false
	gone := here
	gone.Silent = true
	copies := func(all ...cloud.CopyStands) []cloud.CopyStands { return all }
	ends := func(what string, code int, cause string, prints bool) {
		t.Helper()
		for _, args := range [][]string{{"services"}, {"services", "--json"}} {
			p := w.prints("", args...)
			if p.code != code || (p.out != "") != prints || code == 3 && p.err != "satelle: "+cause+"\n" || !strings.Contains(p.err, cause) || code == 0 && p.err != "" {
				t.Errorf("%s: %q ends with %d, says %q and prints\n%s", what, args, p.code, p.err, p.out)
			}
		}
	}
	for what, c := range map[string]struct {
		said  cloud.Services
		code  int
		cause string
	}{
		"all is well":                         {cloud.Services{Copies: copies(here, hub), Hub: hubThat(true)}, 0, ""},
		"a replaced copy is silent":           {cloud.Services{Copies: copies(here, silent, hub), Hub: hubThat(true)}, 0, ""},
		"the server does the work of the hub": {cloud.Services{Copies: copies(here), Hub: cloud.HubStands{Own: true}}, 0, ""},
		"the live data is behind":             {cloud.Services{Copies: copies(here, hub), Hub: hubThat(true), LiveRows: cloud.LiveRows{Behind: 9}}, 0, ""},
		"no copy of the hub is heard":         {cloud.Services{Copies: copies(here, silent), Hub: hubThat(true)}, 3, "no copy of satelle-hub is heard"},
		"no copy of the server is heard":      {cloud.Services{Copies: copies(gone, hub), Hub: hubThat(true)}, 3, "no copy of satelle-server is heard"},
		"a copy has no database":              {cloud.Services{Copies: copies(here, hub, blind), Hub: hubThat(true)}, 3, "the database of satelle-hub does not answer"},
		"the hub does not answer":             {cloud.Services{Copies: copies(here, hub), Hub: hubThat(false)}, 3, "satelle-hub does not answer"},
	} {
		c.said.Factory = "trial"
		server.stands(&c.said)
		ends(what, c.code, c.cause, true)
	}

	server.mu.Lock()
	clear(server.hosts)
	server.mu.Unlock()
	ends("the sign-in is refused", 1, "the sign-in to "+server.URL+" is no longer good", false)
	server.Close()
	ends("the server is closed", 1, "satelle-server does not answer", false)
}

func TestAMachineThatCannotAskForTheServicesSaysWhyInOneLine(t *testing.T) {
	t.Parallel()
	alone := newWorld(t)
	earlier, server := joinedWorld(t)
	for want, w := range map[string]*world{
		"satelle: this factory has not joined a server, so there is none to ask\n":                     alone,
		"satelle: " + server.URL + " is of an earlier release, which cannot say how its services do\n": earlier,
	} {
		if p := w.prints("", "services"); p != (ending{"", want, 1}) {
			t.Errorf("it ends with %+v, and not with 1 and %q", p, want)
		}
	}
}
