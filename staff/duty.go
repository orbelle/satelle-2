package staff

import "slices"

const (
	Lead  = "lead"
	Work  = "work"
	Own   = "own"
	Watch = "watch"

	Nothing = "nothing"
)

var duties = []string{Lead, Work, Own, Watch}

var needs = map[string]string{Lead: Manage, Work: Change, Own: Contribute, Watch: See}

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
