package judge

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const ImprovementContract = `Print only one JSON object on stdout and nothing else, and write no file: {"change": false} when nothing in the process should change, or {"change": true, "proposal": {"title": "...", "change": "...", "signature": {"workflow": "...", "station": "...", "gate": "...", "findings": ["..."]}, "evidence": [SEQ, ...]}}. A signature names a gate with its finding IDs, or a source (wait, hold, would_refuse) with its gate or cause instead of findings; evidence lists the sequence numbers of the record's events that show the cost.`

type Improvement struct {
	Policy   *policy.Policy
	Launcher Launcher
	Agent    string
	Story    string
	Skill    string
	Record   []byte
	Dir      string
	Timeout  time.Duration
}

type ImprovementRun struct {
	Session, Prompt string
	Output          []byte
	Exit            int
	Cause, Reset    string
	Err             error
}

func (x Improvement) Prompt() string {
	body, _ := kernel.SkillText(x.Skill)
	return fmt.Sprintf("%s\n\n## The ledger record of %s\n\nThis is the whole input: the done story's own events, its time per station, its rework rounds and the costs its events show, each with its signature.\n\n```json\n%s\n```\n\n%s\n",
		body, x.Story, x.Record, ImprovementContract)
}

func (x Improvement) Run(parent context.Context) ImprovementRun {
	a, ok := x.Policy.Agents[x.Agent]
	run := ImprovementRun{Session: x.Story + "-kaizen-" + rand.Text(), Exit: -1}
	if !ok || len(a.Launch) == 0 {
		run.Cause, run.Err = CauseExec, fmt.Errorf("agent %q is not declared with a launch", x.Agent)
		return run
	}
	run.Prompt = x.Prompt()
	s := Session{Name: run.Session, Agent: x.Agent, Dir: x.Dir, Launch: slices.Clone(a.Launch), Prompt: run.Prompt,
		PromptDir: filepath.Dir(x.Dir), Contract: ImprovementContract, MaxArgBytes: a.ArgLimit().Bytes}
	if a.Harness == "claude" {
		settings, err := hook.ReviewSettings(x.Policy, x.Policy.Members["self"].Origin)
		if err == nil {
			err = s.claudeSettings(settings)
		}
		if err != nil {
			run.Cause, run.Err = CauseExec, err
			return run
		}
	}
	ctx, cancel := context.WithTimeout(parent, x.Timeout)
	defer cancel()
	raw, exit, err := x.Launcher.Launch(ctx, s)
	run.Output, run.Exit, run.Err = raw, exit, err
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		run.Cause = "timeout"
	case exit == 75:
		run.Cause, run.Reset = quota(raw)
	case PermanentLaunch(err):
		run.Cause = CauseExec
	case err != nil || exit != 0:
		run.Cause = "launch"
		if cause, reset, ok := kernel.WaitLine(raw); ok {
			run.Cause, run.Reset = cause, reset
		} else if cause := a.Unavailable.Match(string(raw)); cause != "" {
			run.Cause = cause
		}
	}
	if len(run.Output) == 0 && err != nil {
		run.Output = []byte(err.Error())
	}
	return run
}
