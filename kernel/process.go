package kernel

// Process contains declarations only. Principal grants are supplied separately.
type Process struct {
	Repository
	AgentDeclarations
	GateDeclarations
	RequestDeclarations
	Workflows map[string]Flow
	// Shapes are the item kinds' shapes, from .satelle/kinds/<kind>.toml.
	Shapes map[string]Shape `json:",omitempty"`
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
	Judges  struct{ Session string }
}

type Agent struct {
	Harness, Family string
	MaxParallel     int `toml:"max_parallel"`
	Launch          []string
	ReadOnly        bool `toml:"read_only"`
}

type GateDeclarations struct{ Gates map[string]Gate }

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
