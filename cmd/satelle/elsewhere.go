package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/host"
)

func (c call) elsewhere(f *host.Factory, id string, tell func(call, cloud.ItemIn)) error {
	j, err := f.Joined()
	if err != nil {
		return err
	}
	if j == nil {
		return fmt.Errorf("there is no item %s", id)
	}
	found, err := itemAt(c.ctx, j.Server, id)
	if err == nil && len(found.Factories) == 0 && found.Only != "" {
		err = fmt.Errorf("this machine is signed in with a key for the factory %s only", found.Only)
	}
	switch {
	case err != nil:
		return fmt.Errorf("this factory has no item %s, and other factories were not looked at: %s", id, plain(err.Error()))
	case len(found.Factories) == 0 && len(found.Unread) != 0:
		return fmt.Errorf("%s was not found, and whether it exists is not known: the ledger of %s could not be read now", id, plain(strings.Join(found.Unread, ", ")))
	case len(found.Factories) == 0:
		return fmt.Errorf("there is no item %s in this factory, nor in another one that may be read from here", id)
	case c.json:
		return c.encode(found)
	}
	var told strings.Builder
	to := call{out: &told}
	for _, in := range found.Factories {
		to.say("%s  %s", id, in.Title)
		to.table([][]string{{"factory", in.Factory}, {"step", in.Step}})
		tell(to, in)
		if in.LeftOut != "" {
			to.say("\nleft out: %s", in.LeftOut)
		}
		to.say("")
	}
	c.outside("", told.String())
	return nil
}

func itemAt(ctx context.Context, server, id string) (cloud.FoundItem, error) {
	s, err := client.SignedIn(server)
	if err != nil {
		return cloud.FoundItem{}, err
	}
	return s.Item(ctx, id)
}

func (c call) storyIn(in cloud.ItemIn) {
	if in.Text != "" {
		c.say("\n%s", strings.TrimSpace(in.Text))
	}
	if len(in.Results) != 0 {
		c.say("\ngates")
	}
	var gates [][]string
	for _, r := range in.Results {
		gates = append(gates, []string{r.Gate, r.Verdict, r.Reason, r.JudgedBy, clock(r.At)})
	}
	c.table(gates)
	c.logIn(in)
}

func (c call) logIn(in cloud.ItemIn) {
	if len(in.Log) != 0 {
		c.say("\nledger")
	}
	list := entries(in.Log)
	c.entries(list, othersIn(list, nil))
}
