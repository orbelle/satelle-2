package frame

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// Availability states of an agent (Agent.State, SPEC 22.3 decision 5).
const (
	AgentAvailable = "available"
	AgentCooling   = "cooling"
	AgentBackup    = "backup"
	AgentMissing   = "missing"
)

// Agent is one agent's availability: available; cooling until Until
// after an unavailable launch, with its cause; or in use as a backup for
// the agents InsteadOf names, serving Items. Recovering marks an available
// agent whose cooling has passed and that has not proved available since:
// its probe runs before it is offered work, or its next real launch is the
// test. Spend is its declared spend ("paid").
type Agent struct {
	Agent      string   `json:"agent"`
	State      string   `json:"state"`
	Until      string   `json:"until,omitempty"`
	Cause      string   `json:"cause,omitempty"`
	Scope      string   `json:"scope,omitempty"`
	InsteadOf  []string `json:"instead_of,omitempty"`
	Items      []string `json:"items,omitempty"`
	Spend      string   `json:"spend,omitempty"`
	Recovering bool     `json:"recovering,omitempty"`
}

// agents folds each agent's availability, as seen from host at the
// frame's time: every declared agent (set.Agents), every agent the ledger
// recorded unavailable or recovered, and every backup in use, by name. A
// cooling agent shows as cooling even while a session of it still runs.
func agents(s *factory.State, set Settings, backups []Backup) []Agent {
	cooling := s.Cooling(set.Host, set.Now)
	recovering := s.Recovering(set.Host, set.Now)
	names := map[string]bool{}
	for name := range set.Agents {
		names[name] = true
	}
	for _, e := range s.PinnedEvents(factory.OpUnavailable, factory.OpJudgeUnavailable, factory.OpRecovered) {
		switch e.Operation {
		case factory.OpUnavailable, factory.OpJudgeUnavailable:
			if u, ok := factory.UnavailableOf(e); ok && factory.Cools(u.Cause) {
				names[u.Agent] = true
			}
		case factory.OpRecovered:
			var r factory.Recovered
			if json.Unmarshal([]byte(e.Evidence), &r) == nil && r.Agent != "" {
				names[r.Agent] = true
			}
		}
	}
	for _, b := range backups {
		names[b.Agent] = true
	}
	var out []Agent
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for n := range names {
			if !yield(n) {
				return
			}
		}
	}) {
		a := Agent{Agent: name, State: AgentAvailable, Spend: set.Agents[name].Spend}
		for _, b := range backups {
			if b.Agent != name {
				continue
			}
			a.State = AgentBackup
			if !slices.Contains(a.InsteadOf, b.InsteadOf) {
				a.InsteadOf = append(a.InsteadOf, b.InsteadOf)
			}
			if !slices.Contains(a.Items, b.Item) {
				a.Items = append(a.Items, b.Item)
			}
			a.Spend = cmpOr(a.Spend, b.Spend)
		}
		if u, ok := cooling[name]; ok {
			a.State, a.Until, a.Cause, a.Scope = AgentCooling, u.Until, u.Cause, u.Scope
		} else if u, ok := recovering[name]; ok && a.State == AgentAvailable {
			a.Recovering, a.Cause = true, u.Cause
		}
		out = append(out, a)
	}
	return out
}

func HostAgents(s *factory.State, declared map[string]kernel.Agent, host string, now time.Time) []Agent {
	return agents(s, Settings{Agents: declared, Host: host, Now: now}, nil)
}

func cmpOr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func AgentsReported(rs []factory.ReportedAgent) []Agent {
	out := []Agent{}
	for _, r := range rs {
		out = append(out, Agent{Agent: r.Agent, State: r.Availability, Until: r.Until, Cause: r.Cause, InsteadOf: r.InsteadOf,
			Items: r.Items, Spend: r.Spend, Recovering: r.Recovering})
	}
	return out
}

func ReportAgents(as []Agent) []factory.ReportedAgent {
	out := []factory.ReportedAgent{}
	for _, a := range as {
		out = append(out, factory.ReportedAgent{Agent: a.Agent, Availability: a.State, Until: a.Until, Cause: a.Cause, InsteadOf: a.InsteadOf,
			Items: a.Items, Spend: a.Spend, Recovering: a.Recovering})
	}
	return out
}
