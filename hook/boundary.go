package hook

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/orbelle/satelle/v2/policy"
)

type Boundary struct {
	Control string           `json:"control"`
	Members []BoundaryMember `json:"members"`
	Runtime string           `json:"runtime"`
	Scratch string           `json:"scratch"`
	Session string           `json:"session,omitempty"`
}

type BoundaryMember struct {
	Name      string `json:"name"`
	Checkout  string `json:"checkout"`
	Worktrees string `json:"worktrees"`
}

const RuleOutsideFactory = "outside-factory"

const RuleReadOnlyCheckout = "read-only-checkout"

func LoadBoundary(control, runtimeDir string) (Boundary, error) {
	paths, err := policy.LoadMemberPaths(control)
	if err != nil {
		return Boundary{}, err
	}
	b := Boundary{Control: physicalPath(control), Runtime: physicalPath(runtimeDir)}
	if paths.Scratch != "" {
		b.Scratch = rooted(control, paths.Scratch)
	}
	names := make([]string, 0, len(paths.Members))
	for name := range paths.Members {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		m := paths.Members[name]
		bm := BoundaryMember{Name: name}
		if m.Checkout != "" {
			bm.Checkout = rooted(control, m.Checkout)
		}
		if m.Worktrees != "" {
			bm.Worktrees = rooted(control, m.Worktrees)
		}
		b.Members = append(b.Members, bm)
	}
	return b, nil
}

func rooted(control, p string) string {
	if !filepath.IsAbs(p) {
		p = filepath.Join(control, p)
	}
	return resolveExisting(p)
}

func (b Boundary) Roots() []string {
	var out []string
	add := func(p string) {
		if p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	add(b.Control)
	for _, m := range b.Members {
		add(m.Checkout)
		add(m.Worktrees)
	}
	add(b.Runtime)
	add(b.Scratch)
	add(b.Session)
	sort.Strings(out)
	return out
}

func (b Boundary) Contains(target string) bool {
	target = resolveExisting(target)
	for _, root := range b.Roots() {
		if inside(root, target) {
			return true
		}
	}
	return false
}

func (b Boundary) Credentials() []string {
	return []string{filepath.Join(b.Runtime, "hub.token"), filepath.Join(b.Runtime, "tokens")}
}

func (b Boundary) String() string { return strings.Join(b.Roots(), ", ") }

func (b Boundary) refusal(target string) *Refusal {
	instead := "write inside the factory boundary"
	if b.Scratch != "" {
		instead += fmt.Sprintf(" (temporary files go in the scratch directory %s)", b.Scratch)
	}
	instead += "; host setup and work across factories are done from a session started outside every factory."
	return &Refusal{RuleOutsideFactory,
		fmt.Sprintf("The write is outside this factory's boundary (%s); a factory session writes only in the factory's own checkouts, worktrees, runtime and scratch directory, in every mode.", b),
		target, instead}
}

type ShellContainment struct {
	Roots []string `json:"roots"`
	Shell string   `json:"shell"`
}

const ShellTripwire = "tripwire"

func (b Boundary) Containment() ShellContainment {
	return ShellContainment{Roots: b.Roots(), Shell: ShellTripwire}
}

func FactoryContainment(root string) (ShellContainment, error) {
	b, err := LoadBoundary(root, filepath.Join(root, ".satelle", "runtime"))
	if err != nil {
		return ShellContainment{}, err
	}
	return b.Containment(), nil
}

func (c ShellContainment) Line() string {
	return fmt.Sprintf("Containment is the factory boundary: %s. A file-tool write outside it is refused in every mode, observe included (rule %s); shell writes are watched by the %s, which holds the bound item on a new entry outside the boundary after a shell call. Satelle configures no OS sandbox.", strings.Join(c.Roots, ", "), RuleOutsideFactory, c.Shell)
}

const SettingsEnv = "SATELLE_SETTINGS"
