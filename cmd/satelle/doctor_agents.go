package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/agentcheck"
	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/judge"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/worktree"
)

// doctorAgents is satelle doctor --agents [--live]: every agent of the
// applied policy, checked on this host (package agentcheck). It never
// installs anything; with live it launches each agent in use once.
func doctorAgents(w io.Writer, repo, ledger string, pol *policy.Policy, s *factory.State, live bool, timeout time.Duration) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	o := agentcheck.Options{Process: pol.Process, Revision: pol.Revision, Timeout: timeout,
		Settings: filepath.Join(repo, ".satelle", "runtime", "harness", pol.Revision, "claude-settings.json"),
		Starts:   startSamples(ctx, repo, &factory.Factory{Dir: ledger}, pol, s)}
	if s != nil {
		o.Accepted = s.IsAccepted
	}
	agentcheck.HostLimits(w)
	o.ReviewSettings, o.ReviewSettingsErr = hook.ReviewSettings(pol, pol.Members["self"].Origin)
	if live {
		bin, _ := os.Executable()
		o.Live = liveProbes{control: repo, settings: o.Settings, reviewSettings: o.ReviewSettings, bin: bin}
		o.RunProbe = func(ctx context.Context, argv []string, timeout time.Duration) agentcheck.Outcome {
			r := driver.RunProbe(ctx, argv, repo, timeout)
			return agentcheck.Outcome{Output: r.Output, Exit: r.Exit, TimedOut: r.TimedOut, Err: r.Err}
		}
	}
	_, err := agentcheck.Check(ctx, w, o)
	return err
}

func startSamples(ctx context.Context, repo string, f *factory.Factory, pol *policy.Policy, s *factory.State) map[string]agentcheck.StartSample {
	out := map[string]agentcheck.StartSample{}
	if s == nil {
		return out
	}
	note := func(agent, id, station string, start kernel.Start) {
		if cur, seen := out[agent]; !seen || start.Total > cur.Start.Total {
			out[agent] = agentcheck.StartSample{Item: id, Station: station, Start: start}
		}
	}
	local, _ := policy.LoadLocal(repo)
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		flow, ok := pol.Workflows[it.Workflow]
		st, declared := flow.Stations[it.Station]
		if it.Done || it.Cancelled || !ok || !declared {
			continue
		}
		_, presented := s.ReviewPresentation(id)
		if judge.ReviewStation(st, pol) && (presented || !st.Performed()) {
			reviews, _ := judge.Starts(ctx, f, repo, pol, s, id)
			for _, agent := range slices.Sorted(maps.Keys(reviews)) {
				note(agent, id, it.Station+" gate "+reviews[agent].Gate, reviews[agent].Start)
			}
			continue
		}
		if !st.Performed() {
			continue
		}
		st.Risk = driver.RiskFor(&pol.Process, flow, it, st).Risk
		worktree := ""
		if local.Members[it.Member].Worktrees != "" {
			worktree = filepath.Join(local.Members[it.Member].Worktrees, it.ID)
		}
		_, start := driver.BriefFor(pol, s, repo, f.Blob, it, st, worktree, it.Epoch+1).Compose()
		for _, agent := range pol.Performers(st) {
			note(agent, id, it.Station, start)
		}
	}
	return out
}

// liveProbes runs doctor's live launches: a performer through the driver's
// headless start path in a throwaway worktree of the control checkout, a
// reviewer as the judge runner launches one in a throwaway empty git
// repository.
type liveProbes struct {
	control, settings, reviewSettings, bin string
}

// worktreeAdmin serializes the live performer probes' git worktree add
// and remove on the control checkout.
var worktreeAdmin sync.Mutex

func (l liveProbes) runtime() string { return filepath.Join(l.control, ".satelle", "runtime") }

