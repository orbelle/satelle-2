package main

import (
	"context"
	"errors"
	"flag"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/replica"
	"github.com/orbelle/satelle/v2/tui"
)

func parseTUI(args []string, opts *tui.Options, server, actor, token *string) bool {
	sub := flag.NewFlagSet("tui", flag.ContinueOnError)
	sub.BoolVar(&opts.Once, "once", false, "print one frame and exit")
	sub.BoolVar(&opts.JSON, "json", false, "emit one JSON frame per change")
	sub.BoolVar(&opts.Mine, "mine", false, "only my stories and requests for my roles")
	all := sub.Bool("all", false, "show all stories and requests (default)")
	sub.StringVar(server, "hub", *server, "remote hub URL")
	sub.StringVar(actor, "actor", *actor, "principal")
	sub.StringVar(token, "token-file", *token, "hub token file")
	return sub.Parse(args) == nil && sub.NArg() == 0 && !(*all && opts.Mine)
}

func tuiCommand(ctx context.Context, a interface {
	Snapshot() (*factory.State, error)
}, project, member, actor string, opts tui.Options) error {
	if j, ok := a.(*joinedReader); ok && j.Local == nil && !opts.Once {
		watch, cancel := context.WithCancel(ctx)
		defer cancel()
		j.watching = true
		age, ok := j.Age()
		j.stale.Store(!ok || age >= 2*time.Second)
		go j.Follow(watch, func(f replica.Followed) { j.stale.Store(f.Err != nil) })
	}
	if opts.Once {
		refreshLatest(ctx, project)
	} else {
		look, cancel := context.WithCancel(ctx)
		defer cancel()
		go lookForReleases(look, project, time.Minute)
	}
	var changed <-chan struct{}
	if !opts.Once {
		changed = ledgerChanges(ctx, a, headProbe)
	}
	snapshot := a.Snapshot
	if j, ok := a.(*joinedReader); ok && !opts.Once {
		snapshot = j.current
	}
	return tui.Run(ctx, func(mine bool) (frame.Frame, error) {
		s, err := snapshot()
		if err != nil {
			return frame.Frame{}, err
		}
		build := func(name string) (frame.Frame, error) {
			fr, err := monitorFrame(s, project, name)
			fr.Member = member
			if j, ok := a.(*joinedReader); ok {
				j.observe(&fr)
			}
			return fr, err
		}
		if !mine {
			return build("")
		}
		principal := actor
		if principal == "" {
			owner, err := localOwner()
			if err != nil {
				return frame.Frame{}, err
			}
			for name, p := range s.Authority {
				if p.OSUser == owner.OSUser {
					if principal != "" {
						return frame.Frame{}, errors.New("multiple principals for this user; specify --actor")
					}
					principal = name
				}
			}
			if principal == "" {
				return frame.Frame{}, errors.New("no principal for this user; specify --actor")
			}
		}
		return build(principal)
	}, changed, opts)
}

const headProbe = time.Second

type ledgerMark struct {
	At       hub.Position
	Sessions uint64
	OK       bool
	Since    string
	Slow     int64
	Stopped  string
	Err      string
}

func (j *joinedReader) mark() ledgerMark {
	at, err := j.Store.Head()
	h := j.health()
	m := ledgerMark{At: at, OK: h.OK, Since: h.UnreachableSince, Slow: h.SlowMedianMS}
	if sp := driver.StoppedSpellIn(j.runtime); sp != nil {
		m.Stopped = sp.Line()
	}
	if j.Local != nil {
		seen, obsErr := j.sessions.probe(factory.ObservationLogOf(j.Local.LedgerStore()))
		m.Sessions, err = seen, errors.Join(err, obsErr)
	}
	if err != nil {
		m.Err = err.Error()
	}
	return m
}

func ledgerChanges(ctx context.Context, a any, every time.Duration) <-chan struct{} {
	changed, _ := watchLedger(ctx, a, every)
	return changed
}

func watchLedger(ctx context.Context, a any, every time.Duration) (<-chan struct{}, <-chan struct{}) {
	changed := make(chan struct{}, 1)
	stopped := make(chan struct{})
	signal := func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	}
	go func() {
		defer close(stopped)
		switch r := a.(type) {
		case *joinedReader:
			watchMark(ctx, every, r.mark(), r.mark, signal)
		case *directReader:
			r.follow(ctx, signal)
		default:
			tick := time.NewTicker(every)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					signal()
				}
			}
		}
	}()
	return changed, stopped
}

func watchMark[M comparable](ctx context.Context, every time.Duration, last M, mark func() M, changed func()) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if m := mark(); m != last {
			last = m
			changed()
		}
	}
}

func lookForReleases(ctx context.Context, project string, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		refreshLatest(ctx, project)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Both status --json and tui use working-tree settings only before first apply.
func monitorFrame(s *factory.State, project, mine string) (frame.Frame, error) {
	set := frame.Settings{Mine: mine, Phases: true}
	if project != "" && s.Policy == nil {
		cfg, err := readSettings(project)
		if err != nil {
			return frame.Frame{}, err
		}
		if cfg != nil {
			set.Factory, set.Mode = cfg.Name, cfg.Mode
		}
	}
	set.Agents = appliedAgents(s, project)
	fr := frame.Build(s, set)
	fr.Driver = cachedDriverBuild(s, project)
	compareRelease(fr.Driver, cachedLatest())
	if fr.Driver != nil {
		fr.Driver.Role = driverRole(fr, s)
	}
	fr.Reload = appliedReload(s, project)
	fr.Invalid = appliedInvalid(s, project)
	fr.Warnings = hostWarnings(fr, s, project)
	if fr.Flow != nil {
		fr.Flow.Substrate = substrateBytes(s, project)
		diffStats(s, project, fr.Flow.Velocity)
	}
	if pool := appliedPool(s, project); pool != nil {
		frame.Dispatch(&fr, s, *pool, time.Now())
	}
	return fr, nil
}
