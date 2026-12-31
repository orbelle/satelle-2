package staff

import "slices"

const (
	Lead  = "lead"
	Work  = "work"
	Own   = "own"
	Watch = "watch"

	Nothing = "nothing"

	LeadNow = "orchestrator is now called lead: write lead once every machine and the server run a release that knows it"
)

var duties = []string{Lead, Work, Own, Watch}

var needs = map[string]string{Lead: Manage, Work: Change, Own: Contribute, Watch: See}

func MachineRole(name string) string {
	if name == Orchestrator {
		return Lead
	}
	return name
}

func MachineRoles(names []string) (roles []string) {
	for _, name := range names {
		if role := MachineRole(name); !slices.Contains(roles, role) {
			roles = append(roles, role)
		}
	}
	return roles
}

func Duties() []string { return slices.Clone(duties) }

func Needs(duty string) string { return needs[duty] }

func Fits(chosen string, rights []string) string {
	from := max(slices.Index(duties, chosen), 0)
	for _, duty := range duties[from:] {
		if slices.Contains(rights, needs[duty]) {
			return duty
		}
	}
	return Nothing
}
