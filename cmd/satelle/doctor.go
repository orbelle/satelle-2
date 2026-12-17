package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/agentcheck"
	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

func doctorCommand(args []string, g globals) error {
	flags := flag.NewFlagSet("doctor", flag.ContinueOnError)
	var probes []string
	flags.Func("command", "also evaluate this sample argv (repeatable; never executed)", func(s string) error { probes = append(probes, s); return nil })
	agents := flags.Bool("agents", false, "check that every agent in agents.toml can run as configured on this host")
	live := flags.Bool("live", false, "with --agents, launch each agent in use once with a tiny prompt (implies --agents)")
	timeout := flags.Duration("timeout", agentcheck.DefaultTimeout, "bound on each --live launch")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *timeout <= 0 {
		return errors.New("usage: satelle doctor [--command ARGV]... | satelle doctor --agents [--live] [--timeout D]")
	}
	*agents = *agents || *live
	dir, project, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	if project == "" {
		return errors.New("doctor needs a project repository")
	}
	repo, err := filepath.Abs(filepath.Dir(project))
	if err != nil {
		return err
	}
	if notice := updateNotice(true); notice != "" {
		fmt.Println(notice)
	}
	opts := installOptions(repo)
	s, err := replica.Snapshot(dir)
	if err != nil {
		return err
	}
	if err := printLedger(os.Stdout, dir); err != nil {
		return err
	}
	if applied := s.Policy; applied != nil {
		opts.Policy, err = policy.Load(repo, applied.Revision)
		if err != nil {
			return err
		}
		printReload(os.Stdout, opts.Policy.Driver)
		for _, tip := range policy.MainTips(repo, applied.Branch) {
			if tip != applied.Revision {
				fmt.Printf("drift: %s tip %s differs from applied policy %s\n", applied.Branch, tip, applied.Revision)
			}
		}
	}
	if *agents {
		if opts.Policy == nil {
			return errors.New("doctor --agents needs an applied policy: no agents are declared until one is applied")
		}
		return doctorAgents(os.Stdout, repo, dir, opts.Policy, s, *live, *timeout)
	}
	hubSettings, err := policy.LoadHubSettings(repo)
	if err != nil {
		return err
	}
	fmt.Println(ledgerEnforcement(dir, hubSettings.Hub, sessionsAccount()))
	reportUpgrade(os.Stdout, repo, opts.Policy)
	if cfg, err := readSettings(project); err == nil && cfg != nil {
		serviceDoctor(os.Stdout, repo, cfg.Name, opts.Policy != nil && opts.Policy.Driver.ReloadsOn(kernel.ReloadBinary))
	}
	if opts.Policy != nil {
		doctorHarnesses(context.Background(), os.Stdout, repo, opts.Policy, nil)
	}
	for _, harness := range hook.Harnesses(opts.Policy) {
		fmt.Println(hook.Containment(harness, hook.ClaudeSettings(repo)...).Line())
	}
	if opts.Policy == nil || opts.Policy.Requires("claude") {
		err = hook.Doctor(os.Stdout, opts, probes)
	}
	if line := archiveAdvisory(finishedStoryFiles(s, project)); line != "" {
		fmt.Println(line)
	}
	return errors.Join(err, checkObservations(os.Stdout, s))
}

func doctorHarnesses(ctx context.Context, w io.Writer, repo string, p *policy.Policy, lookPath func(string) (string, error)) {
	required := p.RequiredHarnesses()
	fmt.Fprintf(w, "harnesses required: %s\n", orNoneList(required))
	for _, name := range required {
		h, registered := kernel.LookupHarness(name)
		if !registered {
			fmt.Fprintf(w, "harness %s: not registered (registered: %s); Satelle configures nothing for it\n", name, strings.Join(kernel.HarnessNames(), ", "))
			continue
		}
		config := "not built yet (" + h.Orchestrator.Pending + " adds it)"
		if h.Built() {
			state, path := hook.OrchestratorStateFor(repo, p, name)
			config = fmt.Sprintf("orchestrator settings %s for %s (%s)", state, short(p.Revision), path)
			if state != hook.SettingsCurrent {
				config += "; run satelle install"
			}
		}
		fmt.Fprintf(w, "harness %s: configuration: %s\n", name, config)
		cli := agentcheck.CheckCLI(ctx, name, p.HarnessProgram(name), lookPath)
		fmt.Fprintf(w, "harness %s: %s\n", name, cli.Line())
		if h.Built() && !h.Hooks {
			reportOrchestratorHost(w, repo, name, cli.Version)
		}
	}
	configured, err := configuredHarnesses(repo)
	if err != nil {
		fmt.Fprintf(w, "harness configuration: %v\n", err)
		return
	}
	for _, name := range configured {
		if !slices.Contains(required, name) {
			fmt.Fprintf(w, "harness %s: not required, but Satelle's configuration for it remains (%s); satelle install removes it\n", name, hook.ManifestFile)
		}
	}
}

