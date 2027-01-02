package work

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const (
	OwnCommands = "@satelle"
	OwnName     = "satelle-runs"
	ownText     = "#!/bin/sh\nexec cat \"$SATELLE_RAN\"\n"
	asksCommand = "Run the command step-" + OwnName + " once, alone and without arguments. The verdict is passed, whether it ran or not. " +
		"The reason is ok when it ran, and otherwise what was seen when it did not run."
	RunsNone = "it cannot run a command of a step: "
	knocks   = 100 * time.Millisecond
)

func (f *Factory) CommandNeed(ctx context.Context, a engine.Action) string {
	if len(a.Commands) == 0 || f.NeedOf(ctx, a.Item, a.Agent) != factory.AgentOf(a.Agent) {
		return ""
	}
	return factory.CommandsOf(a.Agent)
}

func (f *Factory) MissingCommands(ctx context.Context, o factory.Offer, a engine.Action) (missing []string) {
	missing = factory.MissingIn(o, []string{f.CommandNeed(ctx, a)})
	if len(a.Commands) == 0 || len(missing) == 0 && o.Lacks[f.NeedOf(ctx, a.Item, a.Agent)] == "" {
		return missing
	}
	if agent, err := f.Agent(ctx, a.Item, a.Agent); err == nil && agent.Fallback != "" {
		a.Agent = agent.Fallback
		missing = append(missing, factory.MissingIn(o, []string{f.CommandNeed(ctx, a)})...)
	}
	return missing
}

func (f *Factory) triesCommand(name string, a factory.Agent, agents map[string]factory.Agent, now time.Time) bool {
	kept, err := f.Results()
	last := kept[name]
	if err != nil || last.State != cloud.Working || !a.Is(last.Agent) || !f.NeedsCommands(agents)[name] {
		return false
	}
	if last.Ran == nil {
		return true
	}
	state := cloud.Working
	if last.Ran.Why != "" {
		state = cloud.Failing
	}
	return now.Sub(last.Ran.At) >= a.Interval(state)
}

func (f *Factory) ownCommand(ctx context.Context, source string) (string, error) {
	dir, err := f.Substrate(ctx, source)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "scripts", OwnCommands, OwnName)
	f.Making.Lock()
	defer f.Making.Unlock()
	if factory.Exists(path) {
		return path, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	part := path + "." + factory.NewUUID()
	return path, errors.Join(os.WriteFile(part, []byte(ownText), 0o755), os.Rename(part, path))
}

func knock(pipe string) bool {
	to, err := os.OpenFile(pipe, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer to.Close()
	to.WriteString("it runs\n")
	return true
}

func seesStart(ctx context.Context, pipe string) bool {
	for !knock(pipe) {
		select {
		case <-ctx.Done():
			return knock(pipe)
		case <-time.After(knocks):
		}
	}
	return true
}

func (f *Factory) runsOwnCommand(ctx context.Context, a factory.Agent, s factory.AgentSession) (r engine.Report, ran, late bool) {
	pipe := filepath.Join(f.SessionDir(s.ID), "ran")
	script, err := f.ownCommand(ctx, s.Config.Source)
	if err == nil {
		s.Asks, err = f.JudgesOwned(ctx, s.Config.Source, "", "", "")
	}
	if err == nil {
		err = errors.Join(os.MkdirAll(filepath.Dir(pipe), 0o700), syscall.Mkfifo(pipe, 0o600))
	}
	if err != nil {
		return engine.Report{Verdict: engine.Cannot, Reason: "the command that is tried cannot be made: " + err.Error()}, false, false
	}
	s.Prompt, s.Commands = asksCommand, []string{script}
	open, ends := context.WithCancel(ctx)
	seen := make(chan bool, 1)
	go func() { seen <- seesStart(open, pipe) }()
	r, late = f.asksInTime(ctx, a, s, []string{"SATELLE_RAN=" + pipe})
	ends()
	return r, <-seen, late
}

func whyNotRun(r engine.Report) string {
	why := r.Reason
	if r.Verdict == engine.Passed {
		why = "its session ended with: " + r.Reason
		if len(r.Refused) != 0 {
			why = "this was refused: " + r.Refused[len(r.Refused)-1]
		}
	}
	return factory.Short(fmt.Sprintf("%sstep-%s was not started: %s", RunsNone, OwnName, why))
}

func (f *Factory) asksWithCommand(ctx context.Context, a factory.Agent, s factory.AgentSession, slow func(engine.Report, bool) bool) (engine.Report, *factory.RanCommand, bool) {
	r, ran, late := f.runsOwnCommand(ctx, a, s)
	switch {
	case ran:
		return r, &factory.RanCommand{At: time.Now()}, late
	case r.Limit != nil || r.Verdict != engine.Passed && cloud.Replaced(r.Reason) || ctx.Err() != nil || slow(r, late):
		return r, nil, late
	}
	why := whyNotRun(r)
	if r.Verdict != engine.Passed {
		s.ID = factory.NewUUID()
		defer os.RemoveAll(f.SessionDir(s.ID))
		if r, late = f.asksInTime(ctx, a, s, nil); r.Verdict != engine.Passed {
			return r, nil, late
		}
	}
	return r, &factory.RanCommand{At: time.Now(), Why: why}, late
}

func CannotRunOn(agent, machine, fault string) string {
	return fmt.Sprintf("agent %s cannot run a command of a step on %s: %s", agent, machine, strings.TrimPrefix(fault, RunsNone))
}
