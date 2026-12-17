package main

import (
	"context"
	"errors"
	"flag"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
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
}, project, actor string, opts tui.Options) error {
	if j, ok := a.(*joinedReader); ok && j.Local == nil && !opts.Once {
		watch, cancel := context.WithCancel(ctx)
		defer cancel()
		j.watching = true
		age, ok := j.Age()
		j.stale.Store(!ok || age >= 2*time.Second)
		go func() {
			for watch.Err() == nil {
				err := j.Wait(watch)
				j.stale.Store(err != nil)
				if err != nil {
					select {
					case <-watch.Done():
						return
					case <-time.After(2 * time.Second):
					}
				}
			}
		}()
	}
	return tui.Run(ctx, func(mine bool) (frame.Frame, error) {
		s, err := a.Snapshot()
		if err != nil {
			return frame.Frame{}, err
		}
		build := func(name string) (frame.Frame, error) {
			fr, err := monitorFrame(s, project, name)
			if j, ok := a.(*joinedReader); ok {
				fr.Hub = j.health()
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
	}, opts)
}

// Both status --json and tui use working-tree settings only before first apply.
func monitorFrame(s *factory.State, project, mine string) (frame.Frame, error) {
	set := frame.Settings{Mine: mine}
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
	fr.Reload = appliedReload(s, project)
	fr.Invalid = appliedInvalid(s, project)
	if fr.Flow != nil {
		fr.Flow.Substrate = substrateBytes(s, project)
		diffStats(s, project, fr.Flow.Velocity)
	}
	if pool := appliedPool(s, project); pool != nil {
		frame.Dispatch(&fr, s, *pool, time.Now())
	}
	return fr, nil
}
