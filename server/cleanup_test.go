package server_test

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

const cleanupLanded = "0123456789abcdef0123456789abcdef01234567"

func forge(t *testing.T, data, id, op, station string, change func(s *factory.State)) {
	t.Helper()
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	head := factory.HeadOf(s.Events)
	change(s)
	e := ledger.Event{Sequence: head.Seq + 1, Prev: head.Hash, At: time.Now().UTC().Format(time.RFC3339Nano), Actor: "satelle", ActorKind: ledger.KindSatelle,
		Host: "nuc", Session: "sess-forge", Operation: op, Subject: id, Station: station, Evidence: `{"cause":"forged"}`}
	e.Hash = ledger.HashOf(e)
	s.Events = append(s.Events, e)
	s.Sequence = e.Sequence
	if err := factory.NewFileStore(data).Commit(head, s.Events[head.Seq:], factory.Sealed(s)); err != nil {
		t.Fatal(err)
	}
}

func cleanupFixtures(t *testing.T, e *env, data string) (story, held, candidate, request string) {
	t.Helper()
	token := e.writeToken(bob.Subject)
	story = e.confirmed(token, createArgs("Cancelled over MCP", "satelle-2", goodSections()))["id"].(string)
	held = e.confirmed(token, createArgs("Resumed over MCP", "satelle-2", goodSections()))["id"].(string)
	forge(t, data, held, factory.OpHold, "code", func(s *factory.State) {
		s.Items[held].Hold = &factory.Hold{Station: "code", Obligation: factory.ResumeAbandoned, Evidence: `{"cause":"abandoned"}`}
	})
	candidate, request = "cnd_0000e001", "req_0000e001"
	forge(t, data, candidate, factory.OpHold, "deploy", func(s *factory.State) {
		s.Items[candidate] = &factory.Item{ID: candidate, Kind: "candidate", Member: "satelle-2", Workflow: "release", Station: "deploy",
			Train: &factory.Train{Stories: []string{}, Revision: cleanupLanded, Landed: cleanupLanded},
			Hold:  &factory.Hold{Station: "deploy", Obligation: "post-land", Evidence: `{"cause":"post-land"}`}}
	})
	forge(t, data, request, "request.new", "", func(s *factory.State) {
		s.Items[request] = &factory.Item{ID: request, Kind: factory.RequestKind, Fields: map[string]string{"title": "stopped"}, Andon: &factory.Andon{
			Kind: "action", Question: "stopped", Asker: "satelle", Status: "forwarded", Verdict: "forward", Screener: "unscreened",
			Cause: factory.FactoryStoppedCause + ":2026-12-20T10:00:00Z"}}
	})
	return story, held, candidate, request
}

func cleanupEnv(t *testing.T) (*env, string) {
	t.Helper()
	data := volume(t)
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	p := actionProcess(twoMembers())
	delivery := p.Workflows["delivery"]
	code := delivery.Stations["code"]
	code.Failure = "backlog"
	delivery.Stations["code"] = code
	p.Workflows["delivery"] = delivery
	p.Workflows["release"] = kernel.Flow{Name: "release", Kind: "candidate", Prefix: "cnd", Version: 1, Start: "gather", Stations: map[string]kernel.Station{
		"gather":  {Action: "select", Select: kernel.Selection{Kind: factory.StoryKind, Station: "done", Max: 1}, Next: "deploy"},
		"deploy":  {Action: "run", Command: "deploy", Next: "shipped"},
		"shipped": {Terminal: true}}}
	source := func(kernel.Authority, string) (kernel.Process, string, error) { return p, policyRev, nil }
	if _, err := f.ApplyPolicy("bob", "", source); err != nil {
		t.Fatal(err)
	}
	for name, pr := range map[string]kernel.Principal{
		"orc":   {Person: true, Roles: []string{factory.OrchestratorRole}},
		"olive": {Person: true, Roles: []string{factory.OperatorRole}},
	} {
		if err := f.AddPrincipal("bob", name, pr); err != nil {
			t.Fatal(err)
		}
	}
	e := newEnv(t, data, nil)
	e.bind(bob, "bob")
	e.bind(carol, "carol")
	e.bind(orca, "orc")
	e.bind(olive, "olive")
	return e, data
}

var orca = oidctest.Identity{Subject: "sub-orca", Email: "orca@example.com", EmailVerified: true}

