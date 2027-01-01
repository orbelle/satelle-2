package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/ledger"
)

func (c call) attachment(f *host.Factory) (err error) {
	number, name, path := c.args[0], c.args[1], c.args[2]
	event, err := strconv.ParseUint(number, 10, 64)
	if err != nil {
		return errUsage
	}
	if err := factory.MachineMayAct(f.Root, "attachment"); err != nil {
		return err
	}
	item, err := f.ItemOf(event)
	if err != nil {
		return err
	}
	if err := mayRead(f, item); err != nil {
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%s is already here, and nothing is written over it", path)
	}
	data, err := f.Attachment(c.ctx, item, event, name)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err = errors.Join(err, file.Close()); err != nil {
		os.Remove(path)
		return err
	}
	c.say("wrote %s", plain(path))
	return nil
}

func attachmentLine(a ledger.Attachment) string {
	return fmt.Sprintf("%q, %s, %d bytes", a.Name, a.Type, a.Size)
}

func addedOf(all []ledger.Attachment) []string {
	var said []string
	for _, a := range all {
		said = append(said, plain(attachmentLine(a)))
	}
	if len(said) == 0 {
		return nil
	}
	return []string{"with attachment", strings.Join(said, "; ")}
}

func attachedTo(s work.Status, item string) (all []engine.Attached) {
	for _, a := range s.Attached {
		if a.Item == item {
			all = append(all, a.Attached...)
		}
	}
	return all
}

func attachedLines(all []engine.Attached) (lines []string) {
	for _, a := range all {
		line := fmt.Sprintf("attachment %s, with %s %d from %s", attachmentLine(a.Attachment), a.With, a.Event, a.By)
		if a.Away != nil {
			line += ", taken away by " + a.Away.By
		}
		lines = append(lines, line)
	}
	return lines
}

func attachedWith(s work.Status, w engine.Unanswered) string {
	var with []engine.Attached
	for _, a := range attachedTo(s, w.Item) {
		if a.Event == w.ID {
			with = append(with, a)
		}
	}
	return plain(strings.Join(attachedLines(with), "; "))
}
