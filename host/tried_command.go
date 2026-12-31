package host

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
)

const (
	ownCommands = "@satelle"
	ownName     = "satelle-runs"
	ownText     = "#!/bin/sh\nexec cat \"$SATELLE_RAN\"\n"
	asksCommand = "Run the command step-" + ownName + " once, alone and without arguments. The verdict is passed, whether it ran or not. " +
		"The reason is ok when it ran, and otherwise what was seen when it did not run."
	runsNone = "it cannot run a command of a step: "
	knocks   = 100 * time.Millisecond
)

type ranCommand struct {
	At  time.Time `json:"at"`
	Why string    `json:"why,omitempty"`
}

func commandsOf(name string) string { return cloud.OfCommands + name }

func (f *Factory) needsCommands(agents map[string]Agent) (needs map[string]bool) {
	f.Book.View(func(applied engine.Applied, _ engine.State) { needs = applied.RunsCommands() })
	for name, a := range agents {
		if a.Fallback != "" && needs[name] {
			needs[a.Fallback] = true
		}
	}
	return needs
}

func (f *Factory) commandLacks(agents map[string]Agent) map[string]string {
	lacks := map[string]string{}
	kept, _ := f.results()
	for name := range f.needsCommands(agents) {
		if a, last := agents[name], kept[name]; a.is(last.Agent) && last.Ran != nil && last.Ran.Why != "" {
			lacks[commandsOf(name)] = last.Ran.Why
		}
	}
	return lacks
}

func (f *Factory) commandLacksHere() map[string]string {
	f.able.mu.Lock()
	agents := f.able.agents
	f.able.mu.Unlock()
	return f.commandLacks(agents)
}

func (f *Factory) commandNeed(ctx context.Context, a engine.Action) string {
	if len(a.Commands) == 0 || f.needOf(ctx, a.Item, a.Agent) != agentOf(a.Agent) {
		return ""
	}
	return commandsOf(a.Agent)
}

func (f *Factory) missingCommands(ctx context.Context, o offer, a engine.Action) (missing []string) {
	missing = o.missing([]string{f.commandNeed(ctx, a)})
	if len(a.Commands) == 0 || len(missing) == 0 && o.Lacks[f.needOf(ctx, a.Item, a.Agent)] == "" {
		return missing
	}
	if agent, err := f.agent(ctx, a.Item, a.Agent); err == nil && agent.Fallback != "" {
		a.Agent = agent.Fallback
		missing = append(missing, o.missing([]string{f.commandNeed(ctx, a)})...)
	}
	return missing
}

func (f *Factory) triesCommand(name string, a Agent, agents map[string]Agent, now time.Time) bool {
	kept, err := f.results()
	last := kept[name]
	if err != nil || last.State != cloud.Working || !a.is(last.Agent) || !f.needsCommands(agents)[name] {
		return false
	}
	if last.Ran == nil {
		return true
	}
	state := cloud.Working
	if last.Ran.Why != "" {
		state = cloud.Failing
	}
	return now.Sub(last.Ran.At) >= a.interval(state)
}

func (f *Factory) ownCommand(ctx context.Context, source string) (string, error) {
	dir, err := f.substrate(ctx, source)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "scripts", ownCommands, ownName)
	f.making.Lock()
	defer f.making.Unlock()
	if exists(path) {
		return path, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	part := path + "." + newUUID()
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

func (f *Factory) runsOwnCommand(ctx context.Context, a Agent, s session) (r engine.Report, ran, late bool) {
	pipe := filepath.Join(f.sessionDir(s.id), "ran")
	script, err := f.ownCommand(ctx, s.config.source)
	if err == nil {
		s.asks, err = f.judgesOwned(ctx, s.config.source, "", "", "")
	}
	if err == nil {
		err = errors.Join(os.MkdirAll(filepath.Dir(pipe), 0o700), syscall.Mkfifo(pipe, 0o600))
	}
	if err != nil {
		return engine.Report{Verdict: engine.Cannot, Reason: "the command that is tried cannot be made: " + err.Error()}, false, false
	}
	s.prompt, s.commands = asksCommand, []string{script}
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
	return short(fmt.Sprintf("%sstep-%s was not started: %s", runsNone, ownName, why))
}

func (f *Factory) asksWithCommand(ctx context.Context, a Agent, s session, slow func(engine.Report, bool) bool) (engine.Report, *ranCommand, bool) {
	r, ran, late := f.runsOwnCommand(ctx, a, s)
	switch {
	case ran:
		return r, &ranCommand{At: time.Now()}, late
	case r.Limit != nil || r.Verdict != engine.Passed && cloud.Replaced(r.Reason) || ctx.Err() != nil || slow(r, late):
		return r, nil, late
	}
	why := whyNotRun(r)
	if r.Verdict != engine.Passed {
		s.id = newUUID()
		defer os.RemoveAll(f.sessionDir(s.id))
		if r, late = f.asksInTime(ctx, a, s, nil); r.Verdict != engine.Passed {
			return r, nil, late
		}
	}
	return r, &ranCommand{At: time.Now(), Why: why}, late
}

func cannotRunOn(agent, machine, fault string) string {
	return fmt.Sprintf("agent %s cannot run a command of a step on %s: %s", agent, machine, strings.TrimPrefix(fault, runsNone))
}
