package share

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/placing"
)

const NoCheck = placing.NoCheck

func (f *Factory) runsScript(ctx context.Context, dir string, base, env []string, whole bool, command string, args ...string) (engine.Report, error) {
	file, through, err := f.Registered(factory.OfScript, "")
	if err != nil {
		return engine.Report{}, err
	}
	defer factory.EndLeft(file)
	return engine.Commands{Args: args, Base: base, Env: env, Through: through, End: syscall.SIGTERM, Hide: factory.HidesIn(factory.ValueIn(env, factory.GhSignIn)), Whole: whole, Work: func(string) string { return f.Root },
		Scripts: func(string) string { return filepath.Join(dir, "scripts") }}.Run(ctx, engine.Action{Command: command}), nil
}

func inTime(ctx context.Context, limit time.Duration, command string, run func(context.Context) (engine.Report, error)) engine.Report {
	within, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	said, err := run(within)
	if err != nil {
		said = engine.Report{Verdict: engine.Cannot, Reason: factory.Veil(err.Error())}
	}
	if within.Err() != nil && ctx.Err() == nil && said.Verdict != engine.Passed {
		said = engine.Report{Verdict: engine.Cannot, Reason: strings.TrimSpace(fmt.Sprintf("%s took longer than %s. %s", command, engine.Duration(limit), said.Reason))}
	}
	return said
}

func (f *Factory) ScriptPasses(ctx context.Context, c factory.Config, script string, base, env []string) error {
	_, err := f.ScriptSays(ctx, c, script, base, env)
	return err
}

func (f *Factory) ScriptSays(ctx context.Context, c factory.Config, script string, base, env []string) (string, error) {
	said := inTime(ctx, c.Machine.CheckLimit(), script, func(ctx context.Context) (engine.Report, error) {
		dir, err := f.Substrate(ctx, c.Source)
		if err != nil {
			return engine.Report{}, err
		}
		return f.runsScript(ctx, dir, base, env, true, script)
	})
	if said.Verdict == engine.Passed {
		return said.Reason, nil
	}
	return "", errors.New(cmp.Or(said.Reason, "it did not pass, and printed nothing"))
}

func (f *Factory) AwaitsCheck(ctx context.Context) (why string) {
	for ctx.Err() == nil {
		switch c := f.CheckNow(); c.State {
		case cloud.CheckPassed:
			return ""
		case cloud.CheckFailed:
			return c.Says()
		}
		factory.Wait(ctx, factory.Every)
	}
	return ""
}

func (f *Factory) HostNamed(ctx context.Context, name string) (h cloud.Host, called string, err error) {
	c, err := f.Config(ctx)
	if err != nil {
		return h, "", err
	}
	j, err := f.Membership()
	if err != nil {
		return h, "", err
	}
	hosts := []cloud.Host{{This: true, Machine: factory.Hostname()}}
	if j != nil && len(j.Hosts) != 0 {
		hosts = j.Hosts
	}
	return c.OneCalled(hosts, name)
}
