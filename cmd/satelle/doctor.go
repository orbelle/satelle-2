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
	"time"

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
	held := flags.Bool("replica", false, "re-hash every event the replica holds against its chain index and compare the index with the hub")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *timeout <= 0 {
		return errors.New("usage: satelle doctor [--command ARGV]... | satelle doctor --agents [--live] [--timeout D] | satelle doctor --replica")
	}
	if *held {
		dir, _, err := ledgerPaths(g.dir)
		if err != nil {
			return err
		}
		return doctorReplica(context.Background(), os.Stdout, dir)
	}
	*agents = *agents || *live
	dir, project, err := ledgerPaths(g.dir)
	if err != nil {
		return errors.Join(hostChecksWithoutLedger(os.Stdout, g), err)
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
	if err := printHostChecks(os.Stdout, repo, dir); err != nil {
		return err
	}
	doctorHookBinary(os.Stdout, repo)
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
	fmt.Println(containmentLine(repo))
	if opts.Policy == nil || opts.Policy.Requires("claude") {
		err = hook.Doctor(os.Stdout, opts, probes)
	}
	if line := archiveAdvisory(finishedStoryFiles(s, project)); line != "" {
		fmt.Println(line)
	}
	checks := runDoctorChecks(os.Stdout, doctorFacts{Repo: repo, Dir: dir, Project: project, State: s, Policy: opts.Policy})
	return errors.Join(err, checks, checkObservations(os.Stdout, s))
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

func doctorReplica(ctx context.Context, w io.Writer, dir string) error {
	s, err := replica.Open(dir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rep, err := s.Doctor(ctx)
	if err != nil {
		return err
	}
	return printReplicaDoctor(w, rep)
}

func printReplicaDoctor(w io.Writer, rep replica.DoctorReport) error {
	fmt.Fprintf(w, "replica: %s, head %d %s\n", humanBytes(rep.Size), rep.Head.Seq, rep.Head.Hash)
	fmt.Fprintf(w, "replica: %d items held, %d stubs, %d index rows, %d event bodies (%d pinned)\n", rep.Held, rep.Stubs, rep.Index, rep.Bodies, rep.Pinned)
	var bad []error
	if rep.FirstBad != 0 {
		fmt.Fprintf(w, "replica: bodies: %s\n", rep.Problem)
		bad = append(bad, errors.New(rep.Problem))
	} else {
		fmt.Fprintf(w, "replica: bodies: all %d re-hash to their index rows\n", rep.Bodies)
	}
	const reset = "inspect both heads, then a person may run satelle pull --reset"
	var diverged string
	switch {
	case rep.Unreachable != nil:
		fmt.Fprintf(w, "replica: hub: unreachable, the index was not compared: %v\n", rep.Unreachable)
	case rep.Refused != nil:
		msg := fmt.Sprintf("hub: the hub refused the comparison, the index was not compared: %v", rep.Refused)
		fmt.Fprintf(w, "replica: %s\n", msg)
		bad = append(bad, errors.New(msg))
	case rep.Agrees:
		fmt.Fprintf(w, "replica: hub %s at %d: the index agrees with the hub\n", rep.Hub.Hub, rep.Hub.Head.Seq)
	case rep.OtherHub:
		diverged = fmt.Sprintf("hub %s at %d is not the hub this replica follows; %s", rep.Hub.Hub, rep.Hub.Head.Seq, reset)
	case rep.HubBehind:
		diverged = fmt.Sprintf("hub %s is at %d %s, behind the replica at %d, whose index row there is %q; the hub lost events the replica holds, %s",
			rep.Hub.Hub, rep.Hub.Head.Seq, rep.Hub.Head.Hash, rep.Head.Seq, rep.IndexHash, reset)
	default:
		diverged = fmt.Sprintf("hub %s at %d: at the replica's head %d the hub has %q and the index row is %q; the replica diverged, %s",
			rep.Hub.Hub, rep.Hub.Head.Seq, rep.Compared, rep.HubHash, rep.IndexHash, reset)
	}
	if diverged != "" {
		fmt.Fprintf(w, "replica: %s\n", diverged)
		bad = append(bad, errors.New(diverged))
	}
	return errors.Join(bad...)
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
	case rt.NoReload && reloads:
		fmt.Fprintf(w, "upgrade: satelle serve (pid %d) runs %s with no binary reload (self-reload was unavailable when it started, or it runs once), so [driver] reload does not move it and rollback does not apply: it runs its build until it starts again\n",
			rt.PID, rt.Path)
	case rt.NoReload:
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
