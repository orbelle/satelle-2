package driver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const OrchestratorRelaunch = 10 * time.Minute

const workerOrchestratorBrief = "This session is the factory's orchestrator. The hub allocated the orchestrator role to this worker because no person-signed-in orchestrator session is live. Run satelle status, then raise, confirm, route, resume, return and land the factory's stories with satelle commands; never perform a station's work yourself. The role ends when a person signs in, and this session is stopped then."

type OrchestratorLedger interface {
	SweepOrchestrators(actor string) (*factory.OrchestratorAllocation, error)
	OpenOrchestrator(actor string, a hub.OrchestratorArgs) (hub.OrchestratorGrant, error)
	CloseOrchestrator(actor, principal string) error
}

type OrchestratorLauncher func(dir string, env []string, pol *policy.Policy) (*exec.Cmd, error)

type orchestratorRun struct {
	principal, token string
	until            int64
	started          time.Time
	cmd              *exec.Cmd
	done             chan struct{}
}

func (r *orchestratorRun) running() bool {
	if r == nil || r.done == nil {
		return false
	}
	select {
	case <-r.done:
		return false
	default:
		return true
	}
}

var _ = registerSweepPass(sweepPass{Name: "orchestrators", New: func(d *Driver) func(context.Context, sweepStep) {
	return func(_ context.Context, step sweepStep) { d.sweepOrchestrators(step) }
}})

func (d *Driver) orchestrating() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.orch != nil
}

func (d *Driver) sweepOrchestrators(step sweepStep) {
	if !d.AllocateOrchestrator {
		return
	}
	l, ok := d.primaryLedger().(OrchestratorLedger)
	if !ok || step.State == nil {
		return
	}
	s := step.State
	now := d.Factory.Now().UnixMilli()
	host := s.AllocatedHost(now)
	if step.Primary && s.OrchestratorSweepDue(now) {
		a, err := l.SweepOrchestrators(d.Actor)
		if err != nil {
			d.logf("orchestrator sweep: %v", err)
			return
		}
		host = ""
		if a != nil {
			host = a.Host
			d.logf("orchestrator role allocated to worker %s on %s", a.Worker, a.Host)
		}
	}
	if host == d.host() {
		d.runOrchestrator(l, s, step.Policy, now)
		return
	}
	d.endOrchestrator(l, "the orchestrator role is no longer allocated to this host")
}

func (d *Driver) runOrchestrator(l OrchestratorLedger, s *factory.State, pol *policy.Policy, now int64) {
	d.mu.Lock()
	run := d.orch
	d.mu.Unlock()
	switch {
	case run == nil:
		run = &orchestratorRun{}
	case run.running() && run.until-now > factory.OrchestratorLive.Milliseconds()/2:
		return
	case !run.running() && !run.started.IsZero() && time.Since(run.started) < OrchestratorRelaunch && run.until-now > factory.OrchestratorLive.Milliseconds()/2:
		return
	}
	g, err := l.OpenOrchestrator(d.Actor, hub.OrchestratorArgs{Host: d.host()})
	if err != nil {
		d.logf("orchestrator session on %s: %v", d.host(), err)
		return
	}
	path := d.orchestratorCredential()
	if err := writeSecret(path, g.Token); err != nil {
		d.logf("orchestrator session credential: %v", err)
		return
	}
	run.principal, run.token, run.until = g.Principal, path, g.Until
	d.mu.Lock()
	d.orch = run
	d.mu.Unlock()
	if run.running() {
		return
	}
	cmd, err := d.orchestratorCommand(pol, g.Principal, path)
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		d.logf("orchestrator session %s on %s: not started: %v", g.Principal, d.host(), err)
		run.started = time.Now()
		return
	}
	run.cmd, run.started, run.done = cmd, time.Now(), make(chan struct{})
	done := run.done
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	d.logf("orchestrator session %s started on %s (pid %d)", g.Principal, d.host(), cmd.Process.Pid)
}

func (d *Driver) endOrchestrator(l OrchestratorLedger, why string) {
	d.mu.Lock()
	run := d.orch
	d.orch = nil
	d.mu.Unlock()
	if run == nil {
		return
	}
	if run.running() && run.cmd.Process != nil {
		_ = run.cmd.Process.Kill()
		<-run.done
	}
	if run.principal != "" {
		if err := l.CloseOrchestrator(d.Actor, run.principal); err != nil {
			d.logf("orchestrator session %s: close: %v", run.principal, err)
		}
	}
	_ = os.Remove(run.token)
	d.logf("orchestrator session %s on %s stopped: %s; this host works stories again", run.principal, d.host(), why)
}

func (d *Driver) orchestratorCredential() string {
	return filepath.Join(d.runtime(), "credentials", "orchestrator-"+d.host())
}

func (d *Driver) orchestratorCommand(pol *policy.Policy, principal, token string) (*exec.Cmd, error) {
	env := []string{"SATELLE_ORCHESTRATOR=" + principal, "SATELLE_TOKEN_FILE=" + token, "SATELLE_ITEM=", "SATELLE_EPOCH=", "SATELLE_AGENT=", "SATELLE_RECOVERY=", "SATELLE_PRINCIPAL=", "SATELLE_SESSION=" + principal}
	if d.Bin != "" {
		env = append(env, "SATELLE_BIN="+d.Bin, "PATH="+SessionPATH(d.Control, d.Bin, os.Getenv("PATH")))
	}
	launch := d.LaunchOrchestrator
	if launch == nil {
		launch = HeadlessOrchestrator
	}
	cmd, err := launch(d.Control, env, pol)
	if err != nil {
		return nil, err
	}
	cmd.Dir = cmp.Or(cmd.Dir, d.Control)
	base := cmd.Env
	if base == nil {
		base = os.Environ()
	}
	cmd.Env = ApplyEnv(base, env)
	return cmd, nil
}

func HeadlessOrchestrator(dir string, env []string, pol *policy.Policy) (*exec.Cmd, error) {
	name := "claude"
	if pol != nil && pol.Orchestrator.Harness != "" {
		name = pol.Orchestrator.Harness
	}
	h, ok := kernel.LookupHarness(name)
	if !ok || len(h.Headless.Flags) == 0 {
		return nil, fmt.Errorf("harness %s has no headless mode, so this worker runs no orchestrator session on it", name)
	}
	program := h.Program
	if pol != nil {
		program = pol.HarnessProgram(name)
	}
	argv := []string{program, h.Headless.Flags[0], workerOrchestratorBrief}
	if h.Headless.PermissionFlag != "" && h.Headless.RunMode != "" {
		argv = append(argv, h.Headless.PermissionFlag, h.Headless.RunMode)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	return cmd, nil
}

func writeSecret(path, token string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".orchestrator-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(token)
	if err = errors.Join(err, tmp.Chmod(0o600), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
