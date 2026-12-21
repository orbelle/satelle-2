package kernel

import (
	"errors"
	"fmt"
	"regexp"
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

func (s Station) PresentsRecords() bool { return s.Performed() && !s.Worktree }

// Suits reports why agent a cannot take station st by declaration ("" when
// it can): the task it suits, the risk it may take and, at a tree-writing
// station, that it is not read-only. The driver passes the station with its
// effective risk for the item (Process.EffectiveRisk) in st.Risk.
// Installation, principals and load are the driver's to check.
func (a Agent) Suits(st Station) string {
	switch {
	case st.Agent == "" && !slices.Contains(a.SuitedTo, st.Task):
		return fmt.Sprintf("not suited to task %q", st.Task)
	case Level(a.MaxRisk, "low") < Level(st.Risk, "low"):
		return fmt.Sprintf("max_risk %s is below the effective risk %s", orDefault(a.MaxRisk, "low"), orDefault(st.Risk, "low"))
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
	if p.Driver.MaxGates < 0 {
		out = append(out, diagnostic(repoFile, "driver.max_gates", "negative max_gates", "no gate run could start", "use a positive max_gates, or omit it for no limit"))
	}
	if p.Driver.MaxReviewers < 0 {
		out = append(out, diagnostic(repoFile, "driver.max_reviewers", "negative max_reviewers", "no review run could take a review slot", fmt.Sprintf("use a positive max_reviewers, or omit it for the default %d", DefaultMaxReviewers)))
	}
	return out
}

var (
	launchPlaceholder = regexp.MustCompile(`\{[a-zA-Z_][a-zA-Z0-9_-]*\}`)
	performerVars     = []string{"{prompt}", PromptFilePlaceholder, "{settings}", "{session}", "{dir}", "{context}", "{log}", "{model}", "{item}", "{epoch}"}
	judgeVars         = []string{"{prompt}", PromptFilePlaceholder, "{session}", "{settings}"}
)

// diagnoseLaunchPlaceholders reports any placeholder in an agent's launch argv
// or a declared launcher's argv that the launcher running it does not expand
// in this build (D11).
func (p Process) diagnoseLaunchPlaceholders() Diagnostics {
	var out Diagnostics
	reviewers := p.reviewerAgents()
	for _, name := range names(p.Agents) {
		a := p.Agents[name]
		loc := "agents." + name + ".launch"
		allowed := performerVars
		isReviewer := reviewers[name]
		if isReviewer {
			allowed = judgeVars
		}
		seen := map[string]bool{}
		for _, arg := range a.Launch {
			for _, ph := range launchPlaceholder.FindAllString(arg, -1) {
				if ph == "{verdict}" || slices.Contains(allowed, ph) || seen[ph] {
					continue
				}
				seen[ph] = true
				if isReviewer && slices.Contains(performerVars, ph) {
					out = append(out, diagnostic(agentFile, loc,
						fmt.Sprintf("launch template for reviewer %q uses placeholder %s that the judge launcher does not expand (expands only %s; built by the driver/judge launcher fix)", name, ph, strings.Join(judgeVars, ", ")),
						"the reviewer session receives the literal placeholder text instead of its value",
						"pass a literal value in launch (for example the model name) or remove "+ph))
				} else {
					out = append(out, diagnostic(agentFile, loc,
						fmt.Sprintf("launch template for agent %q uses placeholder %s that its launcher does not expand (supported: %s)", name, ph, strings.Join(allowed, ", ")),
						"the session receives the literal placeholder text",
						"use only supported placeholders or a literal value"))
				}
			}
		}
	}
	set, err := p.LauncherSet()
	if err != nil {
		return out
	}
	for _, name := range names(set.Declared) {
		l := set.Declared[name]
		checkArgv := func(field string, argv []string, allowLaunchElem bool) {
			seen := map[string]bool{}
			for _, arg := range argv {
				if allowLaunchElem && arg == "{launch}" {
					continue
				}
				for _, ph := range launchPlaceholder.FindAllString(arg, -1) {
					if slices.Contains(performerVars, ph) || seen[ph] {
						continue
					}
					seen[ph] = true
					out = append(out, diagnostic(agentFile, fmt.Sprintf("launchers.%s.%s", name, field),
						fmt.Sprintf("launcher %q %s uses placeholder %s that the launcher does not expand (supported: %s)", name, field, ph, strings.Join(performerVars, ", ")),
						"the launcher runs with the literal placeholder text",
						"use {launch} only as its own element in start and only supported placeholders elsewhere"))
				}
			}
		}
		checkArgv("start", l.Start, true)
		checkArgv("alive", l.Alive, false)
		checkArgv("stop", l.Stop, false)
	}
	return out
}

// reviewerAgents returns every agent that can be launched by the judge runner:
// any member of a declared roster, or any non-performer agent selected via
// ReviewRoster for a judge or approval gate.
func (p Process) reviewerAgents() map[string]bool {
	out := map[string]bool{}
	for _, roster := range p.Rosters {
		entries, _ := p.RosterWithBackups(roster) // a roster entry's backups judge in its place
		for _, agent := range entries {
			out[agent] = true
		}
	}
	for _, f := range p.Workflows {
		families := map[string]bool{}
		reachable := reachableStations(f)
		for name, st := range f.Stations {
			if reachable[name] {
				for _, agent := range p.Performers(st) {
					families[p.Agents[agent].Family] = true
				}
			}
		}
		for _, st := range f.Stations {
			for _, gName := range st.Gates {
				g := p.Gates[gName]
				if g.Kind != "judge" && g.Kind != "approval" {
					continue
				}
				_, roster := p.ReviewRoster(st, g)
				roster, _ = p.RosterWithBackups(roster)
				for _, agent := range roster {
					if fam := p.Agents[agent].Family; fam != "" && !families[fam] {
						out[agent] = true
					}
				}
			}
		}
	}
	return out
}

// LaunchPlaceholders lists the placeholders a launch template may use: the
// judge runner's for a reviewer, the driver's for a performer (doctor
// --agents expands a template with exactly these).
func LaunchPlaceholders(reviewer bool) []string {
	if reviewer {
		return slices.Clone(judgeVars)
	}
	return slices.Clone(performerVars)
}

// UnexpandedPlaceholders returns the placeholders left in argv.
func UnexpandedPlaceholders(argv []string) []string {
	var out []string
	for _, arg := range argv {
		for _, ph := range launchPlaceholder.FindAllString(arg, -1) {
			if !slices.Contains(out, ph) {
				out = append(out, ph)
			}
		}
	}
	return out
}

// ReviewerAgents names every agent the judge runner may launch (see
// reviewerAgents).
func (p Process) ReviewerAgents() map[string]bool { return p.reviewerAgents() }

// ClaudeReviewLaunch is a Claude reviewer's launch as the judge runner runs
// it: --settings is additive, so Satelle supplies --setting-sources user and
// --settings {settings} itself, before any -- separator, keeping the A.1
// placeholder; a template that sets either itself is refused.
func ClaudeReviewLaunch(launch []string) ([]string, error) {
	if len(launch) == 0 {
		return nil, errors.New("missing Claude launch argv")
	}
	args := []string{launch[0], "--setting-sources", "user", "--settings", "{settings}"}
	for rest := launch[1:]; len(rest) > 0; rest = rest[1:] {
		switch {
		case len(rest) > 1 && rest[0] == "--settings" && rest[1] == "{settings}":
			rest = rest[1:]
		case rest[0] == "--settings={settings}":
		case rest[0] == "--settings", strings.HasPrefix(rest[0], "--settings="),
			rest[0] == "--setting-sources", strings.HasPrefix(rest[0], "--setting-sources="):
			return nil, errors.New("Satelle supplies Claude review settings and setting sources")
		default:
			args = append(args, rest[0])
		}
	}
	return args, nil
}

func ClaudeMemberLaunch(launch []string) []string {
	if len(launch) == 0 {
		return launch
	}
	args := []string{launch[0], "--setting-sources", "user,local"}
	for i := 1; i < len(launch); i++ {
		switch a := launch[i]; {
		case a == "--":
			return append(args, launch[i:]...)
		case a == "--setting-sources":
			i++
		case strings.HasPrefix(a, "--setting-sources="):
		default:
			args = append(args, a)
		}
	}
	return args
}
