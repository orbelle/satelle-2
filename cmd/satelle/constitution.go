package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
	"github.com/orbelle/satelle/v2/worktree"
)

const constitutionUsage = "usage: satelle constitution [--member MEMBER]"

// constitutionCommand is satelle constitution [--member M]: the factory's
// constitution, then the member's, read with git show at the applied policy
// revision, never from the working tree (SPEC 22.2).
func constitutionCommand(args []string, g globals) error {
	flags := flag.NewFlagSet("constitution", flag.ContinueOnError)
	member := flags.String("member", "", "also print this member's constitution, after the factory's")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return errors.New(constitutionUsage)
	}
	control, dir, err := constitutionControl(g)
	if err != nil {
		return err
	}
	s, err := replica.Snapshot(dir)
	if errors.Is(err, os.ErrNotExist) || err == nil && s.Policy == nil {
		return errors.New("no policy is applied, so no constitution governs yet (satelle policy apply REV)")
	}
	if err != nil {
		return err
	}
	return printConstitution(os.Stdout, control, s.Policy.Revision, *member)
}

// constitutionControl finds the control repository and its ledger: from
// -dir, from the control checkout, from a story worktree's pointer, or
// from a member checkout's factory pointer.
func constitutionControl(g globals) (control, dir string, err error) {
	if g.dir == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", "", err
		}
		if ptr, _, ok := worktree.ReadPointer(cwd); ok {
			return filepath.Dir(ptr.Project), filepath.Join(ptr.Project, "runtime"), nil
		}
		if m, ok := memberCheckout(cwd); ok {
			return filepath.Dir(m.project), filepath.Join(m.project, "runtime"), nil
		}
	}
	dir, project, err := ledgerPaths(g.dir)
	if err != nil {
		return "", "", err
	}
	if project == "" {
		return "", "", errors.New("satelle constitution needs the control repository: run it in the repository whose .satelle/ holds satelle.toml, in a member checkout or in a story worktree")
	}
	return filepath.Dir(project), dir, nil
}

// printConstitution writes the constitutions a session of member receives
// at revision rev of control: the factory's, then the member's, each under a
// heading naming its file. member "" or self is the factory's only. The
// last line states the composed text's size in bytes and how many
// constitution-overlap advisories the member's constitution draws.
func printConstitution(w io.Writer, control, rev, member string) error {
	p, err := policy.Load(control, rev)
	if err != nil {
		return fmt.Errorf("applied policy %s: %w", shortRev(rev), err)
	}
	if _, ok := p.Members[member]; member != "" && member != "self" && !ok {
		return fmt.Errorf("member %q is not declared in the applied policy %s", member, shortRev(rev))
	}
	cs := p.Composed(member)
	for _, c := range cs {
		if c.Invalid != "" {
			return fmt.Errorf("%s at %s: %s", c.File, shortRev(rev), c.Invalid)
		}
	}
	fmt.Fprintf(w, "# Constitution at applied policy %s\n\n", shortRev(rev))
	if len(cs) == 0 || cs[0].Member != "" {
		fmt.Fprintf(w, "(no .satelle/%s at the applied revision)\n\n", kernel.FactoryConstitution)
	}
	composed := policy.Format(cs)
	if _, err := io.WriteString(w, composed); err != nil {
		return err
	}
	name := kernel.ConstitutionPath(member)
	if name != kernel.FactoryConstitution {
		if _, ok := p.Constitutions[name]; !ok {
			fmt.Fprintf(w, "\n(no .satelle/%s at the applied revision: member %s has only the factory's)\n", name, member)
		}
	}
	overlaps := 0
	for _, d := range p.ConstitutionOverlaps() {
		if d.File == ".satelle/"+name {
			overlaps++
		}
	}
	_, err = fmt.Fprintf(w, "\nComposed: %d bytes, %d constitution-overlap advisories%s.\n", len(composed), overlaps, forMember(member))
	return err
}

// forMember names the member a summary is for, or nothing for the
// factory's own constitution.
func forMember(member string) string {
	if member == "" || member == "self" {
		return " (the factory's constitution only)"
	}
	return " for member " + member
}
