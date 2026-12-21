package kernel

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Process contains declarations only. Principal grants are supplied separately.
type Process struct {
	Repository
	AgentDeclarations
	GateDeclarations
	RequestDeclarations
	Workflows map[string]Flow
	// Shapes are the item kinds' shapes, from .satelle/kinds/<kind>.toml.
	Shapes map[string]Shape `json:",omitempty"`
	// Constitutions are the constitution files, keyed by path relative to
	// .satelle/: constitution.md (the factory's) and
	// members/<member>/constitution.md (SPEC 22.2).
	Constitutions map[string]Constitution `json:",omitempty"`
}

type Repository struct {
	Name, Hub string
	Mode      Mode
	Packs     map[string]string
	Members   map[string]Member
	Hooks     map[string]Hook
	Jidoka    struct {
		Repeat, Refusals   int
		Window, Correction string
	}
	// Driver bounds what satelle serve starts on this host (SPEC 8.1).
	Driver       Driver
	Orchestrator Orchestrator `json:",omitzero"`
	// Flow is the [flow] table: the factory's limit on open work. Nil (no
	// table) sets no limit; the kernel holds no default for it.
	Flow       *FlowSettings                `json:",omitempty"`
	Kaizen     *KaizenSettings              `json:",omitempty"`
	Stories    *StorySettings               `json:",omitempty"`
	Principals map[string]DeclaredPrincipal `json:",omitempty"`
	Schedules  map[string]Schedule          `toml:"schedules" json:",omitempty"`
	BreakGlass *BreakGlassSettings          `toml:"breakglass" json:",omitempty"`
}

type BreakGlassSettings struct {
	MaxDuration string `toml:"max_duration" json:",omitempty"`
}

func (r Repository) BreakGlassMax() string {
	if r.BreakGlass == nil {
		return ""
	}
	return r.BreakGlass.MaxDuration
}

type KaizenSettings struct {
	Skill    string `toml:"skill" json:",omitempty"`
	Roster   string `toml:"roster" json:",omitempty"`
	Repeat   *int   `toml:"repeat" json:",omitempty"`
	Workflow string `toml:"workflow" json:",omitempty"`
	Member   string `toml:"member" json:",omitempty"`
}

func (r Repository) KaizenSettings() KaizenSettings {
	if r.Kaizen == nil {
		return KaizenSettings{}
	}
	return *r.Kaizen
}

func (k KaizenSettings) RepeatCount() int {
	if k.Repeat == nil {
		return 0
	}
	return *k.Repeat
}

func (r Repository) FlowWindow() string {
	if r.Flow == nil {
		return ""
	}
	return r.Flow.Window
}

func (r Repository) StaleAge() string {
	if r.Flow == nil {
		return ""
	}
	return r.Flow.StaleAge
}

func (r Repository) StaleAfter() string {
	if r.Flow == nil {
		return ""
	}
	return r.Flow.StaleAfter
}

type StorySettings struct {
	KeepFiles *bool `toml:"keep_files" json:",omitempty"`
}

func (r Repository) KeepStoryFiles() bool {
	return r.Stories == nil || r.Stories.KeepFiles == nil || *r.Stories.KeepFiles
}

// FlowSettings is the [flow] table of satelle.toml.
type FlowSettings struct {
	// OpenLimit is how many stories may be open (neither done nor
	// cancelled, parked stories included) before story new by an agent
	// principal is deferred (SPEC 5). Nil is no limit; validate refuses
	// zero and negative values, so a declared limit is always positive.
	OpenLimit      *int        `toml:"open_limit" json:",omitempty"`
	OpenDays       *int        `toml:"open_days" json:",omitempty"`
	OverLimitRoles []string    `toml:"over_limit_roles" json:",omitempty"`
	Window         string      `toml:"window" json:",omitempty"`
	StaleAge       string      `toml:"stale_age" json:",omitempty"`
	StaleAfter     string      `toml:"stale_after" json:",omitempty"`
	Limits         *FlowLimits `toml:"limits" json:",omitempty"`
}

