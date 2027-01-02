package factory

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	offPath     = " is not on the PATH"
	takesNoPush = " takes no push: "
	OfScripts   = "script "
	ofCheck     = "check "
	ofShown     = "shown check "
)

type NamedCheck struct {
	Script       string
	Steps        map[string][]string
	Gates        []string
	Repositories []string
}

func (n NamedCheck) Need(name string) string {
	if len(n.Steps)+len(n.Gates) == 0 {
		return ofShown + name
	}
	return ofCheck + name
}

func checkIn(need string) (name string, is bool) {
	if name, is = strings.CutPrefix(need, ofCheck); is {
		return name, true
	}
	return strings.CutPrefix(need, ofShown)
}

func (n NamedCheck) fault(name string) error {
	if name != strings.TrimSpace(name) || name == "" || strings.ContainsFunc(name, unicode.IsControl) {
		return errors.New(" has a name that is blank, begins or ends with white space, or holds a control character")
	}
	for _, own := range []string{cloud.OfAgent, OfTool, RepositoryOf(""), cloud.OfRemote, OfScripts} {
		if strings.HasPrefix(name, own) {
			return fmt.Errorf(" has a name that begins with %q, as a part of satelle's own does", own)
		}
	}
	lists := map[string][]string{"gates": n.Gates, "repositories": n.Repositories}
	for flow, steps := range n.Steps {
		lists["steps."+flow] = append([]string{}, steps...)
	}
	for _, key := range slices.Sorted(maps.Keys(lists)) {
		switch list := lists[key]; {
		case list != nil && len(list) == 0:
			return fmt.Errorf(".%s is empty", key)
		case slices.Contains(list, ""):
			return fmt.Errorf(".%s holds an empty name", key)
		}
	}
	switch {
	case n.Script == "":
		return errors.New(".script is missing")
	case n.Steps != nil && len(n.Steps) == 0:
		return errors.New(".steps is empty")
	case len(n.Repositories) != 0 && len(n.Steps)+len(n.Gates) == 0:
		return errors.New(".repositories limits the steps and gates that need the check, and it names none")
	}
	return nil
}

func (f *Factory) ChecksFor(c Config, a engine.Action) (needs []string) {
	if len(c.Checks) == 0 {
		return nil
	}
	where, err := f.Target(a.Item)
	if err != nil {
		return nil
	}
	gates := []string{a.Gate}
	if a.Gate == "" {
		gates = f.GatesBeforePush(a)
	}
	for _, name := range slices.Sorted(maps.Keys(c.Checks)) {
		n := c.Checks[name]
		if len(n.Repositories) != 0 && !slices.Contains(n.Repositories, where) {
			continue
		}
		if a.Gate == "" && slices.Contains(n.Steps[a.Workflow], a.Step) || slices.ContainsFunc(n.Gates, func(gate string) bool { return slices.Contains(gates, gate) }) {
			needs = append(needs, n.Need(name))
		}
	}
	return needs
}

func (f *Factory) EquipmentFor(ctx context.Context, c Config, a engine.Action) []string {
	return append(f.ToolsFor(ctx, c, a), f.ChecksFor(c, a)...)
}

func (m Machine) CheckLimit() time.Duration { return cmp.Or(time.Duration(m.CheckTime), Trying) }

type SaysWell string

func (s SaysWell) Error() string { return string(s) }

type NoRemote string

func (n NoRemote) Error() string { return string(n) }

var ErrCut = errors.New("the look was ended")

type Ask = offers.Ask

func (f *Factory) sourceNow() string {
	source, _ := f.Source()
	return source
}

func (f *Factory) CheckNow() *cloud.Check {
	source, lacks := f.sourceNow(), f.commandLacksHere()
	f.Able.Mu.Lock()
	defer f.Able.Mu.Unlock()
	c := f.Able.check(source, time.Now())
	for i, p := range c.Parts {
		name, _ := strings.CutPrefix(p.Name, cloud.OfAgent)
		if why := lacks[CommandsOf(name)]; why != "" && p.Passed && p.Name == AgentOf(name) {
			c.Parts[i].Why = strings.TrimPrefix(p.Why+"; "+why, "; ")
		}
	}
	return c
}

