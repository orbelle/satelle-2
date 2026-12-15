// Package worker drives one leased station at a time. It owns no durable
// work queue: loss of the connection always fails closed at the authority.
package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

type Authority interface {
	Do(actor string, c factory.Command) (factory.Result, error)
}

// Adapter runs on a disposable copy of an item. It must not publish or approve.
type Adapter func(context.Context, factory.Item) (factory.Command, error)

func Executable(path string) Adapter {
	return func(ctx context.Context, item factory.Item) (factory.Command, error) {
		if !filepath.IsAbs(path) {
			return factory.Command{}, errors.New("adapter path must be absolute")
		}
		dir, err := os.MkdirTemp("", "satelle-work-")
		if err != nil {
			return factory.Command{}, err
		}
		defer os.RemoveAll(dir)
		stdin, err := json.Marshal(item)
		if err != nil {
			return factory.Command{}, err
		}
		cmd := exec.CommandContext(ctx, path)
		cmd.Dir, cmd.Stdin = dir, bytes.NewReader(stdin)
		cmd.WaitDelay = 2 * time.Second
		output, err := cmd.Output()
		if err != nil {
			return factory.Command{}, fmt.Errorf("station adapter: %w", err)
		}
		var c factory.Command
		dec := json.NewDecoder(bytes.NewReader(output))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&c); err != nil {
			return c, err
		}
		if dec.Decode(new(any)) != io.EOF || (c.Op != "advance" && c.Op != "fault") {
			return c, errors.New("expected one advance or fault command")
		}
		return c, nil
	}
}

type Worker struct {
	Authority            Authority
	Actor, Repo, Station string
	Run                  Adapter
}

// Once claims at most one item. The worker cannot redirect an adapter response
// to a different lease. All timing decisions are made against server time.
func (w Worker) Once(ctx context.Context) (factory.Result, error) {
	if err := ctx.Err(); err != nil {
		return factory.Result{}, err
	}
	if w.Run == nil {
		return factory.Result{}, errors.New("missing station adapter")
	}
	r, err := w.Authority.Do(w.Actor, factory.Command{Op: "claim", Repo: w.Repo, Station: w.Station})
	if err != nil {
		return factory.Result{}, err
	}
	if r.Item == nil || r.Item.Lease == nil || r.Item.Lease.Owner != w.Actor {
		return factory.Result{}, errors.New("invalid claim response")
	}
	item := *r.Item
	epoch := item.Lease.Epoch
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type reply struct {
		c   factory.Command
		err error
	}
	done := make(chan reply, 1)
	go func() {
		c, err := w.Run(ctx, item)
		done <- reply{c, err}
	}()
	period := time.Duration(r.LeaseSeconds) * time.Second / 3
	if period <= 0 {
		return factory.Result{}, errors.New("invalid lease duration")
	}
	tick := time.NewTicker(period)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return factory.Result{}, ctx.Err()
		case <-tick.C:
			if _, err := w.Authority.Do(w.Actor, factory.Command{Op: "renew", ID: item.ID, Epoch: epoch}); err != nil {
				return factory.Result{}, fmt.Errorf("lease renewal: %w", err)
			}
		case result := <-done:
			if err := ctx.Err(); err != nil {
				return factory.Result{}, err
			}
			c := result.c
			if result.err != nil {
				c = factory.Command{Op: "fault", Evidence: result.err.Error()}
			} else if c.Op != "advance" && c.Op != "fault" {
				c = factory.Command{Op: "fault", Evidence: "invalid adapter operation"}
			}
			c.ID, c.Station, c.Epoch = item.ID, item.Station, epoch
			return w.Authority.Do(w.Actor, c)
		}
	}
}