var DefaultOverLimitRoles = []string{RoleOwner, "operator"}

func (r Repository) OpenDays() int {
	if r.Flow == nil || r.Flow.OpenDays == nil {
		return 0
	}
	return *r.Flow.OpenDays
}

func (r Repository) OverLimitRoles() []string {
	if r.Flow == nil {
		return nil
	}
	return slices.Clone(r.Flow.OverLimitRoles)
}

type FlowLimits struct {
	LeadTime string            `toml:"lead_time" json:",omitempty"`
	Wait     map[string]string `toml:"wait" json:",omitempty"`
	Rounds   map[string]int    `toml:"rounds" json:",omitempty"`
}

func (r Repository) FlowLimits() *FlowLimits {
	if r.Flow == nil || r.Flow.Limits == nil {
		return nil
	}
	l := *r.Flow.Limits
	if l.LeadTime == "" && len(l.Wait) == 0 && len(l.Rounds) == 0 {
		return nil
	}
	return &l
}

// OpenLimit is the declared limit on open work, 0 when none is declared.
func (r Repository) OpenLimit() int {
	if r.Flow == nil || r.Flow.OpenLimit == nil {
		return 0
	}
	return *r.Flow.OpenLimit
}

// Driver is the [driver] table of satelle.toml.
type Driver struct {
	// MaxParallel is how many performer (agent) sessions the driver keeps
	// running at once on this host (0: 1). Reviewer sessions do not count
	// against it: they have their own limit, MaxReviewers.
	MaxParallel int `toml:"max_parallel"`
	// MaxGates is how many gate runs (a station's check suite) the driver
	// runs at once on each host; a further run waits, its item naming the
	// limit (0: unlimited).
	MaxGates int `toml:"max_gates" json:",omitempty"`
	// MaxReviewers is how many judge or approval runs hold a review slot at
	// once on this host, and how many cold reviewer sessions (judge and
	// approval gates) run at once across every review the driver runs and
	// across a station's gates, which run concurrently within a run
	// (0: DefaultMaxReviewers). Each reviewer agent's own max_parallel bounds
	// its sessions too. Review runs never take the host check slot, so
	// checks proceed while reviews run.
	MaxReviewers int `toml:"max_reviewers" json:",omitempty"`
	// Redispatch is how many times a story whose session lapsed or ended
	// without satelle done is dispatched again at the same station before
	// it is held as abandoned (0: 1, SPEC 8.1).
	Redispatch int
	// GitName and GitEmail are the Git identity the driver authors and
	// commits its own commits as (a candidate's merge commits), whatever the
	// host's git config says. Both or neither: unset, the driver commits as
	// DefaultGitName <DefaultGitEmail>.
	GitName  string `toml:"git_name" json:",omitempty"`
	GitEmail string `toml:"git_email" json:",omitempty"`
	// Reload lists when satelle serve re-executes itself in place, strictly
	// between sweeps: "binary" when the content of its executable file on
	// disk changes (a rebuilt satelle), "policy" when the applied policy's
	// restart value differs from the one in force when the process started.
	// Unset (nil, the default) reads as ["binary", "policy"]
	// (EffectiveReload); reload = [] (empty, not nil) opts out and never
	// re-executes. Read it through ReloadsOn or EffectiveReload, never
	// directly. The replacement is verified first (a regular executable
	// file that answers "satelle version" as Satelle 2); a failing one is
	// logged once and kept out until the file changes again.
	//
	// Unset and [] stay distinct: go-toml decodes [] to an empty non-nil
	// slice, and the JSON form has no omitempty, so a copy keeps null
	// (unset) apart from [] (opted out).
	Reload []string `toml:"reload"`
	// Restart is an opaque value a policy change sets to ask a running
	// satelle serve to re-execute itself (with "policy" in reload).
	Restart string `toml:"restart" json:",omitempty"`
	// Member names the member whose main satelle status and satelle tui
	// compare with the build the driver runs. Unset, the member whose
	// checkout on this host holds the build's commit (or that the last
	// landed release candidate landed on) is compared.
	Member    string `toml:"member" json:",omitempty"`
	ApplyWait string `toml:"apply_wait" json:",omitempty"`
	// Health is the health window of a binary reload (a Go duration,
	// default DefaultHealth): the re-executed build must complete three
	// sweeps that reach the hub within it, or it exits with status 75 and
	// the service's guard restores the previous build (SPEC 22.1 decision 5).
	Health          string              `toml:"health" json:",omitempty"`
	CheckCaches     []string            `toml:"check_caches" json:",omitempty"`
	CheckCacheLimit string              `toml:"check_cache_limit" json:",omitempty"`
	GateHosts       map[string][]string `toml:"gate_hosts" json:",omitempty"`
	Pressure        map[string]float64  `toml:"pressure" json:",omitempty"`
	Buffers         map[string]int      `toml:"buffers" json:",omitempty"`
}

