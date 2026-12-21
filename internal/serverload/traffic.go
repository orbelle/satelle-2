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
	KindReach   = "reach"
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

func (r *recorder) time(who, kind string, allowance time.Duration, call func() error) error {
	at := time.Now()
	err := call()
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
	return DriveSteady(ctx, url, tokens, stories, l, nil)
}

func DriveSteady(ctx context.Context, url string, tokens Tokens, stories []string, l Limits, steady func(at time.Duration)) ([]Sample, error) {
	if len(stories) == 0 {
		return nil, errors.New("the driver needs a story to command")
	}
	driver, err := hub.NewClient(url, tokens.Driver)
	if err != nil {
		return nil, err
	}
	claim, err := claimDriver(ctx, driver)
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
	var wg, synced sync.WaitGroup
	follow := func(who string, c *hub.Client, from uint64, pull bool, integrity string) {
		defer wg.Done()
		events := keptFold(c, integrity)
		if l.Fold != "" {
			events = func(ctx context.Context, head uint64, wait int) (hub.Reply, error) {
				return c.EventsFold(ctx, head, wait, l.Fold)
			}
		}
		follower(ctx, run, rec, who, from, pull, l.Wait, events, synced.Done)
	}
	synced.Add(1)
	wg.Add(1)
	go follow("driver", driver, claim.Position.Head.Seq, false, claim.Integrity)
	for i := range l.TUIs {
		tui, err := hub.NewClient(url, tokens.Owner)
		if err != nil {
			cancel()
			wg.Wait()
			return nil, err
		}
		synced.Add(1)
		wg.Add(1)
		go follow(fmt.Sprintf("tui%d", i+1), tui, 0, true, "")
	}
	if steady != nil {
		go func() {
			synced.Wait()
			if run.Err() == nil {
				steady(time.Since(rec.start))
			}
		}()
	}
	renew := time.NewTicker(l.Renew)
	defer renew.Stop()
	command := time.NewTicker(l.Command)
	defer command.Stop()
	for n := 0; ; {
		select {
		case <-run.Done():
			wg.Wait()
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return rec.out, nil
		case <-renew.C:
			_ = rec.time("driver", KindRenew, 0, func() error {
				_, err := driver.Command(ctx, hub.Command{Op: factory.OpDriverRenew, Epoch: epoch, Driver: &factory.DriverClaim{Host: "load-host"}})
				return err
			})
			_ = rec.time("driver", KindReach, 0, func() error {
				_, err := driver.Whoami(ctx)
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
			_ = rec.time("driver", KindCommand, 0, func() error {
				_, err := driver.Command(ctx, hub.Command{Op: factory.OpStoryTag, Item: stories[i], Add: add, Remove: rm})
				return err
			})
		}
	}
}

type fold func(ctx context.Context, head uint64, wait int) (hub.Reply, error)

func keptFold(c *hub.Client, integrity string) fold {
	return func(ctx context.Context, head uint64, wait int) (hub.Reply, error) {
		rep, err := c.EventsKept(ctx, head, wait, integrity)
		if err != nil {
			return rep, err
		}
		if n := len(rep.Events); n == 0 || rep.Events[n-1].Seq == rep.Head.Seq {
			integrity = rep.Integrity
		}
		return rep, nil
	}
}

func follower(ctx, run context.Context, rec *recorder, who string, head uint64, pull bool, wait time.Duration, events fold, synced func()) {
	seconds := int(wait / time.Second)
	var once sync.Once
	defer once.Do(synced)
	for run.Err() == nil {
		if !pull {
			once.Do(synced)
		}
		kind, allowance, w := KindPoll, wait, seconds
		if pull {
			kind, allowance, w = KindPage, 0, 0
		}
		var rep hub.Reply
		err := rec.time(who, kind, allowance, func() error {
			var err error
			rep, err = events(ctx, head, w)
			return err
		})
		if err != nil {
			select {
			case <-run.Done():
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

const claimAttempts = 6

func claimDriver(ctx context.Context, driver *hub.Client) (hub.Reply, error) {
	var last error
	for range claimAttempts {
		attempt, cancel := context.WithTimeout(ctx, hub.MaxCommandDeadline)
		rep, err := driver.Command(attempt, hub.Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "load-host"}})
		cancel()
		if err == nil || !hub.Busy(err) {
			return rep, err
		}
		last = err
		wait, ok := hub.RetryAfter(err)
		if !ok {
			wait = time.Second
		}
		select {
		case <-ctx.Done():
			return rep, ctx.Err()
		case <-time.After(wait):
		}
	}
	return hub.Reply{}, last
}
