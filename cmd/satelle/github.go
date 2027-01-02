package main

import (
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (c call) github(f *host.Factory) error {
	does := ""
	if len(c.args) != 0 {
		does = c.args[0]
	}
	words, known := map[string]int{"": 0, cloud.GitHubConnect: 1, cloud.GitHubRemove: 2, cloud.GitHubDisconnect: 1}[does]
	if !known || len(c.args) != words || c.json && (does == cloud.GitHubRemove || does == cloud.GitHubDisconnect) {
		return errUsage
	}
	if does != "" {
		if err := factory.MachineMayAct(f.Root, "github "+does); err != nil {
			return err
		}
	}
	switch does {
	case cloud.GitHubRemove:
		factory, err := f.RemoveGitHub(c.ctx, c.args[1])
		if err == nil {
			c.say("%s is taken out of the factory %s", plain(c.args[1]), plain(factory))
		}
		return err
	case cloud.GitHubDisconnect:
		factory, err := f.DisconnectGitHub(c.ctx)
		if err == nil {
			c.say("the factory %s is disconnected from GitHub", plain(factory))
		}
		return err
	}
	reads := f.GitHub
	if does == cloud.GitHubConnect {
		reads = f.ConnectGitHub
	}
	stands, err := reads(c.ctx)
	if err != nil {
		return err
	}
	if c.json {
		return c.encode(stands)
	}
	c.standsAtGitHub(stands)
	return nil
}

func (c call) standsAtGitHub(s factory.GitHubStands) {
	line := "the factory " + s.Factory + " is not connected to GitHub"
	if s.Connected {
		line = "the factory " + s.Factory + " is connected to " + s.Organisation + " at GitHub"
	}
	switch {
	case s.Uninstalled:
		line += ", where the App was uninstalled"
	case s.Suspended:
		line += ", where the App is suspended"
	}
	c.say("%s", plain(line))
	var rows [][]string
	for _, r := range s.Repositories {
		var next []string
		for _, part := range [][]string{{"", r.Why}, {"run: ", r.Run}, {"open: ", r.Open}} {
			if part[1] != "" {
				next = append(next, part[0]+plain(part[1]))
			}
		}
		rows = append(rows, []string{plain(r.Name), r.Is, strings.Join(next, "; ")})
	}
	c.table(rows)
}
