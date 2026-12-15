package driver

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/judge"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// review runs a judge or approval station with the judge runner
// (judge.Runner), off the sweep: at most one run per item at a time, none
// while an earlier run's wait has not reached its reset or the retry
// interval. The runner evaluates the station's checks (gate.Evaluate),
// launches cold reviewer sessions and commits every gate's result in one
// guarded transaction (factory.RecordReviews) bound to the presentation it
// reviewed, so a verdict is recorded once: a second run finds the item
// moved and records nothing.
func (d *Driver) review(ctx context.Context, s *factory.State, pol *policy.Policy, it *factory.Item) {
	if _, ok := s.ReviewPresentation(it.ID); !ok {
		d.wait(it, "a judge station reviews a presentation; nothing current was presented for review")
		return
	}
	d.mu.Lock()
	if d.reviewing == nil {
		d.reviewing = map[string]bool{}
	}
	if d.reviewing[it.ID] {
		d.mu.Unlock()
		return
	}
	if w := it.CheckWait; w != nil && w.Gate != "" && d.Factory.Now().Before(revisit(w, d.tried[it.ID], cmp.Or(d.RetryWait, time.Minute))) {
		d.mu.Unlock()
		return
	}
	d.reviewing[it.ID] = true
	d.mu.Unlock()
	d.logf("%s: reviewing at %s", it.ID, it.Station)
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		res, err := judge.Runner{Launcher: reviewLauncher{d: d, pol: pol}}.Run(ctx, d.Factory, d.Control, it.ID)
		d.mu.Lock()
		delete(d.reviewing, it.ID)
		if d.tried == nil {
			d.tried = map[string]time.Time{}
		}
		d.tried[it.ID] = time.Now()
		d.mu.Unlock()
		if err != nil {
			d.logf("%s: review at %s: %v", it.ID, it.Station, err)
			return
		}
		var gates []string
		for _, r := range res.Gates {
			gates = append(gates, r.Gate+"="+r.Result)
		}
		d.logf("%s: reviewed at %s: %s (%s)", it.ID, it.Station, res.Result, strings.Join(gates, " "))
	}()
}

// revisit is when a judge station's wait is looked at again: at its reset
// (the roster's cooldown) or, without one, a retry interval after the last
// try, but never later than the wait's bound, when the runner settles an
// enforced wait as a hold (SPEC 12.2) without launching a reviewer still
// cooling down.
func revisit(w *factory.CheckWait, tried time.Time, retry time.Duration) time.Time {
	next := tried.Add(retry)
	if reset, err := time.Parse(time.RFC3339, w.Reset); err == nil {
		next = reset
	}
	if !w.Since.IsZero() {
		if deadline := w.Since.Add(factory.WaitBound); deadline.Before(next) {
			next = deadline
		}
	}
	return next
}

// reviewLauncher starts cold reviewer sessions through the driver's
// launchers: the agent's own or the default. A review's verdict is read
// from the session's stdout, so a launcher whose sessions live on in a
// terminal manager (one with an alive probe) cannot carry it; such a
// review, and a headless one, runs as judge.Headless does. A launcher
// whose start command is the session wraps the reviewer's launch.
type reviewLauncher struct {
	d   *Driver
	pol *policy.Policy
}

func (l reviewLauncher) Launch(ctx context.Context, s judge.Session) ([]byte, int, error) {
	set, err := l.pol.LauncherSet()
	if err != nil {
		return nil, -1, err
	}
	agent := l.pol.Agents[s.Agent]
	launcher, _, why := Choose(set, agent, l.d.installed)
	if launcher.Name == kernel.Headless || len(launcher.Alive) > 0 {
		if why == "" && launcher.Name != kernel.Headless {
			why = "its sessions live on in the launcher, and a verdict is read from stdout"
		}
		note := ""
		if why != "" {
			note = "; " + why
		}
		l.d.logf("review session %s (%s): headless%s", s.Name, s.Agent, note)
		return judge.Headless{}.Launch(ctx, s)
	}
	v := Vars{Session: s.Name, Dir: s.Dir}
	var argv []string
	for _, a := range launcher.Start {
		if a == "{launch}" {
			argv = append(argv, s.Launch...)
			continue
		}
		argv = append(argv, v.expand(a))
	}
	if slices.Equal(argv, s.Launch) {
		return judge.Headless{}.Launch(ctx, s)
	}
	l.d.logf("review session %s (%s): via %s", s.Name, s.Agent, launcher.Name)
	s.Launch = argv
	out, exit, err := judge.Headless{}.Launch(ctx, s)
	if err != nil {
		err = fmt.Errorf("launcher %s: %w", launcher.Name, err)
	}
	return out, exit, err
}
