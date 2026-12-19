package serverload

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

const (
	KindCommand = "command"
	KindRenew   = "renew"
	KindPoll    = "poll"
	KindPage    = "page"
)

type Sample struct {
	Who       string        `json:"who"`
	Kind      string        `json:"kind"`
	At        time.Duration `json:"at"`
	Took      time.Duration `json:"took"`
	Allowance time.Duration `json:"allowance,omitempty"`
	Err       string        `json:"err,omitempty"`
}

func (s Sample) Latency() time.Duration { return max(0, s.Took-s.Allowance) }

func Seed(ctx context.Context, url, owner string, lg *Ledger) (time.Duration, error) {
	c, err := hub.NewClient(url, owner)
	if err != nil {
		return 0, err
	}
	if _, err := c.Init(ctx, "load"); err != nil {
		return 0, fmt.Errorf("init the blank ledger: %w", err)
	}
	start := time.Now()
	if _, err := c.SeedWith(ctx, lg.Factory, Owner, hub.SeedOptions{SignIn: true, ReplaceBlank: true}); err != nil {
		return time.Since(start), fmt.Errorf("seed: %w", err)
	}
	return time.Since(start), nil
}

type recorder struct {
	start time.Time
	mu    sync.Mutex
	out   []Sample
}

func (r *recorder) time(ctx context.Context, who, kind string, allowance time.Duration, call func() error) error {
	at := time.Now()
	err := call()
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	s := Sample{Who: who, Kind: kind, At: at.Sub(r.start), Took: time.Since(at), Allowance: allowance}
	if err != nil {
		s.Err = err.Error()
	}
	r.mu.Lock()
	r.out = append(r.out, s)
	r.mu.Unlock()
	return err
}

func Drive(ctx context.Context, url string, tokens Tokens, stories []string, l Limits) ([]Sample, error) {
	if len(stories) == 0 {
		return nil, errors.New("the driver needs a story to command")
	}
	driver, err := hub.NewClient(url, tokens.Driver)
	if err != nil {
		return nil, err
	}
	claim, err := driver.Command(ctx, hub.Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "load-host"}})
	if err != nil {
		return nil, fmt.Errorf("claim the driver lease: %w", err)
	}
	if claim.Result == nil || claim.Result.DriverLease == nil {
		return nil, errors.New("the driver claim returned no lease")
	}
	epoch := claim.Result.DriverLease.Epoch
	run, cancel := context.WithTimeout(ctx, l.Run)
	defer cancel()
	rec := &recorder{start: time.Now()}
	var wg sync.WaitGroup
	follow := func(who string, c *hub.Client, from uint64, pull bool) {
		defer wg.Done()
		follower(run, rec, who, c, from, pull, l.Wait)
	}
	wg.Add(1)
	go follow("driver", driver, claim.Position.Head.Seq, false)
	for i := range l.TUIs {
		tui, err := hub.NewClient(url, tokens.Owner)
		if err != nil {
			cancel()
			wg.Wait()
			return nil, err
		}
		wg.Add(1)
		go follow(fmt.Sprintf("tui%d", i+1), tui, 0, true)
	}
	renew := time.NewTicker(l.Renew)
	defer renew.Stop()
	command := time.NewTicker(l.Command)
	defer command.Stop()
	for n := 0; ; {
		select {
		case <-run.Done():
			wg.Wait()
			return rec.out, nil
		case <-renew.C:
			_ = rec.time(run, "driver", KindRenew, 0, func() error {
				_, err := driver.Command(run, hub.Command{Op: factory.OpDriverRenew, Epoch: epoch, Driver: &factory.DriverClaim{Host: "load-host"}})
				return err
			})
		case <-command.C:
			i := n % len(stories)
			tag := []string{"driven"}
			var add, rm []string
			if (n/len(stories))%2 == 0 {
				add = tag
			} else {
				rm = tag
			}
			n++
			_ = rec.time(run, "driver", KindCommand, 0, func() error {
				_, err := driver.Command(run, hub.Command{Op: factory.OpStoryTag, Item: stories[i], Add: add, Remove: rm})
				return err
			})
		}
	}
}

func follower(ctx context.Context, rec *recorder, who string, c *hub.Client, head uint64, pull bool, wait time.Duration) {
	seconds := int(wait / time.Second)
	for ctx.Err() == nil {
		kind, allowance, w := KindPoll, wait, seconds
		if pull {
			kind, allowance, w = KindPage, 0, 0
		}
		var rep hub.Reply
		err := rec.time(ctx, who, kind, allowance, func() error {
			var err error
			rep, err = c.EventsFold(ctx, head, w, hub.FoldActive)
			return err
		})
		if err != nil {
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
			continue
		}
		if n := len(rep.Events); n > 0 {
			head = rep.Events[n-1].Seq
		}
		pull = pull && head < rep.Position.Head.Seq
	}
}