func TestMCPCleanupToolsDoWhatTheCommandLineDoesAC4(t *testing.T) {
	e, data := cleanupEnv(t)
	story, held, candidate, request := cleanupFixtures(t, e, data)
	carolToken, bobToken := e.writeToken(carol.Subject), e.writeToken(bob.Subject)
	calls := map[string]map[string]any{
		"cancel_story":    scheduleArgs(story, "duplicate"),
		"resume_story":    scheduleArgs(held, "the agent is back"),
		"close_candidate": scheduleArgs(candidate, "the change is already live"),
		"close_request":   scheduleArgs(request, "hub commands succeed again"),
	}
	before := snapshot(t, data).Sequence
	for tool, args := range calls {
		v, isError := e.tool(carolToken, tool, args)
		if msg, _ := v["error"].(string); !isError || !strings.Contains(msg, "lacks role orchestrator or operator") {
			t.Errorf("AC4: carol's %s was not refused by role: %v", tool, v)
		}
		for name, bad := range map[string]map[string]any{
			"no why":      {"factory": readFactory, "id": args["id"]},
			"no id":       {"factory": readFactory, "why": "x"},
			"unknown arg": {"factory": readFactory, "id": args["id"], "why": "x", "tags": []string{"a"}},
		} {
			if v, isError := e.tool(bobToken, tool, bad); !isError {
				t.Errorf("AC4: %s %s: %v", tool, name, v)
			}
		}
	}
	if snapshot(t, data).Sequence != before {
		t.Fatal("AC4: a refused call wrote to the ledger")
	}

	e.ok(bobToken, "cancel_story", calls["cancel_story"])
	if it, ev := snapshot(t, data).Items[story], lastOpOf(t, data, story, factory.OpStoryCancel); !it.Cancelled || ev.Actor != "bob" || !strings.Contains(ev.Evidence, `"why":"duplicate"`) {
		t.Errorf("AC4 cancel_story: %+v %+v", it, ev)
	}
	e.ok(bobToken, "resume_story", calls["resume_story"])
	if it, ev := snapshot(t, data).Items[held], lastOpOf(t, data, held, factory.OpResume); it.Hold != nil || ev.Actor != "bob" || !strings.Contains(ev.Evidence, "the agent is back") {
		t.Errorf("AC4 resume_story: %+v %+v", it.Hold, ev)
	}
	e.ok(bobToken, "close_candidate", calls["close_candidate"])
	if it, ev := snapshot(t, data).Items[candidate], lastOpOf(t, data, candidate, factory.OpCandidateClosed); !it.Done || it.Hold != nil || it.Train.Landed != cleanupLanded || ev.Actor != "bob" || !strings.Contains(ev.Evidence, "the change is already live") {
		t.Errorf("AC4 close_candidate: %+v %+v", it, ev)
	}
	e.ok(bobToken, "close_request", calls["close_request"])
	if it, ev := snapshot(t, data).Items[request], lastOpOf(t, data, request, factory.OpRequestClosed); !it.Done || it.Andon.Status != factory.RequestClosed || ev.Actor != "bob" || !strings.Contains(ev.Evidence, "hub commands succeed again") {
		t.Errorf("AC4 close_request: %+v %+v", it.Andon, ev)
	}
}

func TestMCPCleanupToolsServeTheOrchestratorAndAnOperatorAC4(t *testing.T) {
	e, data := cleanupEnv(t)
	story, held, candidate, request := cleanupFixtures(t, e, data)
	successor := e.confirmed(e.writeToken(bob.Subject), createArgs("Supersedes over MCP", "satelle-2", goodSections()))["id"].(string)
	orc, operator := e.writeToken(orca.Subject), e.writeToken(olive.Subject)

	cancel := scheduleArgs(story, "replaced")
	cancel["superseded_by"] = successor
	e.ok(orc, "cancel_story", cancel)
	if it, ev := snapshot(t, data).Items[story], lastOpOf(t, data, story, factory.OpStoryCancel); !it.Cancelled || it.SupersededBy != successor || ev.Actor != "orc" ||
		!strings.Contains(ev.Evidence, `"superseded_by":"`+successor+`"`) {
		t.Errorf("AC4 the orchestrator's cancel_story with superseded_by: %+v %+v", it, ev)
	}
	e.ok(orc, "close_candidate", scheduleArgs(candidate, "the change is already live"))
	if it, ev := snapshot(t, data).Items[candidate], lastOpOf(t, data, candidate, factory.OpCandidateClosed); !it.Done || it.Hold != nil || ev.Actor != "orc" {
		t.Errorf("AC4 the orchestrator's close_candidate: %+v %+v", it, ev)
	}

	resume := scheduleArgs(held, "start over")
	resume["return"] = true
	e.ok(operator, "resume_story", resume)
	if it, ev := snapshot(t, data).Items[held], lastOpOf(t, data, held, factory.OpResume); it.Hold != nil || it.Station != "backlog" || ev.Actor != "olive" ||
		!strings.Contains(ev.Evidence, `"to":"backlog"`) {
		t.Errorf("AC4 the operator's resume_story with return: station %s hold %+v %+v", it.Station, it.Hold, ev)
	}
	e.ok(operator, "close_request", scheduleArgs(request, "hub commands succeed again"))
	if it, ev := snapshot(t, data).Items[request], lastOpOf(t, data, request, factory.OpRequestClosed); !it.Done || ev.Actor != "olive" {
		t.Errorf("AC4 the operator's close_request: %+v %+v", it.Andon, ev)
	}
}
