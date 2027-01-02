package main

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host"
)

func (c call) doctor(root string) error {
	findings := host.Doctor(c.ctx, root, Version, form(), Build == released)
	if err := host.Ended(c.ctx); err != nil {
		return err
	}
	if c.json {
		if err := c.encode(findings); err != nil {
			return err
		}
	} else {
		c.diagnosis(findings)
	}
	if slices.ContainsFunc(findings, host.Finding.Wrong) {
		return errors.New("doctor found faults")
	}
	return nil
}

func (c call) diagnosis(findings []host.Finding) {
	for _, part := range [][2]string{{host.PartMachine, "this machine"}, {host.PartFiles, "the files of the factory"}, {host.PartWork, "the work that stands still"}} {
		of := slices.DeleteFunc(slices.Clone(findings), func(n host.Finding) bool { return n.Part != part[0] })
		wrong := onceEach(of)
		switch {
		case len(wrong) != 0:
			c.say("%s: %s", part[1], counted(len(wrong), "fault", "faults"))
		case slices.ContainsFunc(of, func(n host.Finding) bool { return n.Missed }):
			c.say("%s: nothing wrong was found, and not all of it was looked at", part[1])
		default:
			c.say("%s: nothing is wrong", part[1])
		}
		for _, n := range wrong {
			what := n.What
			if n.State != "" {
				what += ": " + stateText(n.State, n.Until)
			}
			c.say("fault  %s: %s\n       fix: %s", what, n.Fault, n.Fix)
		}
		for _, n := range of {
			if n.Note != "" && !n.Missed {
				c.say("note   %s: %s", n.What, n.Note)
			}
		}
	}
	if waits := waiting(findings); len(waits) != 0 {
		c.say("nothing to do about: %s", strings.Join(waits, ", "))
	}
	var missed []string
	for _, n := range findings {
		if n.Missed {
			missed = append(missed, n.What+" ("+cmp.Or(n.Note, "no answer in time")+")")
		}
	}
	if len(missed) != 0 {
		c.say("not looked at: %s", strings.Join(missed, ", "))
	}
}

func onceEach(of []host.Finding) (wrong []host.Finding) {
	for _, n := range of {
		if !n.Wrong() {
			continue
		}
		service := strings.HasPrefix(n.What, "service")
		i := slices.IndexFunc(wrong, func(o host.Finding) bool {
			if o.Fault == n.Fault && o.State == n.State && (o.Fix == n.Fix || n.State != "") {
				return true
			}
			return o.Fix == n.Fix && service && strings.HasPrefix(o.What, "service")
		})
		if i < 0 {
			wrong = append(wrong, n)
			continue
		}
		wrong[i].What += ", " + n.What
		if wrong[i].Fault != n.Fault {
			wrong[i].Fault += "; " + n.Fault
		}
	}
	return wrong
}

func waiting(findings []host.Finding) (waits []string) {
	limited := map[string]bool{}
	for _, n := range findings {
		if n.State == cloud.AtLimit {
			limited[n.What[:strings.LastIndex(n.What, " in ")]] = true
		}
	}
	if len(limited) != 0 {
		waits = append(waits, counted(len(limited), "agent", "agents")+" at the limit")
	}
	for _, n := range findings {
		if n.Waits != "" {
			waits = append(waits, counted(len(n.Items), "item waits ", "items wait ")+n.Waits)
		}
	}
	return waits
}

func counted(n int, one, several string) string {
	if n == 1 {
		several = one
	}
	return fmt.Sprintf("%d %s", n, several)
}
