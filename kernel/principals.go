package kernel

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type DeclaredPrincipal struct {
	Kind   string   `toml:"kind"`
	Roles  []string `toml:"roles"`
	OSUser string   `toml:"os_user" json:",omitempty"`
}

const (
	KindAgent  = "agent"
	KindPerson = "person"
)

const OwnerRole = "owner"

var BuiltinRoles = []string{OwnerRole, "operator", "intake", "driver", "probe", "orchestrator"}

var declaredName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func (d DeclaredPrincipal) Principal() Principal {
	return Principal{Roles: slices.Clone(d.Roles), Person: d.Kind == KindPerson, OSUser: d.OSUser}
}

func (p Process) Roles() []string {
	out := slices.Clone(BuiltinRoles)
	add := func(role string) {
		if role != "" && !slices.Contains(out, role) {
			out = append(out, role)
		}
	}
	for _, f := range p.Workflows {
		for _, st := range f.Stations {
			add(st.Role)
		}
	}
	for _, g := range p.Gates {
		add(g.Role)
	}
	for _, r := range p.Policies {
		add(r.Role)
	}
	slices.Sort(out)
	return out
}

func (p Process) DiagnosePrincipals() Diagnostics {
	var out Diagnostics
	known := p.Roles()
	for _, name := range names(p.Principals) {
		d := p.Principals[name]
		loc := "principals." + name
		if !declaredName.MatchString(name) {
			out = append(out, diagnostic(repoFile, loc, fmt.Sprintf("principal name %q is not a plain name", name), "setup cannot grant it", "use letters, digits, dot, underscore and hyphen, starting with a letter or digit"))
		}
		if d.Kind != KindAgent && d.Kind != KindPerson {
			out = append(out, diagnostic(repoFile, loc+".kind", fmt.Sprintf("unknown kind %q", d.Kind), "setup cannot tell an agent from a person", `use kind = "agent" or kind = "person"`))
		}
		if len(d.Roles) == 0 {
			out = append(out, diagnostic(repoFile, loc+".roles", "no roles", "the grant would give the principal nothing to do", "list the roles its stations and gates need"))
		}
		for i, role := range d.Roles {
			at := fmt.Sprintf("%s.roles[%d]", loc, i)
			switch {
			case role == OwnerRole && d.Kind == KindAgent:
				out = append(out, diagnostic(repoFile, at, fmt.Sprintf("agent principal %q holds role owner", name), "an agent would hold the factory's reserved authority", "remove owner: an agent never holds it"))
			case role == OwnerRole:
				out = append(out, diagnostic(repoFile, at, fmt.Sprintf("principal %q holds role owner", name), "the repository would grant the factory's reserved authority", "remove owner: a person grants it at the hub (satelle principal add)"))
			case !slices.Contains(known, role):
				out = append(out, diagnostic(repoFile, at, fmt.Sprintf("unknown role %q", role), "no station, gate or request requires it, so the grant does nothing", "use one of "+strings.Join(known, ", ")))
			}
		}
		if d.OSUser != "" && d.Kind != KindPerson {
			out = append(out, diagnostic(repoFile, loc+".os_user", "an agent principal maps no OS user", "attribution would name an agent as a person", "remove os_user, or declare kind = \"person\""))
		}
	}
	return out
}