func (a *Able) check(source string, now time.Time) *cloud.Check {
	c := &cloud.Check{State: cloud.CheckRuns, Answered: a.answered()}
	if a.Parts == nil {
		return c
	}
	failed, waits := false, a.Listed != "" && a.Listed != source
	for _, need := range a.Parts {
		found, ok := a.Found[need]
		if ok && found.None {
			continue
		}
		p := cloud.Part{Name: need, Passed: ok, Due: !ok || !now.Before(found.Until), Why: found.Said, At: found.At}
		if name, is := checkIn(need); is {
			p.Name, p.Narrow = name, true
		}
		if ok && found.Fault != "" {
			p.Passed, p.Narrow, p.Why = false, a.narrow(need, found.Fault), found.Fault+a.instead(need)
			failed = failed || !p.Narrow
		}
		if found.Fault == "" && !found.Late.IsZero() {
			p.Passed, p.Due = a.Passed, !a.Passed
			if a.Passed {
				p.Why = "it did not answer in time while this machine was under load, and is asked once more: " + found.Slow
			}
		}
		waits = waits || p.Due && !p.Narrow
		if p.At.After(c.At) {
			c.At = p.At
		}
		c.Parts = append(c.Parts, p)
	}
	switch {
	case failed:
		c.State, a.Passed = cloud.CheckFailed, false
	case !waits:
		c.State, a.Passed = cloud.CheckPassed, true
	case a.Passed:
		c.State = cloud.CheckAgain
	}
	return c
}

func (a *Able) narrow(need, fault string) bool {
	if _, named := checkIn(need); named || strings.HasPrefix(need, cloud.OfAgent) {
		return true
	}
	if slices.ContainsFunc(a.Others, func(name string) bool { return slices.Contains(RepositoryParts(name), need) }) {
		return true
	}
	for name, t := range a.tools {
		if ToolOf(name, t.Version) == need && t.Gone(name, fault) {
			return len(UsersOf(t.Program(name), a.agents)) != 0
		}
	}
	return false
}

func (a *Able) instead(need string) string {
	name, is := strings.CutPrefix(need, cloud.OfAgent)
	other := a.agents[name].Fallback
	found, known := a.Found[AgentOf(other)]
	switch {
	case !is || other == "" || !known:
		return ""
	case found.Fault != "":
		return fmt.Sprintf("; its fallback %s does not answer: %s", other, found.Fault)
	}
	return fmt.Sprintf("; its fallback %s answers", other)
}

func (a *Able) answered() (ids []string) {
	for _, id := range slices.Sorted(maps.Keys(a.asked)) {
		if a.Parts != nil && !slices.ContainsFunc(a.Parts, func(need string) bool {
			found, ok := a.Found[need]
			return !ok || !found.Late.IsZero() || found.At.Before(a.asked[id])
		}) {
			ids = append(ids, id)
		}
	}
	return ids
}

func (a *Able) wanted() bool { return len(a.asked) != len(a.answered()) }

func (a *Able) Hears(open map[string]bool, now time.Time) (news bool) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	maps.DeleteFunc(a.asked, func(id string, _ time.Time) bool { return !open[id] })
	for id := range open {
		if _, known := a.asked[id]; known {
			continue
		}
		if a.asked == nil {
			a.asked = map[string]time.Time{}
		}
		a.asked[id], a.since, news = now, now, true
	}
	return news
}

func ReplaceFile(path, text string) error {
	part := path + ".part"
	return errors.Join(WriteFile(part, text), os.Rename(part, path))
}

func (c Config) Called(hosts []cloud.Host, name string) (found []cloud.Host) {
	shorts := cloud.Shorts(hosts)
	for _, h := range hosts {
		if h.Machine != "" && slices.Contains([]string{cloud.NameOf(hosts, h.ID), h.Machine, shorts[h.ID], c.Machines[h.Machine], fmt.Sprintf("machine %d", h.ID)}, name) {
			found = append(found, h)
		}
	}
	return found
}

func (c Config) OneCalled(hosts []cloud.Host, name string) (h cloud.Host, called string, err error) {
	found := c.Called(hosts, name)
	var known []string
	for _, h := range hosts {
		known = append(known, cloud.NameOf(hosts, h.ID))
	}
	slices.Sort(known)
	switch len(found) {
	case 0:
		return h, "", engine.Refusal(fmt.Sprintf("this factory has no machine %s: it has %s", name, strings.Join(known, ", ")))
	case 1:
		return found[0], cloud.NameOf(hosts, found[0].ID), nil
	}
	return h, "", engine.Refusal(fmt.Sprintf("more than one machine is called %s: name it as machine NUMBER, of %s", name, strings.Join(known, ", ")))
}
