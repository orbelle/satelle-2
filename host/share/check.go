package share

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const NoCheck = "its satelle does not know the machine check: run satelle update on it"

func (f *Factory) runsScript(ctx context.Context, dir string, base, env []string, whole bool, command string, args ...string) (engine.Report, error) {
	file, through, err := f.Registered(factory.OfScript, "")
	if err != nil {
		return engine.Report{}, err
	}
	defer factory.EndLeft(file)
	return engine.Commands{Args: args, Base: base, Env: env, Through: through, End: syscall.SIGTERM, Hide: factory.Veil, Whole: whole, Work: func(string) string { return f.Root },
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
	found := c.Called(hosts, name)
	var known []string
	for _, h := range hosts {
		known = append(known, cloud.NameOf(hosts, h.ID))
	}
	slices.Sort(known)
	switch len(found) {
	case 0:
		return h, "", engine.Refusal(fmt.Sprintf("this factory has no machine %s: it has %s", name, strings.Join(known, ", ")))
	case 1:
		return found[0], cloud.NameOf(hosts, found[0].ID), nil
	}
	return h, "", engine.Refusal(fmt.Sprintf("more than one machine is called %s: name it as machine NUMBER, of %s", name, strings.Join(known, ", ")))
}

func Withheld(c *cloud.Check) (why string, is factory.Refusing, parts []string) {
	if c == nil {
		return "", perhaps, nil
	}
	if c.State != cloud.CheckFailed {
		return c.Says(), perhaps, nil
	}
	for _, p := range c.Lacks() {
		parts = append(parts, p.Name)
	}
	return c.Says(), Wanting, parts
}
