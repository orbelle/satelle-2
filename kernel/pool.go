package kernel

import (
	"fmt"
	"slices"
	"strings"
)

// The agent pool (SPEC 8.2, appendix A.1): agents declare the task types
// they suit, the highest risk they may take and a relative cost; a station
// declares a task and a risk, or pins an agent. Launchers say how a session
// starts. The kernel only reads these declarations; the driver selects.

// Levels orders risk and cost values.
var Levels = []string{"low", "medium", "high"}

// Level ranks a risk or cost value: low 0, medium 1, high 2; "" is def's
// rank; an unknown value is -1.
func Level(v, def string) int {
	if v == "" {
		v = def
	}
	return slices.Index(Levels, v)
}

// Performed reports whether an agent performs the station: one is pinned
// or the pool selects one by task. Any other station is the driver's.
func (s Station) Performed() bool { return s.Agent != "" || s.Task != "" }

// Suits reports why agent a cannot take station st by declaration ("" when
// it can): the task it suits, the risk it may take and, at a tree-writing
// station, that it is not read-only. Installation, principals and load are
// the driver's to check.
func (a Agent) Suits(st Station) string {
	switch {
	case st.Agent == "" && !slices.Contains(a.SuitedTo, st.Task):
		return fmt.Sprintf("not suited to task %q", st.Task)
	case Level(a.MaxRisk, "low") < Level(st.Risk, "low"):
		return fmt.Sprintf("max_risk %s is below the station's risk %s", orDefault(a.MaxRisk, "low"), orDefault(st.Risk, "low"))
	case st.Worktree && a.ReadOnly:
		return "read-only, and the station writes the tree"
	}
	return ""
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// Performers names the agents that may perform st: the pinned agent, or
// every agent of the pool whose declaration suits the station.
func (p Process) Performers(st Station) []string {
	if st.Agent != "" {
		return []string{st.Agent}
	}
	var out []string
	for _, name := range names(p.Agents) {
		if st.Task != "" && p.Agents[name].Suits(st) == "" {
			out = append(out, name)
		}
	}
	return out
}

// AgentPrincipal is the principal an agent of the pool acts as: the agent
// principal named like it, else "agent:NAME". Validation and the driver's
// selection resolve it the same way; ok is false when neither is declared
// as an agent (not a person).
func AgentPrincipal(auth Authority, agent string) (string, bool) {
	for _, id := range []string{agent, "agent:" + agent} {
		if p, ok := auth[id]; ok && !p.Person {
			return id, true
		}
	}
	return "", false
}

// Headless is the built-in launcher: the agent's own launch command run as
// the session, its output going to the session log.
const Headless = "headless"

// Launcher is one declared way to start a session. Start is the command;
// its "{launch}" element is replaced by the agent's launch command. With
// Alive the start command returns at once and the session lives on (a
// terminal manager): Alive exits 0 while it lives, 1 once it is gone, and
// anything else (another exit, a timeout) means its state is unknown. Stop,
// with Alive, ends a session the driver no longer owns. Without Alive the
// start command is the session.
type Launcher struct {
	Name               string
	Start, Alive, Stop []string
}

// LauncherSet is the [launchers] table: the default (headless when unset),
// the fallback used when the default is not installed or fails to start,
// and the declared launchers.
type LauncherSet struct {
	Default, Fallback string
	Declared          map[string]Launcher
}

// Get returns a launcher by name; headless needs no declaration.
func (l LauncherSet) Get(name string) (Launcher, bool) {
	if name == Headless {
		return Launcher{Name: Headless}, true
	}
	d, ok := l.Declared[name]
	return d, ok
}

// LauncherSet reads the [launchers] table. A launcher is declared as its
// start command (an array, appendix A.1) or as a table with start and
// alive.
func (p Process) LauncherSet() (LauncherSet, error) {
	set := LauncherSet{Default: Headless, Declared: map[string]Launcher{}}
	for _, key := range names(p.Launchers) {
		v := p.Launchers[key]
		switch key {
		case "default", "fallback":
			s, ok := v.(string)
			if !ok || s == "" {
				return set, fmt.Errorf("launchers.%s must name a launcher", key)
			}
			if key == "default" {
				set.Default = s
			} else {
				set.Fallback = s
			}
			continue
		case Headless:
			return set, fmt.Errorf("launchers.%s is built in and cannot be redeclared", key)
		}
		var l Launcher
		var err error
		switch t := v.(type) {
		case []any:
			l.Start, err = argv(t)
		case map[string]any:
			for k, x := range t {
				list, ok := x.([]any)
				if !ok {
					return set, fmt.Errorf("launchers.%s.%s must be an array of strings", key, k)
				}
				switch k {
				case "start":
					l.Start, err = argv(list)
				case "alive":
					l.Alive, err = argv(list)
				case "stop":
					l.Stop, err = argv(list)
				default:
					return set, fmt.Errorf("launchers.%s: unknown key %q (start, alive, stop)", key, k)
				}
				if err != nil {
					break
				}
			}
		default:
			return set, fmt.Errorf("launchers.%s must be a command array or a table with start and alive", key)
		}
		if err != nil {
			return set, fmt.Errorf("launchers.%s: %w", key, err)
		}
		if len(l.Stop) > 0 && len(l.Alive) == 0 {
			return set, fmt.Errorf("launchers.%s: stop needs alive (a launcher without alive runs the session as its start command)", key)
		}
		if len(l.Start) == 0 || !slices.Contains(l.Start, "{launch}") {
			return set, fmt.Errorf("launchers.%s: the start command must contain a \"{launch}\" element (the agent's launch command)", key)
		}
		l.Name = key
		set.Declared[key] = l
	}
	for _, name := range []string{set.Default, set.Fallback} {
		if _, ok := set.Get(name); name != "" && !ok {
			return set, fmt.Errorf("launcher %q is not declared", name)
		}
	}
	return set, nil
}

func argv(list []any) ([]string, error) {
	out := make([]string, 0, len(list))
	for _, x := range list {
		s, ok := x.(string)
		if !ok || strings.TrimSpace(s) == "" && len(out) == 0 {
			return nil, fmt.Errorf("expected a command of non-empty strings")
		}
		out = append(out, s)
	}
	return out, nil
}

// diagnosePool checks the pool declarations: risk and cost values, agent
// launcher overrides and the launchers table.
func (p Process) diagnosePool() Diagnostics {
	var out Diagnostics
	set, err := p.LauncherSet()
	if err != nil {
		out = append(out, diagnostic(agentFile, "launchers", err.Error(), "the driver cannot start sessions", "declare launchers as start commands containing \"{launch}\" and name declared ones in default and fallback"))
	}
	for _, name := range names(p.Agents) {
		a, loc := p.Agents[name], "agents."+name
		if Level(a.MaxRisk, "low") < 0 {
			out = append(out, diagnostic(agentFile, loc+".max_risk", fmt.Sprintf("unknown risk %q", a.MaxRisk), "selection cannot compare it with a station's risk", "use low, medium or high"))
		}
		if Level(a.Cost, "medium") < 0 {
			out = append(out, diagnostic(agentFile, loc+".cost", fmt.Sprintf("unknown cost %q", a.Cost), "selection cannot order the agent by cost", "use low, medium or high"))
		}
		if _, ok := set.Get(a.Launcher); a.Launcher != "" && err == nil && !ok {
			out = append(out, diagnostic(agentFile, loc+".launcher", fmt.Sprintf("undeclared launcher %q", a.Launcher), "the agent's sessions cannot start", "declare it under [launchers] or use headless"))
		}
	}
	if p.Driver.MaxParallel < 0 || p.Driver.Redispatch < 0 {
		out = append(out, diagnostic(repoFile, "driver", "negative driver limit", "the driver cannot honour it", "use non-negative max_parallel and redispatch"))
	}
	return out
}