// DefaultHealth is the health window of a binary reload when [driver]
// declares no health.
const DefaultHealth = 2 * time.Minute

// HealthWindow is the effective [driver] health: the declared duration or
// DefaultHealth (also when it does not parse, which validate refuses).
func (d Driver) HealthWindow() time.Duration {
	if h, err := time.ParseDuration(d.Health); err == nil && h > 0 {
		return h
	}
	return DefaultHealth
}

// SettleUpgrade is the station settle value whose passing command waits
// for the driver to record driver.upgraded (or driver.rolled-back) for the
// executable it installed.
const SettleUpgrade = "upgrade"

// Reload triggers ([driver] reload).
const (
	ReloadBinary = "binary"
	ReloadPolicy = "policy"
)

// DefaultReload is the effective [driver] reload when satelle.toml declares
// none: serve re-executes on a changed executable or a changed restart, so
// it never runs an older build than the CLI and hooks sharing its file.
func DefaultReload() []string { return []string{ReloadBinary, ReloadPolicy} }

// ReloadDeclared reports whether satelle.toml declares [driver] reload
// (reload = [] included); false means the default applies.
func (d Driver) ReloadDeclared() bool { return d.Reload != nil }

// EffectiveReload is the declared [driver] reload, or DefaultReload when it
// is unset. An empty declaration (reload = []) stays empty.
func (d Driver) EffectiveReload() []string {
	if d.Reload == nil {
		return DefaultReload()
	}
	return slices.Clone(d.Reload)
}

// ReloadsOn reports whether the effective [driver] reload lists trigger.
func (d Driver) ReloadsOn(trigger string) bool { return slices.Contains(d.EffectiveReload(), trigger) }

// ReloadSummary describes the effective reload and where it comes from, as
// satelle doctor and satelle status print it: "binary, policy (default)",
// "policy (declared)", "none (declared)".
func (d Driver) ReloadSummary() string {
	list := strings.Join(d.EffectiveReload(), ", ")
	if list == "" {
		list = "none"
	}
	origin := "default"
	if d.ReloadDeclared() {
		origin = "declared"
	}
	return fmt.Sprintf("%s (%s)", list, origin)
}

// DefaultMaxReviewers bounds concurrent review runs when [driver] declares no
// max_reviewers.
const DefaultMaxReviewers = 2

// ReviewLimit is the effective max_reviewers: the declared value or the default.
func (d Driver) ReviewLimit() int {
	if d.MaxReviewers > 0 {
		return d.MaxReviewers
	}
	return DefaultMaxReviewers
}

const DefaultApplyWait = 10 * time.Minute

func (d Driver) ApplyLimit() time.Duration {
	if limit, err := ParseWindow(d.ApplyWait); err == nil && limit > 0 {
		return limit
	}
	return DefaultApplyWait
}

