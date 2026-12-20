package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func staleRequestsRepo(t *testing.T) (requestsFixture, []string) {
	t.Helper()
	owner, err := localOwner()
	if err != nil {
		t.Skip("no OS user:", err)
	}
	repo := testutil.TempDir(t)
	runtime := filepath.Join(repo, ".satelle", "runtime")
	if err := os.MkdirAll(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".satelle", "satelle.toml"), []byte("name = \"app\"\n[members.self]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := factory.InitOwned(runtime, "app", owner)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal(owner.Name, "claude", kernel.Principal{Roles: []string{"intake"}}); err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog",
		Stations: map[string]kernel.Station{"backlog": {Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy(owner.Name, "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Members = map[string]kernel.Member{"self": {}}
		p.Flow = &kernel.FlowSettings{StaleAfter: "7d"}
		p.Policies = map[string]struct {
			Mode, Role string
			Version    int
		}{"choose": {Mode: "decision", Role: factory.OwnerRole, Version: 1}}
		return p, strings.Repeat("d5", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	raised := time.Now().Add(-10 * 24 * time.Hour)
	f.EventClock = func() time.Time { return raised }
	var ids []string
	for _, title := range []string{"one", "two"} {
		r, err := f.NewStory("claude", factory.StoryFile{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	f.EventClock = nil
	for _, k := range []string{"SATELLE_ITEM", "SATELLE_EPOCH", principalEnv} {
		t.Setenv(k, "")
	}
	return requestsFixture{f: f, repo: repo, owner: owner.Name, g: globals{dir: f.Dir}}, ids
}

func TestAC2OpeningTheStaleRequestKeepsEveryStoryListedWithOneAct(t *testing.T) {
	x, ids := staleRequestsRepo(t)
	req, wrote, err := x.f.RaiseStaleBacklog("satelle")
	if err != nil || !wrote {
		t.Fatalf("AC2: %v %v", wrote, err)
	}
	v := x.approve(t, req, 'a')
	s := x.state(t)
	if !s.Items[req].Done || s.Items[req].Andon.Answer != factory.StaleKeep {
		t.Fatalf("AC2: %q %+v", v.Notice, s.Items[req].Andon)
	}
	acted := x.acted(t, req)
	if len(acted) != 1 || !acted[0].OK || len(acted[0].Events) != len(ids) {
		t.Fatalf("AC2: %+v", acted)
	}
	for _, e := range acted[0].Events {
		if e.Op != factory.OpStoryKept || !slices.Contains(ids, e.Subject) {
			t.Fatalf("AC2: %+v", acted[0].Events)
		}
	}
	if got := s.StaleUnstarted(time.Now()); len(got) != 0 {
		t.Fatalf("AC2: kept stories still stale: %+v", got)
	}
}

func TestAC2OpeningTheStaleRequestArchivesEveryStoryListedWithOneAct(t *testing.T) {
	x, ids := staleRequestsRepo(t)
	req, _, err := x.f.RaiseStaleBacklog("satelle")
	if err != nil {
		t.Fatal(err)
	}
	v := x.approve(t, req, 'o', 'a')
	s := x.state(t)
	if !s.Items[req].Done || s.Items[req].Andon.Answer != factory.StaleArchive || !strings.Contains(v.Notice, "archived") {
		t.Fatalf("AC2: %q %+v", v.Notice, s.Items[req].Andon)
	}
	for _, id := range ids {
		if s.Items[id].Finished() != "cancelled" {
			t.Fatalf("AC2: %s is %q", id, s.Items[id].Finished())
		}
	}
}

func TestAC2StoryStaleIsAPersonsActOutsideALease(t *testing.T) {
	x, ids := staleRequestsRepo(t)
	t.Setenv("SATELLE_ITEM", ids[0])
	if err := storyStale([]string{"archive", "--why", "in a session", ids[0]}, x.g); err == nil {
		t.Fatal("AC2: story stale ran inside a lease")
	}
	t.Setenv("SATELLE_ITEM", "")
	for _, args := range [][]string{{}, {"drop", "--why", "x", ids[0]}, {"keep", ids[0]}, {"keep", "--why", "x"}} {
		if err := storyStale(args, x.g); err == nil {
			t.Fatalf("AC2: story stale %q was taken", args)
		}
	}
}
