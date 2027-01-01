package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (c call) exceptionBegin(f *host.Factory) error {
	lasts, args, err := option(c.args, "--for")
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errUsage
	}
	var asked engine.Duration
	if lasts != "" {
		if err := asked.UnmarshalText([]byte(lasts)); err != nil {
			return err
		}
	}
	by, err := c.excepting(f, factory.ExceptionBegin)
	var away factory.Away
	kept := errors.As(err, &away)
	if err != nil && !kept {
		return err
	}
	begin := f.BeginException
	if kept {
		begin = f.KeepException
	}
	machine, _ := os.Hostname()
	if from := c.given.from; from != nil {
		machine = cloud.NameOf(from.Hosts, from.Host)
	}
	x, err := begin(c.ctx, args[0], strings.Join(args[1:], " "), time.Duration(asked), machine, by.Actor)
	if err != nil {
		return err
	}
	c.say("%s is open for repository %s until %s", x.ID, x.Repository, clock(x.Until))
	c.say("%s asks to bring the repository into line, and waits for the end of the exception", x.Request)
	c.tellsKept(away)
	return nil
}

func (c call) excepting(f *host.Factory, act string) (factory.Caller, error) {
	by, err := c.who(f, act)
	if err != nil {
		return by, err
	}
	if c.given.from == nil {
		if c.given.text, err = f.ExceptionsGiven(); err != nil {
			return by, err
		}
	}
	if err := c.here(f, act, by); err != nil {
		return by, err
	}
	if from := c.given.from; from != nil {
		err = f.TakeExceptions(*from)
	}
	return by, err
}

func (c call) tellsKept(away factory.Away) {
	if !away.Since.IsZero() {
		c.say("the server has not answered since %s: this holds on this machine now, and the ledger and the request follow once the server answers", clock(away.Since))
	}
}

func (c call) exceptionEnd(f *host.Factory) error {
	what := strings.Join(c.args, " ")
	by, err := c.excepting(f, factory.ExceptionEnd)
	var away factory.Away
	kept := errors.As(err, &away)
	if err != nil && !kept {
		return err
	}
	end := f.EndException
	if kept {
		end = f.KeepExceptionEnd
	}
	ended, err := end(what, by.Actor)
	if err != nil {
		return err
	}
	c.say("ended %s", strings.Join(ended, ", "))
	c.tellsKept(away)
	return nil
}

func exceptionLines(all []engine.Exception, now time.Time) (lines []string) {
	for _, x := range slices.Backward(all) {
		at := x.Until.Local().Format(time.DateTime)
		if x.Open(now) {
			lines = append(lines, fmt.Sprintf("exception %s is open for repository %s until %s: %s", x.ID, x.Repository, at, plain(x.Reason)))
		} else {
			lines = append(lines, fmt.Sprintf("exception %s for repository %s ended by itself at %s, and nobody has said what was changed: satelle exception end WHAT", x.ID, x.Repository, at))
		}
	}
	return lines
}