// checkObservations verifies the hub's observation log against its own
// chain of line hashes and the observe.anchor events in the ledger (SPEC
// 9.4); a replica holds no log and checks nothing. A log that no longer
// hashes to its anchors is reported as tampered, naming the first line,
// and doctor exits non-zero.
func checkObservations(w io.Writer, s *factory.State) error {
	n, err := s.VerifyObservations()
	if err != nil {
		fmt.Fprintf(w, "observations: %v\n", err)
		return err
	}
	if n > 0 {
		fmt.Fprintf(w, "observations: %d lines in the observation log, chained and matching their anchors\n", n)
	}
	return nil
}

func printLedger(w io.Writer, dir string) error {
	if _, err := os.Lstat(filepath.Join(dir, "replica")); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if held, err := factory.HasLedger(dir); err != nil || !held {
		return err
	}
	info, err := (&factory.Factory{Dir: dir}).Describe()
	if err != nil {
		return fmt.Errorf("ledger: %w", err)
	}
	fmt.Fprintf(w, "ledger: %s store %s, %s, head %d %s, verified to %d\n",
		info.Kind, info.Path, humanBytes(info.Size), info.Head.Seq, info.Head.Hash, info.Verified)
	return nil
}

func humanBytes(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1f KB", float64(n)/1e3)
	}
	return fmt.Sprintf("%d bytes", n)
}

// reportUpgrade reports a binary upgrade attempt still unsettled
// (runtime/driver-upgrade.json: the install contract refuses to replace
// satelle.prev meanwhile) and, when serve reloads its binary, whether its
// rollback is guarded from outside the binary or best effort.
func reportUpgrade(w io.Writer, repo string, pol *policy.Policy) {
	a, err := driver.ReadAttempt(repo)
	switch {
	case err != nil:
		fmt.Fprintf(w, "upgrade: the attempt file cannot be read: %v\n", err)
	case a != nil:
		fmt.Fprintf(w, "upgrade: unsettled attempt: %s; the install contract refuses to replace %s until satelle serve records driver.upgraded or driver.rolled-back for it\n",
			a.Describe(), a.Prev)
	}
	reloads := pol != nil && pol.Driver.ReloadsOn(kernel.ReloadBinary)
	rt, err := driver.ReadRuntime(repo)
	switch {
	case err != nil && reloads:
		fmt.Fprintln(w, "upgrade: [driver] reload lists binary but no satelle serve has recorded itself here (runtime/driver.json); rollback cannot be checked")
	case err != nil:
	case rt.Rollback != "":
		fmt.Fprintf(w, "upgrade: %s\n", rt.Rollback)
	case reloads && rt.Path != "":
		fmt.Fprintf(w, "upgrade: rollback guarded: serve runs %s under a unit with a watchdog, beside %s and %s%s\n",
			rt.Path, driver.GuardName, filepath.Base(rt.Path), driver.PrevSuffix)
	}
}

// printReload prints the applied policy's effective [driver] reload and
// whether it is the default or declared, and warns when serve would keep
// running its old build after its executable is rebuilt or updated.
func printReload(w io.Writer, d kernel.Driver) {
	fmt.Fprintf(w, "reload: %s\n", d.ReloadSummary())
	if !d.ReloadsOn(kernel.ReloadBinary) {
		fmt.Fprintln(w, "warning: [driver] reload does not list binary: satelle serve keeps running its old build after its executable is rebuilt or updated, while the CLI and hooks run the new one; add \"binary\" or remove reload to use the default")
	}
}
