package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/agentcheck"
	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/worktree"
)

const orchestrateUsage = "usage: satelle orchestrate [--harness NAME] [-- ARGS...]"

func orchestrateCommand(args []string) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	cmd, err := orchestrator(cwd, args, os.Stderr)
	if err != nil {
		return err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exitStatus(exit.ExitCode())
		}
		return err
	}
	return nil
}

func orchestrator(cwd string, args []string, w io.Writer) (*exec.Cmd, error) {
	fs := flag.NewFlagSet("orchestrate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	name := fs.String("harness", "", "the harness to start the orchestrator on")
	if err := fs.Parse(args); err != nil {
		return nil, errors.New(orchestrateUsage)
	}
	extra := fs.Args()
	project, err := findProject(cwd)
	if err != nil {
		return nil, err
	}
	if project == "" {
		return nil, errors.New("no .satelle project found: run satelle orchestrate in the factory's control checkout")
	}
	root := filepath.Dir(project)
	if _, _, ok := worktree.ReadPointer(root); ok {
		return nil, fmt.Errorf("%s is a story worktree: run satelle orchestrate in the factory's control checkout", root)
	}
	rev, err := appliedRevision(root)
	if err != nil {
		return nil, err
	}
	if rev == "" {
		return nil, errors.New("no policy is applied here, so there are no orchestrator settings: apply the factory's policy, then run satelle install")
	}
	pol, err := policy.Load(root, rev)
	if err != nil {
		return nil, fmt.Errorf("applied policy %s: %w", rev, err)
	}
	required := pol.RequiredHarnesses()
	harness := *name
	if harness == "" {
		harness = pol.Orchestrator.Harness
	}
	if harness == "" {
		if !slices.Contains(required, "claude") {
			return nil, fmt.Errorf("no orchestrator harness given and claude is not required by this factory: name one of the required harnesses (%s) with --harness, or set [orchestrator] harness in satelle.toml through a process item", orNoneList(required))
		}
		harness = "claude"
	}
	if !slices.Contains(required, harness) {
		return nil, fmt.Errorf("harness %s is not required by this factory (required: %s); the orchestrator runs only on a required harness", harness, orNoneList(required))
	}
	h, registered := kernel.LookupHarness(harness)
	if !registered {
		return nil, fmt.Errorf("harness %s is not registered (registered: %s), so it has no orchestrator rendering", harness, strings.Join(kernel.HarnessNames(), ", "))
	}
	if !h.Built() {
		return nil, fmt.Errorf("harness %s: this build has no orchestrator rendering for it yet; %s adds it", harness, h.Orchestrator.Pending)
	}
	program := pol.HarnessProgram(harness)
	cli := agentcheck.CheckCLI(context.Background(), harness, program, nil)
	if cli.Problem != "" {
		return nil, fmt.Errorf("%s; Satelle installs no CLI", cli.Line())
	}
	state, path := hook.OrchestratorStateFor(root, pol, harness)
	if state != hook.SettingsCurrent {
		return nil, fmt.Errorf("the orchestrator settings %s are %s for the applied revision %s: run satelle install", path, state, short(rev))
	}
	args, err = hook.OrchestratorArgs(root, pol, harness)
	if err != nil {
		return nil, err
	}
	if !h.Hooks {
		reportOrchestratorHost(w, root, harness, cli.Version)
	}
	argv := append(append([]string{program}, args...), extra...)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = root
	withheld, err := orchestratorWithheld(project, pol)
	if err != nil {
		return nil, err
	}
	cmd.Env = driver.ApplyEnv(os.Environ(), append(withheld,
		hook.RoleEnv+"="+hook.OrchestratorRole,
		hook.OrchestratorRevisionEnv+"="+rev,
		hook.SettingsEnv+"="+path,
		"SATELLE_ITEM=", "SATELLE_EPOCH="))
	return cmd, nil
}

func orchestratorWithheld(project string, pol *policy.Policy) ([]string, error) {
	w := pol.Withheld("")
	if w.Empty() {
		return nil, nil
	}
	parent := filepath.Join(project, "runtime", "orchestrator")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(parent, "session-")
	if err != nil {
		return nil, err
	}
	env, err := driver.Withhold(w, dir)
	if err != nil {
		return nil, fmt.Errorf("the orchestrator's withheld credential directories cannot be prepared: %w", err)
	}
	return env, nil
}
