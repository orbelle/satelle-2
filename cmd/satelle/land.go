package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/policy"
)

// landCommand is the owner's stand-in for the driver at an agent-less land
// station. It runs the land command from the applied policy, then records
// the control-branch tip only when that tip contains the reviewed revision
// and the same .satelle tree. Git stays in this command; the ledger records
// the sha.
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
	f, actor, err := openLedger(dir, g.actor)
	if err != nil {
		return err
	}
	snap, err := f.Snapshot()
	if err != nil {
		return err
	}
	if err := ownerLand(snap, actor); err != nil {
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
	if err := runLand(ctx, repo, loaded.Revision, command, id); err != nil {
		return refused(err)
	}
	control := snap.Policy.Branch
	if control == "" {
		control = factory.DefaultBranch
	}
	tip, err := gitLine(repo, "rev-parse", "--verify", "--end-of-options", "refs/heads/"+control+"^{commit}")
	if err != nil {
		return refused(fmt.Errorf("the control branch %s has no tip: %w", control, err))
	}
	if !slices.Contains(policy.MainTips(repo, control), tip) {
		return refused(fmt.Errorf("%s is not the tip of %s", tip, control))
	}
	ancestor, err := gitAncestor(repo, reviewed.Revision, tip)
	if err != nil {
		return refused(err)
	}
	if !ancestor {
		return refused(fmt.Errorf("reviewed revision %s is not an ancestor of %s; the landing was not recorded", reviewed.Revision, tip))
	}
	tipTree, err := gitLine(repo, "rev-parse", "--verify", "--end-of-options", tip+":.satelle")
	if err != nil {
		return refused(fmt.Errorf("%s has no .satelle tree: %w", tip, err))
	}
	reviewedTree, err := gitLine(repo, "rev-parse", "--verify", "--end-of-options", reviewed.Revision+":.satelle")
	if err != nil {
		return refused(fmt.Errorf("reviewed revision %s has no .satelle tree: %w", reviewed.Revision, err))
	}
	if tipTree != reviewedTree {
		return refused(fmt.Errorf("the .satelle tree at %s differs from the reviewed revision %s; the landing was not recorded", tip, reviewed.Revision))
	}
	if err := f.RecordLanding(actor, id, 0, tip); err != nil {
		return refused(err)
	}
	fmt.Printf("landed %s at %s (reviewed %s)\n", id, tip, reviewed.Revision)
	return nil
}

func ownerLand(snap *factory.State, actor string) error {
	p, ok := snap.Authority[actor]
	switch {
	case !ok:
		return fmt.Errorf("principal %q is not declared; until the driver performs it, landing needs a person with role owner", actor)
	case !p.Person:
		return fmt.Errorf("principal %q is an agent; until the driver performs it, a person with role owner lands", actor)
	case !slices.Contains(p.Roles, "owner"):
		return fmt.Errorf("principal %q lacks role owner, which landing needs until the driver performs it", actor)
	}
	return nil
}

// runLand runs the member command in the control repository. The item id is
// $1 and SATELLE_ITEM, so the command can name the story branch either way.
// A command naming {scripts} or SATELLE_SCRIPTS runs the policy revision's
// .satelle/scripts, materialised from Git into a private directory, never
// the working tree's copies.
func runLand(ctx context.Context, repo, revision, command, id string) error {
	env := landEnv(id)
	if policy.UsesScripts(command) {
		scripts, err := policy.MaterialiseScripts(repo, revision)
		if err != nil {
			return fmt.Errorf("land command not run: %w", err)
		}
		defer scripts.Remove()
		command = scripts.Expand(command)
		env = append(env, scripts.Env())
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", command, "satelle-land", id)
	cmd.Dir = repo
	cmd.Env = env
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(output.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("land command failed: %s", msg)
	}
	return nil
}

func landEnv(id string) []string {
	var env []string
	for _, v := range os.Environ() {
		if strings.HasPrefix(v, "SATELLE_") || gitExcluded(v) {
			continue
		}
		env = append(env, v)
	}
	return append(env, "GIT_NO_REPLACE_OBJECTS=1", "SATELLE_ITEM="+id)
}

func gitExcluded(v string) bool {
	for _, p := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX", "GIT_PREFIX", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE", "GIT_COMMON", "GIT_NAMESPACE"} {
		if strings.HasPrefix(v, p) {
			return true
		}
	}
	return false
}

func gitCmd(repo string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GIT_") {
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
