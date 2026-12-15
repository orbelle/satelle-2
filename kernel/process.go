package kernel

// Process contains declarations only. Principal grants are supplied separately.
type Process struct {
	Repository
	AgentDeclarations
	GateDeclarations
	RequestDeclarations
	Workflows map[string]Flow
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
}

type Member struct {
	Origin, Main    string
	DefaultWorkflow string `toml:"default_workflow"`
	Commands        map[string]string
}

type Hook struct{ Mode Mode }

type AgentDeclarations struct {
	Agents  map[string]Agent
	Rosters map[string][]string
}

type Agent struct {
	Harness, Family string
	MaxParallel     int `toml:"max_parallel"`
	Launch          []string
	ReadOnly        bool `toml:"read_only"`
}

type GateDeclarations struct{ Gates map[string]Gate }

// Fields are kernel predicates, not commands or judge verdicts.
type Gate struct {
	Kind, Command, Builtin string
	Fields                 []Check
	Skill, Roster, Combine string
	Panel                  int
	Role, Timeout          string
	Mode                   Mode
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
