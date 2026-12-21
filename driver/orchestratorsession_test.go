package driver

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"net/http/httptest"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

func TestAC4WithNoPersonSessionTheHubAllocatesTheOrchestratorRoleToAWorkerUntilAPersonSessionIsLive(t *testing.T) {
	t.Setenv("SATELLE_TOKEN_FILE", "")
	f, err := factory.InitOwned(testutil.TempDir(t), "press", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "worker-a", kernel.Principal{Roles: []string{factory.DriverRole}}); err != nil {
		t.Fatal(err)
	}
	applyProcess(t, f, reconcileProcess(3), revA)
	story, err := f.NewStory("bob", factory.StoryFile{Title: "held by the worker's orchestrator"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(hub.NewHandler(f))
	t.Cleanup(srv.Close)
	token, err := hub.AddToken(f, "bob", "worker-a")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(testutil.TempDir(t), "runtime")
	if err := replica.Join(t.Context(), dir, srv.URL, token); err != nil {
		t.Fatal(err)
	}
	joined, err := replica.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	joined.Timeout = time.Minute
	joined.SetBatchEvery(time.Nanosecond)
	limit := 2
	if err := joined.ReportDriver("worker-a", factory.DriverClaim{Host: "host-a", Version: "v2.0.0", MaxParallel: &limit}); err != nil {
		t.Fatal(err)
	}
	if err := joined.Sync(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	control := testutil.TempDir(t)
	envOut := filepath.Join(testutil.TempDir(t), "env")
	var log strings.Builder
	d := &Driver{Factory: joined, Actor: "worker-a", Host: "host-a", Control: control, Log: &log, AllocateOrchestrator: true,
		LaunchOrchestrator: func(dir string, env []string, _ *policy.Policy) (*exec.Cmd, error) {
			return exec.Command("sh", "-c", "env > "+envOut+"; exec sleep 600"), nil
		}}
	sweep := func() *factory.State {
		t.Helper()
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		d.sweepOrchestrators(sweepStep{State: s, Primary: true})
		s, err = f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := sweep()
	a := s.OrchestratorAllocation
	if a == nil || a.Host != "host-a" || a.Worker != "worker-a" {
		t.Fatalf("AC4: the sweep allocated %+v\n%s", a, log.String())
	}
	allocated := false
	for _, e := range s.Events {
		allocated = allocated || e.Operation == factory.OpOrchestratorAllocate && e.Subject == "host-a" && e.Actor == "worker-a"
	}
	if !allocated {
		t.Fatal("AC4: the allocation is not recorded")
	}
	principal := factory.OrchestratorPrincipal("worker-a", "host-a", "worker")
	if o := s.Orchestrators[principal]; o == nil || o.Worker != "worker-a" || o.Host != "host-a" {
		t.Fatalf("AC4: the worker opened no orchestrator session: %+v\n%s", s.Orchestrators, log.String())
	}
	if !d.orchestrating() {
		t.Fatal("AC4: the worker does not hold the orchestrator role")
	}
	var env string
	for range 100 {
		b, _ := os.ReadFile(envOut)
		if env = string(b); strings.Contains(env, "SATELLE_TOKEN_FILE=") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(env, "SATELLE_ORCHESTRATOR="+principal+"\n") || !strings.Contains(env, "SATELLE_TOKEN_FILE="+d.orchestratorCredential()+"\n") {
		t.Fatalf("AC4: the orchestrator session runs with:\n%s", env)
	}
	session, err := replica.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	session.UseCredential(d.orchestratorCredential(), principal)
	if err := session.Park(principal, story.ID, "the worker's orchestrator holds it"); err != nil {
		t.Fatalf("AC4: the worker's orchestrator session cannot act: %v", err)
	}
	s, _ = f.Snapshot()
	if last := s.Events[len(s.Events)-1]; last.Operation != factory.OpPark || last.Actor != principal || last.Host != "host-a" {
		t.Fatalf("AC4: park recorded by %s on %s", last.Actor, last.Host)
	}
	if _, err := f.OpenOrchestrator("bob", factory.OrchestratorOpen{Host: "laptop", Session: "sess-1"}); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if s.OrchestratorAllocation != nil || s.Events[len(s.Events)-1].Operation != factory.OpOrchestratorRelease {
		t.Fatalf("AC4: a person's session did not end the allocation: %+v", s.OrchestratorAllocation)
	}
	s = sweep()
	if d.orchestrating() {
		t.Fatalf("AC4: the worker still holds the orchestrator role\n%s", log.String())
	}
	if s.Orchestrators[principal] != nil || s.OrchestratorAllocation != nil {
		t.Fatalf("AC4: the worker's orchestrator session is left: %+v", s.Orchestrators)
	}
	if _, err := os.Stat(d.orchestratorCredential()); err == nil {
		t.Fatal("AC4: the worker kept its orchestrator credential")
	}
	if !strings.Contains(log.String(), "this host works stories again") {
		t.Fatalf("AC4: the worker does not return to working stories:\n%s", log.String())
	}
	if err := session.Park(principal, story.ID, "again"); err == nil {
		t.Fatal("AC4: the ended session's credential still acts")
	}
}
