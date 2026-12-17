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
	"github.com/orbelle/satelle/v2/ledger"
)

// Rule is the selection rule recorded with every agent.selected event
// (SPEC 8.2, 22.3, appendix A.1).
const Rule = "suited to the task, max_risk at least the effective risk, not read-only at a tree-writing station, not cooling after an unavailable launch, installed, an agent principal with the station's role, under max_parallel; then the cheapest, then the least recently used, then by name; a cooling agent's declared backups stand in at its place, in order, each by the same rules and keeping a reviewer of another family"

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
	// InsteadOf names the cooling agent a backup was tried for, and
	// Position its place in that agent's backup list (from 1).
	InsteadOf string `json:"instead_of,omitempty"`
	Position  int    `json:"position,omitempty"`
	OverLimit bool   `json:"over_limit,omitempty"`
}

// Selection is the agent.selected evidence.
type Selection struct {
	Station string `json:"station"`
	Task    string `json:"task,omitempty"`
	// Risk is the effective risk the station was dispatched at (SPEC 22.3
	// decision 1): the station's, or higher. RiskFrom names the source that
	// set it (station, story, selection.risk[N], with " + rework" when
	// escalation raised it) and RiskParts every part considered.
	Risk       string            `json:"risk,omitempty"`
	RiskFrom   string            `json:"risk_from,omitempty"`
	RiskParts  []kernel.RiskPart `json:"risk_parts,omitempty"`
	Pinned     string            `json:"pinned,omitempty"`
	Candidates []Candidate       `json:"candidates"`
	Chosen     string            `json:"chosen,omitempty"`
	// Principal is the principal the chosen agent claims as
	// (kernel.AgentPrincipal).
	Principal string `json:"principal,omitempty"`
	// Fallback is set when the chosen agent is a declared backup standing
	// in for InsteadOf, which cools; Position is its place in InsteadOf's
	// backup list (SPEC 22.3 decision 3).
	Fallback  bool   `json:"fallback,omitempty"`
	InsteadOf string `json:"instead_of,omitempty"`
	Position  int    `json:"position,omitempty"`
	// Spend is the chosen agent's declared spend ("paid"), shown by status
	// and tui while it is in use.
	Spend string        `json:"spend,omitempty"`
	Start *kernel.Start `json:"start,omitempty"`
	Rule  string        `json:"rule"`
	Why   string        `json:"why"`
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
// as "unavailable until T (cause)", and its declared backups stand in at
// its place, in order (SPEC 22.3 decision 3). An empty choice is a wait.
func Select(p *kernel.Process, s *factory.State, station string, st kernel.Station, running map[string]int, installed func([]string) bool) Selection {
	host, _ := os.Hostname()
	return SelectCooling(p, s, station, st, running, installed, s.Cooling(host, time.Now()))
}

// SelectCooling is Select with the agents cooling given (agent -> the
// unavailable record it cools under). It knows no item, so a backup is
// not checked against the item's reviewers (SelectItem is).
func SelectCooling(p *kernel.Process, s *factory.State, station string, st kernel.Station, running map[string]int, installed func([]string) bool, cooling map[string]factory.Unavailable) Selection {
	return selectAgent(p, s, nil, station, st, running, installed, cooling, nil)
}

// SelectItem is SelectCooling for item it at its station st, at the
// item's effective risk (RiskFor, SPEC 22.3 decision 1): it records the
// effective risk and its parts on the selection and returns the station
// with its risk set to the effective risk, for the dispatch and its
// prompt. A pinned agent stands; one whose max_risk is below the effective
// risk is dropped, so the selection is a wait naming that reason. A backup
// of a family new to the item must leave every review roster ahead in its
// workflow a reviewer of another family (SPEC 22.3 decision 4).
func SelectItem(p *kernel.Process, s *factory.State, it *factory.Item, st kernel.Station, running map[string]int, installed func([]string) bool, cooling map[string]factory.Unavailable) (Selection, kernel.Station) {
	return SelectSized(p, s, it, st, running, installed, cooling, nil)
}

func SelectSized(p *kernel.Process, s *factory.State, it *factory.Item, st kernel.Station, running map[string]int, installed func([]string) bool, cooling map[string]factory.Unavailable, fits func(agent string) string) (Selection, kernel.Station) {
	eff := RiskFor(p, p.Workflows[it.Workflow], it, st)
	st.Risk = eff.Risk
	sel := selectAgent(p, s, it, it.Station, st, running, installed, cooling, fits)
	sel.RiskFrom, sel.RiskParts = eff.Source, eff.Parts
	return sel, st
}

func selectAgent(p *kernel.Process, s *factory.State, it *factory.Item, station string, st kernel.Station, running map[string]int, installed func([]string) bool, cooling map[string]factory.Unavailable, fits func(string) string) Selection {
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
	// drop is why agent name may not take the station ("" when it may).
	drop := func(name string, st kernel.Station, c *Candidate) string {
		a, declared := p.Agents[name]
		id, hasPrincipal := kernel.AgentPrincipal(s.Authority, name)
		if declared && fits != nil && a.Suits(st) == "" {
			if over := fits(name); over != "" {
				c.OverLimit = true
				return over
			}
		}
		switch {
		case !declared:
			return "not declared in agents.toml"
		case a.Suits(st) != "":
			return a.Suits(st)
		case cooling[name].Agent != "":
			c.Until = cooling[name].Until
			return fmt.Sprintf("unavailable until %s (%s)", c.Until, cooling[name].Cause)
		case !installed(a.Launch):
			return fmt.Sprintf("not installed (%s not found)", firstOr(a.Launch, "no launch command"))
		case !hasPrincipal:
			return fmt.Sprintf("no agent principal %q (satelle principal add %s --kind agent)", name, name)
		case st.Role != "" && kernel.Require(s.Authority, id, st.Role) != nil:
			return fmt.Sprintf("principal %q lacks role %s", id, st.Role)
		case a.MaxParallel > 0 && running[name] >= a.MaxParallel:
			return fmt.Sprintf("%s %d", droppedBusy, a.MaxParallel)
		}
		return ""
	}
	// ranked holds the eligible agents and those dropped only for cooling
	// (cooling is checked after suitability): a cooling agent keeps its
	// place, and its declared backups stand in there (SPEC 22.3 decision 3).
	var ranked []Candidate
	eligible := 0
	for _, name := range names {
		c := Candidate{Agent: name, Cost: cmpOr(p.Agents[name].Cost, "medium"), LastUsed: last[name]}
		c.Dropped = drop(name, st, &c)
		switch {
		case c.Dropped == "":
			eligible++
			ranked = append(ranked, c)
		case c.Until != "":
			ranked = append(ranked, c)
		}
		sel.Candidates = append(sel.Candidates, c)
	}
	slices.SortStableFunc(ranked, func(x, y Candidate) int {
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
	var spent []string // cooling agents whose backups were all passed over
	for _, c := range ranked {
		if c.Dropped != "" {
			// The pool's choice (or the pin) cools: walk its backups in
			// order; only its own list is followed.
			if sel.backup(p, s, it, st, c, drop, last) {
				return sel
			}
			if len(p.Agents[c.Agent].Backup) > 0 {
				spent = append(spent, c.Agent)
			}
			continue
		}
		sel.Chosen, sel.Spend = c.Agent, p.Agents[c.Agent].Spend
		sel.Principal, _ = kernel.AgentPrincipal(s.Authority, c.Agent)
		switch {
		case st.Agent != "":
			sel.Why = "pinned by the station"
		case eligible == 1:
			sel.Why = "the only eligible agent"
		default:
			sel.Why = fmt.Sprintf("cheapest eligible (cost %s), then least recently used, of %d eligible", c.Cost, eligible)
		}
		if len(spent) > 0 {
			sel.Why += fmt.Sprintf("; no backup of %s was eligible", strings.Join(spent, ", "))
		}
		return sel
	}
	var why []string
	for _, c := range sel.Candidates {
		agent := c.Agent
		if c.InsteadOf != "" {
			agent = fmt.Sprintf("%s (backup %d of %s)", c.Agent, c.Position, c.InsteadOf)
		}
		why = append(why, agent+": "+c.Dropped)
	}
	if len(why) == 0 {
		why = []string{fmt.Sprintf("no agent is declared for task %q", st.Task)}
	}
	sel.Why = "no eligible agent (" + strings.Join(why, "; ") + ")"
	return sel
}

// Reworks counts the rejected rounds that returned it to station: the
// rejections recorded at every station of flow whose return is station
// (the station's own included when it returns to itself).
func Reworks(flow kernel.Flow, it *factory.Item, station string) int {
	n := 0
	for name, count := range it.Rejections {
		if st, ok := flow.Stations[name]; ok && st.Failure == station {
			n += count
		}
	}
	return n
}

// RiskFor is the effective risk station st of flow is dispatched at for it
// (kernel.Process.EffectiveRisk): the station's risk raised by the story's
// own, by every matching [[selection.risk]] rule and, with [selection]
// escalate_on_rework, by the rejected rounds that returned it there.
func RiskFor(p *kernel.Process, flow kernel.Flow, it *factory.Item, st kernel.Station) kernel.EffectiveRisk {
	sub := kernel.RiskSubject{Member: it.Member, Category: it.Category, Kind: it.Kind,
		Tags: it.Tags, Risk: it.Risk, Reworks: Reworks(flow, it, it.Station)}
	if it.Assessed != nil {
		sub.Assessed = it.Assessed.Selection
	}
	return p.EffectiveRisk(st, sub)
}

// backup walks the backup list of primary, a cooling agent, and chooses
// the first entry eligible by every selection rule and, for an item, one
// that keeps a reviewer of another family ahead of it. Each entry tried
// is added to the candidates with why it was passed over. It reports
// whether one was chosen.
func (sel *Selection) backup(p *kernel.Process, s *factory.State, it *factory.Item, st kernel.Station, primary Candidate,
	drop func(string, kernel.Station, *Candidate) string, last map[string]uint64) bool {
	// A backup stands in for the agent, not the pin: at a station that
	// declares a task it must suit that task.
	bst := st
	if st.Task != "" {
		bst.Agent = ""
	}
	var families map[string]bool
	var flow kernel.Flow
	if it != nil {
		flow = p.Workflows[it.Workflow]
		families = performerFamilies(p, flow, s, it.ID, st)
	}
	var passed []string
	for i, name := range p.Agents[primary.Agent].Backup {
		c := Candidate{Agent: name, Cost: cmpOr(p.Agents[name].Cost, "medium"), LastUsed: last[name], InsteadOf: primary.Agent, Position: i + 1}
		c.Dropped = drop(name, bst, &c)
		if c.Dropped == "" && it != nil {
			c.Dropped = p.LostReviewer(flow, it.Station, families, p.Agents[name].Family)
		}
		sel.Candidates = append(sel.Candidates, c)
		if c.Dropped != "" {
			passed = append(passed, fmt.Sprintf("%s (position %d): %s", name, c.Position, c.Dropped))
			continue
		}
		sel.Chosen, sel.Spend = name, p.Agents[name].Spend
		sel.Principal, _ = kernel.AgentPrincipal(s.Authority, name)
		sel.Fallback, sel.InsteadOf, sel.Position = true, primary.Agent, c.Position
		sel.Why = fmt.Sprintf("%s %s; backup %s at position %d of its list", primary.Agent, primary.Dropped, name, c.Position)
		if len(passed) > 0 {
			sel.Why += "; passed over " + strings.Join(passed, "; ")
		}
		return true
	}
	return false
}

// performerFamilies are the families of the agents that performed item id
// so far, counted as the judge counts them (judge/run.go performers): the
// agent of each claim and the agent pinned at its station, and the agent
// pinned at station st, which the judge will count once the item is
// claimed there.
func performerFamilies(p *kernel.Process, flow kernel.Flow, s *factory.State, id string, st kernel.Station) map[string]bool {
	families := map[string]bool{}
	add := func(agent string) {
		if f := p.Agents[agent].Family; f != "" {
			families[f] = true
		}
	}
	add(st.Agent)
	for _, e := range s.ItemEvents(id) {
		if e.Subject != id || e.Operation != factory.OpClaim {
			continue
		}
		add(flow.Stations[e.Station].Agent)
		if e.ActorKind == ledger.KindAgent {
			add(strings.TrimPrefix(e.Actor, "agent:"))
		}
	}
	return families
}

// lastSelected maps each agent to the sequence of its last selection.
func lastSelected(s *factory.State) map[string]uint64 {
	out := map[string]uint64{}
	for _, e := range s.PinnedEvents(factory.OpSelected) {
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
// suited agent is busy waits for it as any queued item does; a backup
// that is busy is no such agent, since it only stands in for one cooling.
func (sel Selection) Unavailable() (string, bool) {
	earliest := ""
	for _, c := range sel.Candidates {
		if strings.HasPrefix(c.Dropped, droppedBusy) && c.InsteadOf == "" {
			return "", false
		}
		if c.Until != "" && (earliest == "" || c.Until < earliest) {
			earliest = c.Until
		}
	}
	return earliest, sel.Chosen == "" && earliest != ""
}
