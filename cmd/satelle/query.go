package main

import (
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (c call) query(dir string) error {
	line := func(text []byte) error {
		_, err := c.out.Write(text)
		return err
	}
	if slices.Equal(c.args, []string{"--parts"}) {
		text, err := query.Parts()
		if err != nil {
			return err
		}
		return line(text)
	}
	wait, args, err := option(c.args, "--wait")
	if err != nil {
		return err
	}
	var goes factory.Going
	if wait != "" {
		var length engine.Duration
		if err := length.UnmarshalText([]byte(wait)); err != nil {
			return err
		}
		goes.Wait = (*time.Duration)(&length)
	}
	given := len(args)
	args = slices.DeleteFunc(args, func(a string) bool { return a == "--server" })
	server := len(args) != given
	given = len(args)
	args = slices.DeleteFunc(args, func(a string) bool { return a == "--follow" })
	if goes.Follow = len(args) != given; goes.Follow && goes.Wait != nil || server && (goes.Follow || goes.Wait != nil) {
		return errUsage
	}
	text, err := c.wordsGiven(args)
	if err != nil {
		return err
	}
	if server {
		root, err := factory.Find(dir)
		if err != nil {
			return err
		}
		return factory.QueryServer(c.ctx, root, []byte(text), line)
	}
	question, err := query.Read([]byte(text))
	if err != nil {
		return err
	}
	root, err := factory.Find(dir)
	if err != nil {
		return err
	}
	return factory.Query(c.ctx, root, c.opener, question, goes, line)
}
