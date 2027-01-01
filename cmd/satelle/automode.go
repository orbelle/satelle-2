package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
)

const installAutomode = "install automode"

func automodeUsage() (text string) {
	for _, program := range factory.Automodes() {
		text += fmt.Sprintf("  %-34s%s\n", program+" "+installAutomode, "for a person at a terminal: show what this factory asks the auto mode to permit,") +
			fmt.Sprintf("%36s%s\n", "", "and write it into your own settings of "+program+" once you say yes")
	}
	return text
}

func (c call) installAutomode(f *host.Factory) error {
	by, err := c.who(f, installAutomode)
	if err != nil {
		return err
	}
	if err := f.MayDo(by, engine.RightAnswer); err != nil {
		return err
	}
	if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
		return errors.New(installAutomode + " is refused: it is for a person at a terminal, and this is none")
	}
	program := c.args[0]
	m, err := f.Automode(c.ctx, program)
	if err != nil {
		return err
	}
	if len(m.Changes) == 0 {
		c.say("nothing to change: the auto mode of %s has what this factory asks for", program)
		return nil
	}
	c.say("in %s:", m.Path)
	for _, change := range m.Changes {
		switch {
		case change.Old == "":
			c.say("  add        %s", change.New)
		case change.New == "":
			c.say("  take away  %s", change.Old)
		default:
			c.say("  change     %s\n      to     %s", change.Old, change.New)
		}
	}
	c.say("\nThis counts in every auto mode session of %s that you have on this machine, also outside of this factory.", program)
	fmt.Fprint(c.out, "Type yes to write it: ")
	if !c.yes() {
		c.say("\nnothing is changed")
		return nil
	}
	kept, err := m.Install()
	if kept != "" {
		c.say("the settings as they were are in %s", kept)
	}
	if err != nil {
		return err
	}
	if kept == "" {
		c.say("there were no settings before, so there is no copy")
	}
	c.say("installed")
	return nil
}

func (c call) yes() bool {
	said := make(chan bool, 1)
	go func() {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		said <- err == nil && strings.TrimSpace(line) == "yes"
	}()
	select {
	case <-c.ctx.Done():
		return false
	case yes := <-said:
		return yes && c.ctx.Err() == nil
	}
}
