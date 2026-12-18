package hub_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

func localHub(t *testing.T) (hub.Server, *factory.Factory) {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "robot", kernel.Principal{Roles: []string{factory.IntakeRole}}); err != nil {
		t.Fatal(err)
	}
	return hub.Server{Factory: f}, f
}

func sequence(t *testing.T, f *factory.Factory) uint64 {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s.Sequence
}

func story(title string) hub.Command {
	return hub.Command{Op: "story.new", Story: &factory.StoryFile{Title: title, Source: "-", Body: "## Intent\n\n" + title}}
}

func TestLocalRechecksTheCallerInsideTheGuardAC8(t *testing.T) {
	h, f := localHub(t)
	before := sequence(t, f)
	revoked := errors.New("session revoked")
	checks := 0
	live := func() error {
		checks++
		return revoked
	}
	_, err := h.Local(context.Background(), hub.Caller{Principal: "bob", Live: live}, story("Revoked in between"))
	if !errors.Is(err, revoked) || checks == 0 || sequence(t, f) != before {
		t.Fatalf("AC8: a caller revoked by the guard: %v, %d checks, sequence %d -> %d", err, checks, before, sequence(t, f))
	}
	if _, err := h.Local(context.Background(), hub.Caller{Principal: "bob"}, story("No live check")); err == nil || sequence(t, f) != before {
		t.Fatalf("AC8: a caller without a live check: %v", err)
	}
}

func TestLocalRecordsThePersonHostAndSessionAC9(t *testing.T) {
	h, f := localHub(t)
	r, err := h.Local(context.Background(), hub.Caller{Principal: "bob", Origin: factory.Origin{Host: "web", Session: "web-1234"},
		Live: func() error { return nil }}, story("Attributed"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	e := s.Events[len(s.Events)-1]
	if e.Operation != "story.new" || e.Subject != r.ID || e.Actor != "bob" || e.ActorKind != ledger.KindPerson || e.Host != "web" || e.Session != "web-1234" {
		t.Fatalf("AC9: %+v", e)
	}
	if got := s.Items[r.ID].Fields["intent"]; got != "Attributed" {
		t.Fatalf("AC1: the hub did not derive the sections from Body: %q", got)
	}
}

func TestLocalRefusesAgentsAndOtherCommandsAC6(t *testing.T) {
	h, f := localHub(t)
	before := sequence(t, f)
	live := func() error { return nil }
	if _, err := h.Local(context.Background(), hub.Caller{Principal: "robot", Live: live}, story("Agent")); !errors.Is(err, hub.ErrNotPerson) {
		t.Fatalf("AC6: an agent's page command: %v", err)
	}
	for _, op := range []string{"story.cancel", "story.done", "policy.apply", "claim"} {
		if _, err := h.Local(context.Background(), hub.Caller{Principal: "bob", Live: live}, hub.Command{Op: op, Item: "sto_00000000"}); err == nil || !strings.Contains(err.Error(), "not a command a page applies") {
			t.Fatalf("AC10: %s from a page: %v", op, err)
		}
	}
	if sequence(t, f) != before {
		t.Fatal("a refused page command wrote to the ledger")
	}
}

func TestLocalRefusesAPersonWithoutTheCallersRolesAC3(t *testing.T) {
	h, f := localHub(t)
	if err := f.AddPrincipal("bob", "carol", kernel.Principal{Person: true, Roles: []string{"reviewer"}}); err != nil {
		t.Fatal(err)
	}
	r, err := h.Local(context.Background(), hub.Caller{Principal: "bob", Live: func() error { return nil }}, story("To park"))
	if err != nil {
		t.Fatal(err)
	}
	before := sequence(t, f)
	carol := hub.Caller{Principal: "carol", Live: func() error { return nil }, Roles: []string{factory.OrchestratorRole, "operator"}}
	for _, op := range []string{factory.OpPark, factory.OpUnpark} {
		_, err := h.Local(context.Background(), carol, hub.Command{Op: op, Item: r.ID, Evidence: "mine"})
		if err == nil || !strings.Contains(err.Error(), `principal "carol" lacks role orchestrator or operator, which `+op+" needs") {
			t.Errorf("AC3: carol's %s: %v", op, err)
		}
	}
	if sequence(t, f) != before {
		t.Fatal("AC3: a refused page command wrote to the ledger")
	}
	bob := hub.Caller{Principal: "bob", Live: func() error { return nil }, Roles: []string{factory.OrchestratorRole, "operator"}}
	if _, err := h.Local(context.Background(), bob, hub.Command{Op: factory.OpPark, Item: r.ID, Evidence: "held back"}); err != nil {
		t.Fatalf("AC2: the owner's park: %v", err)
	}
	if s, _ := f.Snapshot(); !s.Items[r.ID].ParkedInInbox() {
		t.Errorf("AC2: the story is not parked: %+v", s.Items[r.ID])
	}
}
