package driver

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// Rule is the selection rule recorded with every agent.selected event
// (SPEC 8.2, appendix A.1).
const Rule = "suited to the task, risk allowed, not read-only at a tree-writing station, not cooling after an unavailable launch, installed, an agent principal with the station's role, under max_parallel; then the cheapest, then the least recently used, then by name"

// Candidate is one agent considered for a station and why it was dropped
// ("" for an eligible one).
type Candidate struct {
	Agent   string `json:"agent"`
	Dropped string `json:"dropped,omitempty"`
	Cost    string `json:"cost,omitempty"`
	// LastUsed is the sequence of the agent's last selection (0: never).
	LastUsed uint64 `json:"last_used,omitempty"`
	// Until is when a cooling agent's cooling ends (RFC 3339).
	Until string `json:"until,omitempty"`
}

// Selection is the agent.selected evidence.
type Selection struct {
	Station    string      `json:"station"`
	Task       string      `json:"task,omitempty"`
	Risk       string      `json:"risk,omitempty"`
	Pinned     string      `json:"pinned,omitempty"`
	Candidates []Candidate `json:"candidates"`
	Chosen     string      `json:"chosen,omitempty"`
	// Principal is the principal the chosen agent claims as
	// (kernel.AgentPrincipal).
	Principal string `json:"principal,omitempty"`
	Rule      string `json:"rule"`
	Why       string `json:"why"`
}

// Installed reports whether a launch command's program can run here.
func Installed(argv []string) bool {
	if len(argv) == 0 || argv[0] == "" {
		return false
	}
	if filepath.IsAbs(argv[0]) {
		info, err := os.Stat(argv[0])
		return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
	}
	_, err := exec.LookPath(argv[0])
	return err == nil
}

// Select chooses the agent for station st (SPEC 8.2): a pinned agent, or
// from the pool those suited to the task with max_risk at least the
// station's; each must be installed, have an agent principal with the
// station's role and be under its max_parallel (running counts live
// dispatched leases per agent); the cheapest wins, then the least recently
// used, then the first by name. The other-family rule is for judges and
// approvers only, so it does not apply here. An agent cooling after an
// unavailable launch (factory.State.Cooling, on this host now) is dropped
// as "unavailable until T (cause)". An empty choice is a wait.
func Select(p *kernel.Process, s *factory.State, station string, st kernel.Station, running map[string]int, installed func([]string) bool) Selection {
	host, _ := os.Hostname()
	return SelectCooling(p, s, station, st, running, installed, s.Cooling(host, time.Now()))
}

// SelectCooling is Select with the agents cooling given (agent -> the
// unavailable record it cools under).
func SelectCooling(p *kernel.Process, s *factory.State, station string, st kernel.Station, running map[string]int, installed func([]string) bool, cooling map[string]factory.Unavailable) Selection {
	sel := Selection{Station: station, Task: st.Task, Risk: st.Risk, Pinned: st.Agent, Rule: Rule, Candidates: []Candidate{}}
	last := lastSelected(s)
	names := slices.Sorted(func(yield func(string) bool) {
		for name := range p.Agents {
			if !yield(name) {
				return
			}
		}
	})
	if st.Agent != "" {
		names = []string{st.Agent}
	}
	var eligible []Candidate
	for _, name := range names {
		a, declared := p.Agents[name]
		c := Candidate{Agent: name, Cost: cmpOr(a.Cost, "medium"), LastUsed: last[name]}
		id, hasPrincipal := kernel.AgentPrincipal(s.Authority, name)
		switch {
		case !declared:
			c.Dropped = "not declared in agents.toml"
		case a.Suits(st) != "":
			c.Dropped = a.Suits(st)
		case cooling[name].Agent != "":
			c.Until = cooling[name].Until
			c.Dropped = fmt.Sprintf("unavailable until %s (%s)", c.Until, cooling[name].Cause)
		case !installed(a.Launch):
			c.Dropped = fmt.Sprintf("not installed (%s not found)", firstOr(a.Launch, "no launch command"))
		case !hasPrincipal:
			c.Dropped = fmt.Sprintf("no agent principal %q (satelle principal add %s --kind agent)", name, name)
		case st.Role != "" && kernel.Require(s.Authority, id, st.Role) != nil:
			c.Dropped = fmt.Sprintf("principal %q lacks role %s", id, st.Role)
		case a.MaxParallel > 0 && running[name] >= a.MaxParallel:
			c.Dropped = fmt.Sprintf("%s %d", droppedBusy, a.MaxParallel)
		default:
			eligible = append(eligible, c)
		}
		sel.Candidates = append(sel.Candidates, c)
	}
	if len(eligible) == 0 {
		var why []string
		for _, c := range sel.Candidates {
			why = append(why, c.Agent+": "+c.Dropped)
		}
		if len(why) == 0 {
			why = []string{fmt.Sprintf("no agent is declared for task %q", st.Task)}
		}
		sel.Why = "no eligible agent (" + strings.Join(why, "; ") + ")"
		return sel
	}
	slices.SortStableFunc(eligible, func(x, y Candidate) int {
		if d := kernel.Level(x.Cost, "medium") - kernel.Level(y.Cost, "medium"); d != 0 {
			return d
		}
		switch {
		case x.LastUsed < y.LastUsed:
			return -1
		case x.LastUsed > y.LastUsed:
			return 1
		}
		return strings.Compare(x.Agent, y.Agent)
	})
	best := eligible[0]
	sel.Chosen = best.Agent
	sel.Principal, _ = kernel.AgentPrincipal(s.Authority, best.Agent)
	switch {
	case st.Agent != "":
		sel.Why = "pinned by the station"
	case len(eligible) == 1:
		sel.Why = "the only eligible agent"
	default:
		sel.Why = fmt.Sprintf("cheapest eligible (cost %s), then least recently used, of %d eligible", best.Cost, len(eligible))
	}
	return sel
}

// lastSelected maps each agent to the sequence of its last selection.
func lastSelected(s *factory.State) map[string]uint64 {
	out := map[string]uint64{}
	for _, e := range s.Events {
		if e.Operation != factory.OpSelected {
			continue
		}
		var ev struct{ Chosen string }
		if json.Unmarshal([]byte(e.Evidence), &ev) == nil && ev.Chosen != "" {
			out[ev.Chosen] = e.Sequence
		}
	}
	return out
}

func cmpOr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func firstOr(argv []string, def string) string {
	if len(argv) == 0 || argv[0] == "" {
		return def
	}
	return argv[0]
}

// droppedBusy begins the reason of an agent dropped because it runs as
// many sessions as it may: it is available, only busy.
const droppedBusy = "at max_parallel"

// Unavailable reports whether a selection with no choice dropped an agent
// that is cooling after an unavailable launch and no suited agent that is
// merely busy (at max_parallel), with the earliest end of such cooling:
// the item then waits for a reset (driver.wait cause quota). An item whose
// suited agent is busy waits for it as any queued item does.
func (sel Selection) Unavailable() (string, bool) {
	earliest := ""
	for _, c := range sel.Candidates {
		if strings.HasPrefix(c.Dropped, droppedBusy) {
			return "", false
		}
		if c.Until != "" && (earliest == "" || c.Until < earliest) {
			earliest = c.Until
		}
	}
	return earliest, sel.Chosen == "" && earliest != ""
}
