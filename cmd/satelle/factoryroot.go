package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/worktree"
)

var rootFlag string

type governed struct {
	project string
	member  string
}

func factoryStart() (string, error) {
	if rootFlag != "" {
		return filepath.Abs(rootFlag)
	}
	return os.Getwd()
}

type errNoFactory struct{ dir string }

func (e errNoFactory) Error() string {
	return fmt.Sprintf("no factory governs %s: run the command in a factory's control checkout (the repository whose .satelle/ holds satelle.toml), in a checkout one lists as a member (satelle member add), or in a story worktree; or name the factory with --root DIR", e.dir)
}

func resolveFactory(start string) (governed, error) {
	if p, top, ok := worktree.ReadPointer(start); ok {
		return governed{project: p.Project, member: memberNamed(p.Project, top)}, nil
	}
	found, err := findProject(start)
	if err != nil {
		return governed{}, err
	}
	if found != "" {
		if main, ok := mainControl(found); ok {
			return governed{project: main, member: memberNamed(main, filepath.Dir(found))}, nil
		}
		return governed{project: found}, nil
	}
	top, err := gitx.TopLevel(start)
	if err != nil {
		return governed{}, errNoFactory{dir: start}
	}
	var listing []governed
	for _, project := range candidateControls(top) {
		if name := memberNamed(project, top); name != "" && !slices.ContainsFunc(listing, func(g governed) bool { return sameDir(g.project, project) }) {
			listing = append(listing, governed{project: project, member: name})
		}
	}
	switch len(listing) {
	case 0:
		return governed{}, errNoFactory{dir: start}
	case 1:
		return listing[0], nil
	}
	named := make([]string, len(listing))
	for i, g := range listing {
		named[i] = fmt.Sprintf("%s (member %s)", filepath.Dir(g.project), g.member)
	}
	return governed{}, refused(fmt.Errorf("%s is listed by %d control repositories on this host: %s; satelle does not pick one: name the factory with --root DIR, or remove the checkout from all but one members.local.toml",
		top, len(listing), strings.Join(named, " and ")))
}

func mainControl(found string) (string, bool) {
	if _, err := os.Lstat(filepath.Join(found, "runtime")); err == nil {
		return "", false
	}
	main, ok := mainCheckout(filepath.Dir(found))
	if !ok || sameDir(main, filepath.Dir(found)) {
		return "", false
	}
	project := filepath.Join(main, ".satelle")
	if _, err := os.Stat(filepath.Join(project, "satelle.toml")); err != nil {
		return "", false
	}
	return project, true
}

func mainCheckout(top string) (string, bool) {
	cd, err := gitx.CommonDir(top)
	if err != nil || filepath.Base(cd) != ".git" {
		return "", false
	}
	return filepath.Dir(cd), true
}

func candidateControls(top string) []string {
	var out []string
	if fp, _, ok := worktree.ReadFactoryPointer(top); ok {
		out = append(out, fp.All()...)
	}
	main, ok := mainCheckout(top)
	if !ok {
		main = top
	}
	entries, _ := os.ReadDir(filepath.Dir(main))
	for _, e := range entries {
		project := filepath.Join(filepath.Dir(main), e.Name(), ".satelle")
		if _, err := os.Stat(filepath.Join(project, "members.local.toml")); err == nil && !slices.Contains(out, project) {
			out = append(out, project)
		}
	}
	return out
}

func memberNamed(project, top string) string {
	paths, err := policy.LoadMemberPaths(filepath.Dir(project))
	if err != nil {
		return ""
	}
	main, ok := mainCheckout(top)
	if !ok {
		main = top
	}
	names := slices.Sorted(maps.Keys(paths.Members))
	for _, name := range names {
		if c := paths.Members[name].Checkout; c != "" && (sameDir(c, top) || sameDir(c, main)) {
			return name
		}
	}
	best, depth := "", -1
	for _, name := range names {
		if w := paths.Members[name].Worktrees; w != "" && within(w, top) && len(filepath.Clean(w)) > depth {
			best, depth = name, len(filepath.Clean(w))
		}
	}
	return best
}

func within(root, dir string) bool {
	r, errR := filepath.EvalSymlinks(root)
	d, errD := filepath.EvalSymlinks(dir)
	if errR != nil || errD != nil {
		return false
	}
	rel, err := filepath.Rel(r, d)
	return err == nil && filepath.IsLocal(rel)
}
