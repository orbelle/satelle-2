package main

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	joinAs    = "--as"
	noService = "--no-service"
)

var does = map[string]string{
	staff.Lead:  "it can be prime, which hands the work out, and it works",
	staff.Work:  "it takes any step",
	staff.Own:   "it takes only steps of stories that you contribute to",
	staff.Watch: "it takes no step, and you use the commands and the screen",
}

func (c call) join(f *host.Factory) error {
	if _, err := c.who(f, "join"); err != nil {
		return err
	}
	as, args, err := option(c.args, joinAs)
	if err != nil {
		return err
	}
	only := slices.Contains(args, noService)
	args = slices.DeleteFunc(args, func(a string) bool { return a == noService })
	if len(args) > 1 || as != "" && staff.Needs(as) == "" {
		return errUsage
	}
	server := strings.Join(args, "")
	j, err := c.joinAs(f, server, as)
	if err != nil {
		return err
	}
	if j.Whole || j.Aside != 0 {
		c.say("joined to %s as %s: serve sends %d events, and each new one", j.Server, j.Name, j.Unsent)
	} else {
		c.say("joined to %s as %s", j.Server, j.Name)
	}
	c.say("this machine: %s", ledgerHere(j.Whole))
	if j.Aside != 0 {
		c.say("events of this machine that never reached the server before another machine was prime: %d; serve sets them aside in a file here, and satelle log names that file", j.Aside)
	}
	if len(j.Hosts) > 1 {
		c.say("the factory has %d machines: the prime hands the work out, and each does what it is there for", len(j.Hosts))
	}
	if h, known := thisHost(j); known {
		c.say("this machine does %s: %s", h.DoesNow(), does[h.Duty()])
	}
	if only {
		c.say("no service was set up: satelle service install, run in this factory, does it later")
		return nil
	}
	c.joinService(f.Root)
	return nil
}

func thisHost(j *host.Joined) (h cloud.Host, known bool) {
	if j == nil {
		return h, false
	}
	i := slices.IndexFunc(j.Hosts, func(h cloud.Host) bool { return h.This })
	if i < 0 {
		return h, false
	}
	return j.Hosts[i], true
}

func (c call) joinAs(f *host.Factory, server, as string) (*host.Joined, error) {
	if as != "" {
		return f.Join(c.ctx, server, as)
	}
	s, err := client.Which(server)
	if err != nil {
		return nil, err
	}
	was, err := f.Joined()
	if err != nil {
		return nil, err
	}
	again := was != nil && was.Server == s.Server
	if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
		if !again {
			return nil, fmt.Errorf("say what this machine does for the factory: satelle join %s %s", joinAs, strings.Join(staff.Duties(), "|"))
		}
		return f.Join(c.ctx, server, "")
	}
	now := ""
	if h, known := thisHost(was); again && known {
		now = cmp.Or(h.Chose, h.Duty())
	}
	c.say("What does this machine do for the factory?")
	for _, duty := range staff.Duties() {
		c.say("  %-6s %s; it needs the right %s", duty, does[duty], staff.Needs(duty))
	}
	lines := c.lines()
	for {
		prompt := "Type one of them: "
		if now != "" {
			prompt = "Type one of them, or nothing to keep " + now + ": "
		}
		fmt.Fprint(c.out, prompt)
		var said string
		select {
		case <-c.ctx.Done():
			return nil, c.ctx.Err()
		case line, more := <-lines:
			if !more {
				return nil, errors.New("nothing was chosen, and nothing is changed")
			}
			said = line
		}
		if staff.Needs(said) == "" && (said != "" || !again) {
			continue
		}
		j, err := f.Join(c.ctx, server, said)
		if client.Status(err) != http.StatusForbidden {
			return j, err
		}
		c.say("%s", host.Veiled(err))
	}
}

func (c call) lines() <-chan string {
	lines := make(chan string)
	go func() {
		defer close(lines)
		in := bufio.NewScanner(os.Stdin)
		for in.Scan() {
			select {
			case lines <- strings.TrimSpace(in.Text()):
			case <-c.ctx.Done():
				return
			}
		}
	}()
	return lines
}