func (d Driver) diagnoseApplyWait() Diagnostics {
	if _, err := ParseWindow(d.ApplyWait); err != nil {
		return Diagnostics{diagnostic(repoFile, "driver.apply_wait", fmt.Sprintf("malformed apply_wait %q", d.ApplyWait),
			fmt.Sprintf("a pending policy apply raises its andon only after the default %s", DefaultApplyWait),
			"set apply_wait to a positive count and a unit d, h or m (for example apply_wait = \"10m\")")}
	}
	return nil
}

// The driver's Git identity when [driver] declares none.
const (
	DefaultGitName  = "Satelle"
	DefaultGitEmail = "satelle@localhost"
)

// GitIdentity is the name and email the driver's own commits carry: the
// declared git_name and git_email, or the Satelle default.
func (d Driver) GitIdentity() (name, email string) {
	if d.GitName == "" && d.GitEmail == "" {
		return DefaultGitName, DefaultGitEmail
	}
	return d.GitName, d.GitEmail
}

type Member struct {
	Origin, Main    string
	DefaultWorkflow string `toml:"default_workflow"`
	// Workflows routes a story by its category: [members.<m>.workflows]
	// maps a category to the workflow a story of that category is placed
	// on when it names none. A category it does not list falls back to
	// DefaultWorkflow.
	Workflows map[string]string `toml:"workflows" json:",omitempty"`
	Commands  map[string]string
	Checks    []string          `toml:"checks" json:",omitempty"`
	Needs     []string          `toml:"needs" json:",omitempty"`
	Owns      []Owned           `toml:"owns" json:",omitempty"`
	Env       map[string]string `toml:"env" json:",omitempty"`
	Services  []string          `toml:"services" json:",omitempty"`
}

func (m Member) GitHubRepo() (string, bool) {
	o := strings.TrimSuffix(strings.TrimSpace(m.Origin), "/")
	for _, prefix := range []string{"git@github.com:", "ssh://git@github.com/", "https://github.com/", "http://github.com/"} {
		if rest, ok := strings.CutPrefix(o, prefix); ok {
			rest = strings.TrimSuffix(rest, ".git")
			owner, name, ok := strings.Cut(rest, "/")
			if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
				return "", false
			}
			return owner + "/" + name, true
		}
	}
	return "", false
}

// Selects reports whether the member places new items on workflow: it is
// the member's default workflow or one a category routes to.
func (m Member) Selects(workflow string) bool {
	if workflow == "" {
		return false
	}
	if m.DefaultWorkflow == workflow {
		return true
	}
	for _, w := range m.Workflows {
		if w == workflow {
			return true
		}
	}
	return false
}

type Hook struct {
	Mode              Mode
	ContextLimitBytes int `toml:"context_limit_bytes" json:",omitempty"`
}

type AgentDeclarations struct {
	Agents  map[string]Agent
	Rosters map[string][]string
	Judges  struct{ Session string }
	// Launchers is the [launchers] table as decoded: default and fallback
	// name launchers, every other key declares one (see Process.LauncherSet).
	Launchers map[string]any `json:",omitempty"`
	// Selection is the [selection] table: rules that raise the effective
	// risk an agent must be allowed (SPEC 22.3 decision 1, kernel/risk.go).
	Selection SelectionRules `json:",omitzero"`
}

