package frame

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

func unavailableEvent(seq uint64, u factory.Unavailable) factory.Event {
	b, _ := json.Marshal(u)
	return factory.Event{Sequence: seq, Operation: factory.OpUnavailable, Evidence: string(b), Host: u.Host}
}

// AC5 (story sto_3074b2b2): satelle status --json (the frame) shows each
// agent as available, cooling until T with its cause, or in use as a
// backup for another agent with the items it serves; an agent whose
// cooling has passed and that has not proved available since shows as
// available and recovering; a host-scoped cooling shows only on its host.
func TestEachAgentShowsItsAvailability(t *testing.T) {
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	until := now.Add(time.Hour).Format(time.RFC3339)
	lease := now.Add(time.Hour).UnixMilli()
	s := &factory.State{Blank: true, Items: map[string]*factory.Item{
		"sto_a": {ID: "sto_a", Kind: "story", Station: "code", Lease: &factory.Lease{Owner: "claude-api", Until: lease, Dispatched: true}},
		"sto_b": {ID: "sto_b", Kind: "story", Station: "code", Lease: &factory.Lease{Owner: "claude-api", Until: lease, Dispatched: true}},
	}, Events: []factory.Event{
		{Sequence: 1, Subject: "sto_a", Operation: "story.new", Actor: "bob"},
		{Sequence: 2, Subject: "sto_b", Operation: "story.new", Actor: "bob"},
		unavailableEvent(3, factory.Unavailable{Agent: "claude", Cause: kernel.CauseQuota, Until: until, Scope: factory.ScopeFactory, Host: "nuc"}),
		unavailableEvent(4, factory.Unavailable{Agent: "gemini", Cause: kernel.CauseExpired, Until: now.Add(-time.Minute).Format(time.RFC3339), Scope: factory.ScopeHost, Host: "nuc"}),
		unavailableEvent(5, factory.Unavailable{Agent: "grok", Cause: kernel.CauseExpired, Until: until, Scope: factory.ScopeHost, Host: "other"}),
		{Sequence: 6, Subject: "sto_a", Operation: factory.OpSelected, Station: "code",
			Evidence: `{"chosen":"claude-api","principal":"claude-api","fallback":true,"instead_of":"claude","position":1,"spend":"paid"}`},
		{Sequence: 7, Subject: "sto_a", Operation: "claim", Station: "code", Actor: "claude-api", ActorKind: ledger.KindAgent, Host: "nuc"},
		{Sequence: 8, Subject: "sto_b", Operation: factory.OpSelected, Station: "code",
			Evidence: `{"chosen":"claude-api","principal":"claude-api","fallback":true,"instead_of":"claude","position":1,"spend":"paid"}`},
		{Sequence: 9, Subject: "sto_b", Operation: "claim", Station: "code", Actor: "claude-api", ActorKind: ledger.KindAgent, Host: "nuc"},
	}}
	declared := map[string]kernel.Agent{"claude": {}, "claude-api": {Spend: kernel.SpendPaid}, "gemini": {}, "gemini-grok": {}, "grok": {}}
	f := Build(s, Settings{Now: now, Host: "nuc", Agents: declared})
	want := []Agent{
		{Agent: "claude", State: AgentCooling, Until: until, Cause: "quota", Scope: factory.ScopeFactory},
		{Agent: "claude-api", State: AgentBackup, InsteadOf: []string{"claude"}, Items: []string{"sto_a", "sto_b"}, Spend: "paid"},
		{Agent: "gemini", State: AgentAvailable, Cause: "expired", Recovering: true},
		{Agent: "gemini-grok", State: AgentAvailable},
		{Agent: "grok", State: AgentAvailable},
	}
	got, _ := json.Marshal(f.Agents)
	exp, _ := json.Marshal(want)
	if string(got) != string(exp) {
		t.Fatalf("agents:\n got %s\nwant %s", got, exp)
	}
	out, err := json.Marshal(f)
	if err != nil || !strings.Contains(string(out), `{"agent":"claude","state":"cooling","until":"`+until+`","cause":"quota","scope":"factory"}`) ||
		!strings.Contains(string(out), `{"agent":"claude-api","state":"backup","instead_of":["claude"],"items":["sto_a","sto_b"],"spend":"paid"}`) {
		t.Fatalf("status --json: %s %v", out, err)
	}
	// On grok's host it cools; with no declarations (a hub's frame) the
	// ledger's agents are still listed.
	f = Build(s, Settings{Now: now, Host: "other"})
	states := map[string]string{}
	for _, a := range f.Agents {
		states[a.Agent] = a.State
	}
	if states["grok"] != AgentCooling || states["claude"] != AgentCooling || states["claude-api"] != AgentBackup || len(states) != 4 {
		t.Fatalf("from another host: %+v", f.Agents)
	}
	// agent.recovered ends gemini's recovery.
	s.Events = append(s.Events, factory.Event{Sequence: 10, Operation: factory.OpRecovered, Host: "nuc",
		Evidence: `{"agent":"gemini","by":"probe","host":"nuc","exit":0}`})
	for _, a := range Build(s, Settings{Now: now, Host: "nuc"}).Agents {
		if a.Agent == "gemini" && (a.State != AgentAvailable || a.Recovering) {
			t.Fatalf("gemini after agent.recovered: %+v", a)
		}
	}
}
