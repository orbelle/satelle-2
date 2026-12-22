package web

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC3AWorkerSignedInWithItsTokenIsRegisteredOnTheFactoryPageAndClaimsStories(t *testing.T) {
	t.Setenv("SATELLE_TOKEN_FILE", "")
	f, err := factory.InitOwned(testutil.TempDir(t), "press", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	for name, roles := range map[string][]string{"worker-a": {factory.DriverRole}, "claude": {"developer"}} {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: roles}); err != nil {
			t.Fatal(err)
		}
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
		"code": {Role: "developer", Agent: "claude", Worktree: true, Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Members = map[string]kernel.Member{"self": {}}
		return p, strings.Repeat("e5", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	story, err := f.NewStory("bob", factory.StoryFile{Title: "for the worker"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", story.ID); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(hub.NewHandler(f))
	t.Cleanup(srv.Close)
	token, err := hub.AddToken(f, "bob", "worker-a")
	if err != nil {
		t.Fatal(err)
	}
	worker, err := hub.NewClient(srv.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	origin := factory.Origin{Host: "host-a"}
	capacity := 3
	report := factory.DriverClaim{Host: "host-a", Version: "v2.4.0", Commit: strings.Repeat("ab", 20), MaxParallel: &capacity}
	if _, err := worker.Command(t.Context(), hub.Command{Op: factory.OpDriverReport, Origin: origin, Driver: &report}); err != nil {
		t.Fatal(err)
	}
	reply, err := worker.Command(t.Context(), hub.Command{Op: factory.OpClaim, Origin: origin, Item: story.ID, For: "claude", Selection: `{"chosen":"claude"}`})
	if err != nil {
		t.Fatalf("AC3: the worker cannot claim the story: %v", err)
	}
	if reply.Result == nil || reply.Result.Item == nil {
		t.Fatalf("AC3: the claim answered %+v", reply)
	}
	claimed := reply.Result.Item
	if claimed.Lease == nil || claimed.Lease.Owner != "claude" || claimed.Lease.Dispatcher != "worker-a" || claimed.Lease.Host != "host-a" {
		t.Fatalf("AC3: the claim leased %+v", claimed.Lease)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	last := s.Events[len(s.Events)-1]
	if last.Operation != factory.OpClaim || last.Actor != "worker-a" || last.Host != "host-a" {
		t.Fatalf("AC3: the claim was recorded as %s by %s on %s", last.Operation, last.Actor, last.Host)
	}
	now := time.Now()
	view := FactoryOf("press", frame.Build(s, frame.Settings{Now: now}), now)
	if path := FactoryPath("press"); path != "/f/press" {
		t.Fatalf("AC3: the factory page is at %s", path)
	}
	workers := panel(t, renderFactory(t, view), "workers")
	for _, want := range []string{"<td class=\"name\">host-a</td>", "<td class=\"name\">v2.4.0</td>", " of 3</td>"} {
		if !strings.Contains(workers, want) {
			t.Errorf("AC3: the workers panel lacks %q:\n%s", want, workers)
		}
	}
}
