package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/agentcheck"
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
		return doctorAgents(os.Stdout, repo, opts.Policy, *live, *timeout)
	}
	if cfg, err := readSettings(project); err == nil && cfg != nil {
		serviceDoctor(os.Stdout, repo, cfg.Name)
	}
	err = hook.Doctor(os.Stdout, opts, probes)
	if line := archiveAdvisory(finishedStoryFiles(s, project)); line != "" {
		fmt.Println(line)
	}
	return errors.Join(err, checkObservations(os.Stdout, s))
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

// printLedger reports where this host's local ledger is kept: the store
// kind, its size on disk, the head and the last sequence verified (AC8). A
// joined checkout keeps a replica instead and prints nothing here.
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

// humanBytes prints a size in bytes, KB or MB (powers of 1000).
func humanBytes(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1f KB", float64(n)/1e3)
	}
	return fmt.Sprintf("%d bytes", n)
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