type Agent struct {
	Harness, Family string
	// Model and Cost describe the agent for selection; cost is low, medium
	// (the default) or high.
	Model, Cost string
	// SuitedTo lists the task types a station may declare that this agent
	// performs; MaxRisk is the highest effective risk it may take (default
	// low): the station's, raised by the story and [selection] (risk.go).
	SuitedTo       []string `toml:"suited_to"`
	MaxRisk        string   `toml:"max_risk"`
	MaxParallel    int      `toml:"max_parallel"`
	Launch         []string
	MaxArgBytes    *int `toml:"max_arg_bytes" json:",omitempty"`
	MaxPromptBytes *int `toml:"max_prompt_bytes" json:",omitempty"`
	ReadOnly       bool `toml:"read_only"`
	// Launcher overrides the default launcher for this agent.
	Launcher string `json:",omitempty"`
	// Unavailable is [agents.X.unavailable]: how a launch that found the
	// agent's service unavailable is told (output patterns) and how long
	// the agent then cools (SPEC 22.3 decision 2).
	Unavailable Unavailability `json:",omitzero"`
	// Backup names other pool agents, in order, that stand in for this one
	// while it cools after an unavailable launch (SPEC 22.3 decision 3):
	// the first eligible by every selection rule is taken. Only this list
	// is followed when this agent is the one selected, pinned or on a
	// roster; a backup's own list is not consulted when it stands in.
	Backup []string `json:",omitempty"`
	// Spend is "paid" for an agent whose use costs money beyond the
	// owner's subscriptions (an API key): status and tui show it in use.
	// Declaring it a backup is the owner's authorisation of that cost.
	Spend string `json:",omitempty"`
	// Probe is a cheap command whose exit 0 says the agent's service is
	// available again (SPEC 22.3 decision 5): once a cooling agent's reset
	// or cooldown passes, the driver runs it once before offering the agent
	// work, and records agent.recovered or cools the agent again. Without
	// one the agent's next real launch is the test.
	Probe []string `json:",omitempty"`
}

type GateDeclarations struct {
	Gates map[string]Gate
	Needs map[string][]string `json:",omitempty"`
}

// ReviewRoster resolves A.3's role-only approval. A companion judge supplies
// the defaults, not an approval: the role must still be checked at dispatch.
func (p Process) ReviewRoster(st Station, g Gate) (Gate, []string) {
	if g.Kind == "approval" {
		for _, name := range st.Gates {
			if other := p.Gates[name]; other.Kind == "judge" {
				if g.Roster == "" {
					g.Roster = other.Roster
				}
				if g.Skill == "" {
					g.Skill = other.Skill
				}
				break
			}
		}
		if g.Roster == "" {
			if _, ok := p.Rosters[g.Role]; !ok {
				return g, names(p.Agents)
			}
			g.Roster = g.Role
		}
	}
	return g, p.Rosters[g.Roster]
}

// Fields are kernel predicates, not commands or judge verdicts. Shape, on
// the fields builtin, adds the predicates of the item kind's shape (kinds/).
type Gate struct {
	Kind, Command, Builtin string
	Fields                 []Check
	Shape                  bool `json:",omitempty"`
	Skill, Roster, Combine string
	Panel                  int
	Role, Timeout          string
	Mode                   Mode
	// Resource names the host slot a command check queues on: command checks
	// sharing a resource serialise, distinct resources run side by side. Empty
	// is the default host check slot (gate.lock). Only command checks take it.
	Resource string `json:",omitempty"`
	Rerun    string `json:",omitempty"`
	Report   string `json:",omitempty"`
	// Capacity is how many runs of the gates sharing Resource proceed at once
	// on one host (1 to MaxCapacity). Nil is one, as for a resource that
	// declares none; a declared value outside the range fails validation.
	Capacity *int `json:",omitempty"`
}

const ReportWhole = "whole"

// MaxCapacity bounds a check resource's declared capacity.
const MaxCapacity = 16

// Slots is how many runs g's resource admits at once: its capacity, one
// when it declares none.
func (g Gate) Slots() int {
	if g.Capacity == nil {
		return 1
	}
	return SlotsFor(*g.Capacity)
}

// SlotsFor bounds a capacity to the slots a resource may admit: 1 to
// MaxCapacity.
func SlotsFor(capacity int) int {
	return min(max(capacity, 1), MaxCapacity)
}

type RequestDeclarations struct {
	Policies map[string]struct {
		Mode, Role string
		Version    int
	}
	Screening struct {
		Roster  string
		Forward []string
		OpenCap int `toml:"open_cap"`
		Rounds  int
	}
}

type Mode string

const (
	Observe Mode = "observe"
	Enforce Mode = "enforce"
)

// EffectiveMode takes overrides in increasing order of specificity.
func EffectiveMode(modes ...Mode) Mode {
	result := Observe
	for _, m := range modes {
		if m != "" {
			result = m
		}
	}
	return result
}
