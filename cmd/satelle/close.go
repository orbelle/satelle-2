package main

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

const (
	storyCloseUse  = "usage: satelle story close ID --landed REV --why REASON (the owner, for a parked or waiting story whose work reached its member's main outside the factory)"
	storyCancelUse = "usage: satelle story cancel ID --why REASON [--superseded-by OTHER | --landed-at COMMIT] (an orchestrator with --superseded-by or --landed-at, else the owner)"
)

// storyFlags parses ID followed by the named string flags. A missing or
// blank --why is a refusal (exit 2): the ledger records nothing without it.
func storyFlags(args []string, use string, names ...string) (string, map[string]string, error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "", nil, errors.New(use)
	}
	flags := flag.NewFlagSet("story", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	values := map[string]*string{}
	for _, name := range names {
		values[name] = flags.String(name, "", "")
	}
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
		return "", nil, errors.New(use)
	}
	out := map[string]string{}
	for name, v := range values {
		out[name] = strings.TrimSpace(*v)
	}
	if out["why"] == "" {
		return "", nil, refused(errors.New("--why REASON is required: the ledger records why; " + use))
	}
	return args[0], out, nil
}

// personOnly refuses inside an item lease: closing and cancelling are a
// person's acts, never an agent session's.
func personOnly(act string) error {
	if os.Getenv("SATELLE_ITEM") != "" {
		return refused(fmt.Errorf("%s runs outside a lease; SATELLE_ITEM is set, so this session works an item", act))
	}
	return nil
}

// storyClose is satelle story close ID --landed REV --why REASON: REV must
// resolve in the member's checkout to a commit that is an ancestor of the
// member's main (local or origin), and is recorded as its full commit ID.
func storyClose(args []string, g globals) error {
	id, v, err := storyFlags(args, storyCloseUse, "landed", "why")
	if err != nil {
		return err
	}
	if v["landed"] == "" {
		return errors.New(storyCloseUse)
	}
	if err := personOnly("story close"); err != nil {
		return err
	}
	dir, project, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	if project == "" {
		return refused(errors.New("story close needs the control repository, to find the member's checkout: run it inside the repository whose .satelle/ holds satelle.toml"))
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	s, err := f.Snapshot()
	if err != nil {
		return err
	}
	it := s.Items[id]
	if it == nil || it.Kind != factory.StoryKind {
		return refused(fmt.Errorf("no story %s", id))
	}
	sha, main, err := landedOnMain(filepath.Dir(project), s, it.Member, v["landed"])
	if err != nil {
		return refused(err)
	}
	if err := f.CloseStory(actor, id, sha, v["why"]); err != nil {
		return refused(err)
	}
	fmt.Printf("%s closed as done at %s, on %s's %s (recorded by %s)\n", id, sha, it.Member, main, actor)
	return nil
}

// landedOnMain resolves rev in member's checkout on this host and checks
// it is an ancestor of the member's main branch, local or at origin. It
// returns the full commit ID and the branch.
func landedOnMain(control string, s *factory.State, member, rev string) (string, string, error) {
	main := factory.DefaultBranch
	if s.Policy != nil {
		pol, err := policy.Load(control, s.Policy.Revision)
		if err != nil {
			return "", "", fmt.Errorf("applied policy %s: %w", s.Policy.Revision, err)
		}
		main = cmp.Or(pol.Members[member].Main, main)
	}
	checkout, err := gate.Checkout(control, member)
	if err != nil {
		return "", "", fmt.Errorf("%w; run satelle member add %s --checkout PATH --worktrees PATH", err, member)
	}
	sha, err := gitLine(checkout, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if err != nil || sha == "" {
		return "", "", fmt.Errorf("%s is not a commit in member %s's checkout %s", rev, member, checkout)
	}
	tips := policy.MainTips(checkout, main)
	if len(tips) == 0 {
		return "", "", fmt.Errorf("member %s's checkout %s has no %s or origin/%s", member, checkout, main, main)
	}
	for _, tip := range tips {
		if ok, err := gitAncestor(checkout, sha, tip); err != nil {
			return "", "", err
		} else if ok {
			return sha, main, nil
		}
	}
	return "", "", fmt.Errorf("%s (%s) has not reached member %s's %s or origin/%s in %s; close only work that landed", rev, sha, member, main, main, checkout)
}

// storyCancel is satelle story cancel ID --why REASON [--superseded-by
// OTHER | --landed-at COMMIT]. COMMIT must be an ancestor of the story's
// member's main, local or at origin, and is recorded as its full commit ID.
func storyCancel(args []string, g globals) error {
	id, v, err := storyFlags(args, storyCancelUse, "why", "superseded-by", "landed-at")
	if err != nil {
		return err
	}
	if v["superseded-by"] != "" && v["landed-at"] != "" {
		return refused(errors.New("--superseded-by and --landed-at are not given together: a cancel names one piece of evidence; " + storyCancelUse))
	}
	if err := personOnly("story cancel"); err != nil {
		return err
	}
	dir, project, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	if rev := v["landed-at"]; rev != "" {
		return cancelLanded(f, actor, project, id, rev, v["why"])
	}
	if err := f.CancelStory(actor, id, v["why"], v["superseded-by"]); err != nil {
		return refused(err)
	}
	if other := v["superseded-by"]; other != "" {
		fmt.Printf("%s cancelled, superseded by %s (recorded by %s)\n", id, other, actor)
	} else {
		fmt.Printf("%s cancelled (recorded by %s)\n", id, actor)
	}
	return nil
}

func cancelLanded(f *replica.Store, actor, project, id, rev, why string) error {
	if project == "" {
		return refused(errors.New("story cancel --landed-at needs the control repository, to find the member's checkout: run it inside the repository whose .satelle/ holds satelle.toml"))
	}
	s, err := f.Snapshot()
	if err != nil {
		return err
	}
	it := s.Items[id]
	if it == nil || it.Kind != factory.StoryKind {
		return refused(fmt.Errorf("no story %s", id))
	}
	sha, main, err := landedOnMain(filepath.Dir(project), s, it.Member, rev)
	if err != nil {
		return refused(err)
	}
	if err := f.CancelLandedStory(actor, id, why, sha); err != nil {
		return refused(err)
	}
	fmt.Printf("%s cancelled, landed at %s on %s's %s (recorded by %s)\n", id, sha, it.Member, main, actor)
	return nil
}
