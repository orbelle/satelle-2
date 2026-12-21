package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/policy"
)

func resumeCommand(args []string, g globals) error {
	const use = "usage: satelle resume ITEM --why REASON [--return]"
	if os.Getenv("SATELLE_ITEM") != "" {
		return refused(errors.New("resume runs outside a lease (role orchestrator, or a person with role operator or owner); SATELLE_ITEM is set, so this session works an item"))
	}
	var item, why string
	rework := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, value, inline := strings.Cut(arg, "=")
		key := strings.TrimLeft(name, "-")
		switch {
		case strings.HasPrefix(arg, "-") && key == "to":
			return refused(errors.New("a resume names no station: --return queues the item at its held station's declared return"))
		case strings.HasPrefix(arg, "-") && key == "return" && !inline:
			rework = true
			continue
		case strings.HasPrefix(arg, "-") && key == "why":
			if !inline {
				if i+1 >= len(args) {
					return errors.New(use)
				}
				i++
				value = args[i]
			}
			why = value
			continue
		}
		if strings.HasPrefix(arg, "-") || item != "" {
			return errors.New(use)
		}
		item = arg
	}
	if item == "" {
		return errors.New(use)
	}
	if strings.TrimSpace(why) == "" {
		return refused(errors.New("a resume names why: --why REASON"))
	}
	dir, project, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	s, err := f.Snapshot()
	if err != nil {
		return err
	}
	r := factory.Resume{Rework: rework, Why: why}
	it := s.Items[item]
	if factory.ResumeCause(it) == factory.ResumeRebase && s.Policy != nil {
		if project == "" {
			return refused(errors.New("resuming a rebase hold checks the story branch against main: run it inside the control repository"))
		}
		if r.Tip, r.Main, err = rebaseResolved(project, s.Policy.Revision, it); err != nil {
			return refused(err)
		}
	}
	if err := f.Resume(actor, item, r); err != nil {
		return refused(err)
	}
	s, err = f.Snapshot()
	if err != nil {
		return err
	}
	if at := s.Items[item]; at.InInbox() {
		fmt.Printf("%s resumed in the inbox by %s (one more set of rounds; satelle story revise FILE --why REASON resubmits it): %s\n", item, actor, strings.TrimSpace(why))
	} else {
		fmt.Printf("%s resumed at %s by %s (rounds reset): %s\n", item, at.Station, actor, strings.TrimSpace(why))
	}
	return nil
}

func rebaseResolved(project, revision string, it *factory.Item) (string, string, error) {
	control := filepath.Dir(project)
	pol, err := policy.Load(control, revision)
	if err != nil {
		return "", "", fmt.Errorf("applied policy %s: %w", revision, err)
	}
	checkout, _, err := memberPlace(control, it.Member)
	if err != nil {
		return "", "", err
	}
	mainBranch := cmp.Or(pol.Members[it.Member].Main, "main")
	branch := gitx.StoryBranch(it.ID)
	if it.Git != nil {
		branch = cmp.Or(it.Git.Branch, branch)
	}
	main, err := gitx.Fetch(checkout, "origin", mainBranch)
	if err != nil {
		return "", "", fmt.Errorf("the member main %s cannot be fetched: %w", mainBranch, err)
	}
	tip, err := gitx.Fetch(checkout, "origin", branch)
	if err != nil {
		return "", "", fmt.Errorf("the story branch %s cannot be fetched: %w", branch, err)
	}
	paths, err := gitx.MergeConflicts(checkout, main, tip)
	if err != nil {
		return "", "", fmt.Errorf("%s cannot be checked against %s: %w", branch, mainBranch, err)
	}
	if len(paths) > 0 {
		return "", "", fmt.Errorf("%s at %s still conflicts with %s at %s in %s; merge %s into the branch, resolve the conflicts and push it, then resume; the hold stays",
			branch, shortRev(tip), mainBranch, shortRev(main), strings.Join(paths, ", "), mainBranch)
	}
	return tip, main, nil
}
