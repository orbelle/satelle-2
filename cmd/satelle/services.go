package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host/factory"
)

type notWell string

func (e notWell) Error() string { return string(e) }

func (c call) services(dir string) error {
	if len(c.args) != 0 {
		return errUsage
	}
	root, err := factory.Find(dir)
	if err != nil {
		return err
	}
	said, err := factory.Services(c.ctx, root)
	if err != nil {
		return err
	}
	if c.json {
		if err := c.encode(said); err != nil {
			return err
		}
	} else {
		c.stand(said)
	}
	if faults := faultsOfServices(said); len(faults) != 0 {
		return notWell(strings.Join(faults, "; "))
	}
	return nil
}

func hubAnswers(h cloud.HubStands) bool { return h.Answers != nil && *h.Answers }

func onMachine(copied cloud.CopyStands) string {
	if copied.Machine == "" {
		return ""
	}
	return " on " + plain(copied.Machine)
}

func faultsOfServices(said cloud.Services) (faults []string) {
	names := []string{cloud.ServerName}
	if !said.Hub.Own {
		names = append(names, cloud.HubName)
	}
	for _, name := range names {
		if !slices.ContainsFunc(said.Copies, func(copied cloud.CopyStands) bool { return copied.Name == name && !copied.Silent }) {
			faults = append(faults, "no copy of "+name+" is heard")
		}
	}
	for _, copied := range said.Copies {
		if !copied.Silent && !copied.Database {
			faults = append(faults, "the database of "+plain(copied.Name)+onMachine(copied)+" does not answer")
		}
	}
	if !said.Hub.Own && !hubAnswers(said.Hub) {
		faults = append(faults, cloud.HubName+" does not answer")
	}
	return faults
}

func answering(answers bool, ms *float64) string {
	switch {
	case !answers:
		return "does not answer"
	case ms == nil:
		return "answers"
	}
	return fmt.Sprintf("answers in %g ms", *ms)
}

func (c call) stand(said cloud.Services) {
	for _, copied := range said.Copies {
		c.say("%s %s%s", plain(copied.Name), plain(copied.Version), onMachine(copied))
		started, heard := "not told", clock(copied.Heard)
		if !copied.Started.IsZero() {
			started = clock(copied.Started)
		}
		if copied.Silent {
			heard += ", silent, and the rest is what it said last"
		}
		rows := [][]string{
			{"commit", cmp.Or(plain(copied.Commit), "not known")},
			{"started", started},
			{"last heard", heard},
			{"database", answering(copied.Database, copied.DatabaseMS)},
		}
		switch {
		case copied.Errors == nil:
			rows = append(rows, []string{"errors", "not told"})
		case len(copied.Errors) == 0:
			rows = append(rows, []string{"errors", "none"})
		}
		for _, kind := range copied.Errors {
			rows = append(rows, []string{"errors", fmt.Sprintf("%d of %s: %s", kind.Count, plain(kind.Route), plain(kind.Shows))})
		}
		c.table(rows)
	}
	if said.Hub.Own {
		c.say("%s does the work of %s", cloud.ServerName, cloud.HubName)
	} else {
		c.say("%s %s", cloud.HubName, answering(hubAnswers(said.Hub), said.Hub.MS))
	}
	live := "up to date"
	if said.LiveRows.Behind != 0 {
		live = fmt.Sprintf("%d events behind", said.LiveRows.Behind)
		if !said.LiveRows.Since.IsZero() {
			live += " since " + clock(said.LiveRows.Since)
		}
	}
	c.say("live data of %s: %s", plain(said.Factory), live)
}
