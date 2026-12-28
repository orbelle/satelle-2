package main

import (
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/host"
)

type wanted struct {
	ID    string
	Title string
	Text  string
	By    string
	At    time.Time
}

func (c call) processList(f *host.Factory) error {
	open, err := f.AboutProcess()
	if err != nil {
		return err
	}
	list := []wanted{}
	var rows [][]string
	for _, it := range open {
		w := wanted{it.ID, it.Title, it.Text, it.Asker(), it.Raised.At}
		list = append(list, w)
		rows = append(rows, []string{w.ID, clock(w.At), w.By, plain(w.Title)})
	}
	if c.json {
		return c.encode(list)
	}
	c.table(rows)
	return nil
}

func (c call) processTake(f *host.Factory) error {
	given := map[string]string{}
	ids := c.args
	for _, name := range []string{"--title", "--text", "--reason"} {
		var err error
		if given[name], ids, err = option(ids, name); err != nil {
			return err
		}
	}
	if len(ids) == 0 {
		return errUsage
	}
	by, err := c.change(f, "process take", ids...)
	if err != nil {
		return err
	}
	id, err := f.Take(ids, given["--title"], given["--text"], given["--reason"], by.Actor)
	if err != nil {
		return err
	}
	c.raised(f, id)
	return nil
}

func (c call) processDecline(f *host.Factory) error {
	by, err := c.change(f, "process decline", c.args[0])
	if err != nil {
		return err
	}
	if err := f.Decline(c.args[0], strings.Join(c.args[1:], " "), by.Actor); err != nil {
		return err
	}
	c.say("%s %s", c.args[0], f.Became(c.args[0]))
	return nil
}
