package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
)

type sending struct {
	args    []string
	text    []byte
	file    string
	commit  string
	by      engine.Actor
	goes    bool
	from    *host.Carried
	changes bool
	away    atomic.Bool
}

type endedThere int

func (e endedThere) Error() string { return fmt.Sprintf("the prime ended it with %d", int(e)) }

var ofPrime = []string{
	"story new", "story revise", "story tag", "story contributor", "request", "hand-in", "process take", "process decline",
	"move", "hold", "unhold", "order", "answer", "ask", "raise", "finding settle", "begin", "leave", "reply", "take-back", "seen", "explain",
	"action pass", "action withdraw", "action resolve",
	"message tell", "message answer", "message decline", "message write", "message ask", "message read", "message receive", "message take", "message sent", "message delivered", "message failed",
	"apply", "start", "setting", "lead", "machine changed", "schedule start", "schedule hold", "schedule unhold", host.ExceptionBegin, host.ExceptionEnd,
}

func forPrime(name string) bool { return slices.Contains(ofPrime, name) }

func named(item string) []string {
	if item == "" {
		return nil
	}
	return []string{item}
}

func absolute(args []string, at string, until time.Time) []string {
	args = slices.Clone(args)
	if i := slices.Index(args, "--until"); i >= 0 && i+1 < len(args) && args[i+1] == at {
		args[i+1] = until.Format(time.RFC3339Nano)
	}
	return args
}

func (c call) with(name string, args []string) (_ call, err error) {
	if slices.Contains(forWish, name) {
		c.forMessage, args, err = wishIn(args)
	}
	c.args = args
	return c, err
}

func (c call) withFile(do func(file string) (string, error)) (string, error) {
	name, from := c.given.file, c.given.from
	if from == nil {
		return do(name)
	}
	dir, err := os.MkdirTemp("", "satelle-command-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, filepath.Base(name))
	if err := os.WriteFile(file, from.Text, 0o600); err != nil {
		return "", err
	}
	return do(file)
}

func (c call) afar(f *host.Factory, name string) error {
	c.given.away.Store(true)
	defer c.given.away.Store(false)
	if err := host.Ended(c.ctx); err != nil {
		return err
	}
	text := c.given.text
	if c.given.file != "" {
		var err error
		if text, err = os.ReadFile(c.given.file); err != nil {
			return err
		}
	}
	command := cloud.Command{Act: name, Args: c.given.args, Text: text, Commit: c.given.commit, Terminal: c.typed, By: c.given.by.Name, Kind: c.given.by.Kind}
	sends := f.Command
	if as := c.given.by.StandsIn; as != nil {
		command.Session = as.Session
		sends = func(ctx context.Context, command cloud.Command) (cloud.Answer, error) {
			return f.ActElsewhere(ctx, as.Item, command)
		}
	}
	a, err := sends(c.ctx, command)
	if err != nil {
		return err
	}
	if name == "lead" && *a.Exit == 0 {
		return c.leads(f.AwaitLead(c.ctx, c.args[0], moving))
	}
	_, unprinted := c.out.Write(a.Out)
	_, unsaid := c.err.Write(a.Err)
	if err := errors.Join(unprinted, unsaid); err != nil || *a.Exit == 0 {
		return err
	}
	return endedThere(*a.Exit)
}

func (c call) carries(f *host.Factory) func(context.Context, host.Carried) (cloud.Answer, error) {
	return func(ctx context.Context, from host.Carried) (cloud.Answer, error) {
		do, name := c.commands[from.Act], from.Act
		no := cloud.Answer{Refused: "the prime does not carry out this command for another machine: " + name}
		if !forPrime(name) {
			return no, nil
		}
		var out, fault bytes.Buffer
		c := call{ctx: ctx, out: &out, err: &fault, in: bytes.NewReader(from.Text), typed: from.Terminal, given: &sending{from: &from}}
		c, err := c.with(name, from.Args)
		if err == nil && (len(c.args) < do.least || do.most >= 0 && len(c.args) > do.most) {
			err = errUsage
		}
		if err == nil {
			err = do.run(c, f)
		}
		var later host.NotYet
		switch {
		case errors.As(err, &later):
			return cloud.Answer{}, later
		case err != nil && ctx.Err() != nil:
			return cloud.Answer{}, ctx.Err()
		case err == nil && !c.given.changes:
			return no, nil
		}
		code := reports(err, &fault)
		return cloud.Answer{Out: out.Bytes(), Err: fault.Bytes(), Exit: &code}, nil
	}
}