func (l liveProbes) Reviewer(ctx context.Context, p agentcheck.Probe) agentcheck.Outcome {
	tmp, err := os.MkdirTemp("", "satelle-probe-")
	if err != nil {
		return agentcheck.Outcome{Exit: -1, Err: err}
	}
	defer os.RemoveAll(tmp)
	dir := filepath.Join(tmp, "repo")
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		return agentcheck.Outcome{Exit: -1, Err: fmt.Errorf("git init: %v: %s", err, strings.TrimSpace(string(out)))}
	}
	ctx, cancel := context.WithTimeout(ctx, p.Timeout)
	defer cancel()
	out, exit, err := judge.ProbeLaunch(ctx, p.Agent, p.Decl, "probe-"+p.Nonce, dir, p.Prompt, l.reviewSettings)
	return agentcheck.Outcome{Output: out, Exit: exit, Err: err, TimedOut: errors.Is(ctx.Err(), context.DeadlineExceeded)}
}

func (l liveProbes) Performer(ctx context.Context, p agentcheck.Probe) agentcheck.Outcome {
	tmp, err := os.MkdirTemp("", "satelle-probe-")
	if err != nil {
		return agentcheck.Outcome{Exit: -1, Err: err}
	}
	defer os.RemoveAll(tmp)
	// The probe's own worktree, named for its nonce, is added and removed
	// one probe at a time (Check runs agents concurrently, and git's
	// worktree administration is shared by the control checkout); nothing
	// but that worktree is removed, so no other worktree is disturbed.
	wt := filepath.Join(tmp, "probe-"+p.Nonce)
	worktreeAdmin.Lock()
	out, err := exec.Command("git", "-C", l.control, "worktree", "add", "-q", "--detach", wt, "HEAD").CombinedOutput()
	worktreeAdmin.Unlock()
	if err != nil {
		return agentcheck.Outcome{Exit: -1, Err: fmt.Errorf("git worktree add: %v: %s", err, strings.TrimSpace(string(out)))}
	}
	defer func() {
		worktreeAdmin.Lock()
		defer worktreeAdmin.Unlock()
		_ = exec.Command("git", "-C", l.control, "worktree", "remove", "--force", wt).Run()
	}()
	session := "probe-" + p.Nonce
	// The pointer names the factory, so the harness's hook finds its
	// runtime; no lease covers the worktree, and SATELLE_PROBE keeps the
	// hook from binding or recording anything but the probe.
	if err := worktree.WritePointer(wt, worktree.Pointer{Project: filepath.Join(l.control, ".satelle"), Item: session}); err != nil {
		return agentcheck.Outcome{Exit: -1, Err: err}
	}
	promptFile := filepath.Join(tmp, "prompt.md")
	if err := os.WriteFile(promptFile, []byte(p.Prompt), 0o600); err != nil {
		return agentcheck.Outcome{Exit: -1, Err: err}
	}
	logPath := filepath.Join(l.runtime(), "logs", session+".log")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return agentcheck.Outcome{Exit: -1, Err: err}
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return agentcheck.Outcome{Exit: -1, Err: err}
	}
	defer logFile.Close()
	v := driver.Vars{Settings: l.settings, Session: session, Dir: wt, Log: logPath, Model: p.Decl.Model, Item: session}
	v.ProbeVars(p.Decl, p.Prompt, promptFile)
	// As the driver starts a session, less the lease: no item or epoch
	// (one inherited from the caller is cleared), the probe's nonce.
	env := []string{agentcheck.ProbeEnv + "=" + p.Nonce, "SATELLE_SESSION=" + session, "SATELLE_ITEM=", "SATELLE_EPOCH="}
	if filepath.IsAbs(l.bin) {
		env = append(env, "SATELLE_BIN="+l.bin, "PATH="+driver.SessionPATH(l.control, l.bin, os.Getenv("PATH")))
	}
	r := driver.Probe(ctx, p.Decl, v, wt, env, logFile, p.Timeout)
	o := agentcheck.Outcome{Exit: r.Exit, TimedOut: r.TimedOut, Err: r.Err}
	o.Output, _ = os.ReadFile(logPath)
	record := agentcheck.ProbePath(l.runtime(), p.Nonce)
	if b, err := os.ReadFile(record); err == nil {
		var rec agentcheck.ProbeRecord
		if json.Unmarshal(b, &rec) == nil && rec.Nonce == p.Nonce {
			o.HookSession = rec.Session
		}
		_ = os.Remove(record)
	}
	return o
}
