package main

import (
	"fmt"

	"github.com/orbelle/satelle/v2/host/factory"
)

const installOwns = "install owns"

func ownsUsage() (text string) {
	for _, program := range factory.Asking() {
		text += fmt.Sprintf("  %-34s%s\n", program+" "+installOwns, "have each session of "+program+" in this repository ask before a command, in its") +
			fmt.Sprintf("%36s%s\n", "", "files here, whether owns.toml gives that command to another repository")
	}
	return text
}

func (c call) installOwns(here string) error {
	if len(c.args) != 1 {
		return errUsage
	}
	program := c.args[0]
	b, err := factory.InstallOwns(here, program)
	if err != nil {
		return err
	}
	if !b.Changed {
		c.say("nothing to change: %s has the hook that asks before a command who owns it", b.Path)
		return nil
	}
	c.tookAway(b)
	c.say("wrote %s: a session of %s here is refused a command that owns.toml of the applied factory gives to a repository", b.Path, program)
	c.say("commit that file, so that every checkout of the repository has it")
	return nil
}
