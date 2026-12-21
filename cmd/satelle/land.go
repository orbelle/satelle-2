package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/policy"
)

func landCommand(ctx context.Context, args []string, g globals) error {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return errors.New("usage: satelle land ITEM")
	}
	id := args[0]
	dir, project, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	if project == "" {
		return errors.New("satelle land needs the control repository: run it inside the repository whose .satelle/ holds satelle.toml")
	}
	repo := filepath.Dir(project)
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	snap, err := f.Snapshot()
	if err != nil {
		return err
	}
	if err := snap.MayLand(actor, id); err != nil {
		return refused(err)
	}
	it := snap.Items[id]
	if it == nil || snap.Policy == nil {
		return refused(fmt.Errorf("%s is not at a land station", id))
	}
	flow, ok := snap.Policy.Workflows[it.Workflow]
	st, declared := flow.Stations[it.Station]
	next := flow.Stations[st.Next]
	if !ok || !declared || st.Command == "" || next.Action != "apply" {
		return refused(fmt.Errorf("%s is not at a land station whose next action is apply", id))
	}
	reviewed, ok := snap.ReviewPresentation(id)
	if !ok || reviewed.Revision == "" {
		return refused(fmt.Errorf("%s has no reviewed revision to land", id))
	}
	loaded, err := policy.Load(repo, snap.Policy.Revision)
	if err != nil {
		return err
	}
	member := it.Member
	if member == "" {
		member = "self"
	}
	command := strings.TrimSpace(loaded.Members[member].Commands[st.Command])
	if command == "" {
		return refused(fmt.Errorf("%s: member %s does not declare command %s", id, member, st.Command))
	}
	vars := landVarsOf(repo, id, reviewed.Revision, cmp.Or(loaded.Members[member].Main, "main"))
	if err := runLand(ctx, repo, loaded.Revision, command, vars); err != nil {
		return refused(err)
	}
	control := snap.Policy.Branch
	if control == "" {
		control = factory.DefaultBranch
	}
	tip, err := driver.LandedTip(repo, control, reviewed.Revision)
	if err != nil {
		return refused(err)
	}
	if err := f.RecordLanding(actor, id, 0, tip); err != nil {
		return refused(err)
	}
	fmt.Printf("landed %s at %s (reviewed %s)\n", id, tip, reviewed.Revision)
	return nil
}

var landVarsOf = driver.LandVarsOf

func runLand(ctx context.Context, repo, revision, command string, vars policy.LandVars) error {
	_, err := driver.RunLand(ctx, repo, revision, command, vars)
	return err
}

func gitCmd(repo string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GIT_") || gitx.ConfigEntry(v) {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_NO_REPLACE_OBJECTS=1")
	return cmd
}

func gitLine(repo string, args ...string) (string, error) {
	out, err := gitCmd(repo, args...).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func gitAncestor(repo, older, newer string) (bool, error) {
	cmd := gitCmd(repo, "merge-base", "--is-ancestor", older, newer)
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return false, fmt.Errorf("git merge-base: %w", err)
}
