package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	repositoryGood = time.Minute
	askLife        = time.Hour
	checkFile      = "check.json"
	asksFolder     = "asks"
	offPath        = " is not on the PATH"
	takesNoPush    = " takes no push: "
	ofScripts      = "script "
	ofCheck        = "check "
	ofShown        = "shown check "
	noCheck        = "its satelle does not know the machine check: run satelle update on it"
)

func scriptOf(name string) string { return ofScripts + name }

type NamedCheck struct {
	Script       string
	Steps        map[string][]string
	Gates        []string
	Repositories []string
}

func (n NamedCheck) need(name string) string {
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
	for _, own := range []string{cloud.OfAgent, ofTool, repositoryOf(""), cloud.OfRemote, ofScripts} {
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

func (f *Factory) checksFor(c Config, a engine.Action) (needs []string) {
	if len(c.Checks) == 0 {
		return nil
	}
	where, err := f.target(a.Item)
	if err != nil {
		return nil
	}
	gates := []string{a.Gate}
	if a.Gate == "" {
		gates = f.gatesBeforePush(a)
	}
	for _, name := range slices.Sorted(maps.Keys(c.Checks)) {
		n := c.Checks[name]
		if len(n.Repositories) != 0 && !slices.Contains(n.Repositories, where) {
			continue
		}
		if a.Gate == "" && slices.Contains(n.Steps[a.Workflow], a.Step) || slices.ContainsFunc(n.Gates, func(gate string) bool { return slices.Contains(gates, gate) }) {
			needs = append(needs, n.need(name))
		}
	}
	return needs
}

func (f *Factory) equipmentFor(ctx context.Context, c Config, a engine.Action) []string {
	return append(f.toolsFor(ctx, c, a), f.checksFor(c, a)...)
}

func (m Machine) checkTime() time.Duration { return cmp.Or(time.Duration(m.CheckTime), trying) }

type saysWell string

func (s saysWell) Error() string { return string(s) }

type noRemote string

func (n noRemote) Error() string { return string(n) }

var errCut = errors.New("the look was ended")

type ask struct {
	ID   string    `json:"id"`
	Host int64     `json:"host"`
	At   time.Time `json:"at"`
}

func (f *Factory) sourceNow() string {
	source, _ := f.source()
	return source
}

func (f *Factory) checkNow() *cloud.Check {
	source, lacks := f.sourceNow(), f.commandLacksHere()
	f.able.mu.Lock()
	defer f.able.mu.Unlock()
	c := f.able.check(source, time.Now())
	for i, p := range c.Parts {
		name, _ := strings.CutPrefix(p.Name, cloud.OfAgent)
		if why := lacks[commandsOf(name)]; why != "" && p.Passed && p.Name == agentOf(name) {
			c.Parts[i].Why = strings.TrimPrefix(p.Why+"; "+why, "; ")
		}
	}
	return c
}

func (a *able) check(source string, now time.Time) *cloud.Check {
	c := &cloud.Check{State: cloud.CheckRuns, Answered: a.answered()}
	if a.parts == nil {
		return c
	}
	failed, waits := false, a.listed != "" && a.listed != source
	for _, need := range a.parts {
		found, ok := a.found[need]
		if ok && found.none {
			continue
		}
		p := cloud.Part{Name: need, Passed: ok, Due: !ok || !now.Before(found.until), Why: found.said, At: found.at}
		if name, is := checkIn(need); is {
			p.Name, p.Narrow = name, true
		}
		if ok && found.fault != "" {
			p.Passed, p.Narrow, p.Why = false, a.narrow(need, found.fault), found.fault+a.instead(need)
			failed = failed || !p.Narrow
		}
		if found.fault == "" && !found.late.IsZero() {
			p.Passed, p.Due = a.passed, !a.passed
			if a.passed {
				p.Why = "it did not answer in time while this machine was under load, and is asked once more: " + found.slow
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
		c.State, a.passed = cloud.CheckFailed, false
	case !waits:
		c.State, a.passed = cloud.CheckPassed, true
	case a.passed:
		c.State = cloud.CheckAgain
	}
	return c
}

func (a *able) narrow(need, fault string) bool {
	if _, named := checkIn(need); named || strings.HasPrefix(need, cloud.OfAgent) {
		return true
	}
	for name, t := range a.tools {
		if toolOf(name, t.Version) == need && t.gone(name, fault) {
			return len(usersOf(t.program(name), a.agents)) != 0
		}
	}
	return false
}

func (a *able) instead(need string) string {
	name, is := strings.CutPrefix(need, cloud.OfAgent)
	other := a.agents[name].Fallback
	found, known := a.found[agentOf(other)]
	switch {
	case !is || other == "" || !known:
		return ""
	case found.fault != "":
		return fmt.Sprintf("; its fallback %s does not answer: %s", other, found.fault)
	}
	return fmt.Sprintf("; its fallback %s answers", other)
}

func (a *able) answered() (ids []string) {
	for _, id := range slices.Sorted(maps.Keys(a.asked)) {
		if a.parts != nil && !slices.ContainsFunc(a.parts, func(need string) bool {
			found, ok := a.found[need]
			return !ok || !found.late.IsZero() || found.at.Before(a.asked[id])
		}) {
			ids = append(ids, id)
		}
	}
	return ids
}

func (a *able) wanted() bool { return len(a.asked) != len(a.answered()) }

func (a *able) hears(open map[string]bool, now time.Time) (news bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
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

func (f *Factory) asksHere(now time.Time) (asks []ask) {
	files, _ := filepath.Glob(f.runtime(asksFolder, "*.json"))
	for _, file := range files {
		var one ask
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		if json.Unmarshal(data, &one) != nil || now.Sub(one.At) >= askLife {
			os.Remove(file)
			continue
		}
		asks = append(asks, one)
	}
	return asks
}

func (f *Factory) takeAsks(now time.Time) {
	mine, me, open := f.asksHere(now), f.role.this(), map[string]bool{}
	of := func(asks []ask) {
		for _, one := range asks {
			if one.Host == me {
				open[one.ID] = true
			}
		}
	}
	of(mine)
	for _, h := range f.role.known() {
		if !h.This && !h.Gone {
			o, _ := offered(h)
			of(o.Asks)
		}
	}
	news := f.able.hears(open, now)
	f.able.mu.Lock()
	changed := !slices.Equal(f.able.asks, mine)
	f.able.asks = mine
	f.able.mu.Unlock()
	if news || changed {
		f.share.hurry.Store(true)
	}
}

func (f *Factory) runsScript(ctx context.Context, dir string, base, env []string, whole bool, command string, args ...string) (engine.Report, error) {
	file, through, err := f.registered(ofScript, "")
	if err != nil {
		return engine.Report{}, err
	}
	defer ended(file)
	return engine.Commands{Args: args, Base: base, Env: env, Through: through, End: syscall.SIGTERM, Hide: veil, Whole: whole, Work: func(string) string { return f.Root },
		Scripts: func(string) string { return filepath.Join(dir, "scripts") }}.Run(ctx, engine.Action{Command: command}), nil
}

func inTime(ctx context.Context, limit time.Duration, command string, run func(context.Context) (engine.Report, error)) engine.Report {
	within, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	said, err := run(within)
	if err != nil {
		said = engine.Report{Verdict: engine.Cannot, Reason: veil(err.Error())}
	}
	if within.Err() != nil && ctx.Err() == nil && said.Verdict != engine.Passed {
		said = engine.Report{Verdict: engine.Cannot, Reason: strings.TrimSpace(fmt.Sprintf("%s took longer than %s. %s", command, engine.Duration(limit), said.Reason))}
	}
	return said
}

func (f *Factory) checkScript(ctx context.Context, c Config) error {
	return f.scriptPasses(ctx, c, c.Machine.Check, f.environ(c), nil)
}

func (f *Factory) scriptPasses(ctx context.Context, c Config, script string, base, env []string) error {
	_, err := f.scriptSays(ctx, c, script, base, env)
	return err
}

func (f *Factory) scriptSays(ctx context.Context, c Config, script string, base, env []string) (string, error) {
	said := inTime(ctx, c.Machine.checkTime(), script, func(ctx context.Context) (engine.Report, error) {
		dir, err := f.substrate(ctx, c.source)
		if err != nil {
			return engine.Report{}, err
		}
		return f.runsScript(ctx, dir, base, env, true, script)
	})
	if said.Verdict == engine.Passed {
		return said.Reason, nil
	}
	return "", errors.New(cmp.Or(said.Reason, "it did not pass, and printed nothing"))
}

type learning struct {
	config Config
	agents map[string]Agent
	known  map[string]bool
	all    sync.WaitGroup
}

func (f *Factory) learn(ctx context.Context) error {
	f.takeAsks(time.Now())
	l, err := f.looks(ctx)
	if l == nil || err != nil {
		return err
	}
	l.all.Wait()
	f.able.sees(l.known)
	return errors.Join(f.noteLacks(), f.noteWords(), f.noteCheck())
}

func (f *Factory) looks(ctx context.Context) (*learning, error) {
	f.able.turn.Lock()
	defer f.able.turn.Unlock()
	source, err := f.source()
	if err != nil {
		return nil, err
	}
	if f.lacksAt(ctx, source) != nil {
		return nil, nil
	}
	unread := f.unreadable(ctx, source)
	f.able.mu.Lock()
	f.able.unread = unread
	f.able.mu.Unlock()
	c, err := f.configAt(ctx, source)
	if err != nil {
		return nil, err
	}
	all, err := f.agentsAt(ctx, source)
	if err != nil {
		return nil, err
	}
	agents, err := f.agentsHere(ctx, source)
	if err != nil {
		return nil, err
	}
	tools, err := f.toolsAt(ctx, source)
	if err != nil {
		return nil, err
	}
	self, many := f.self(), f.role.many()
	if err := f.settle(c); err != nil {
		return nil, err
	}
	number, _ := f.allows(c)
	f.able.may(number)
	f.able.lists(source, many, all, tools)
	l, began := &learning{config: c, agents: agents, known: map[string]bool{}}, time.Now()
	idle := f.able.rests(self.TakesNone())
	var later []func()
	look := func(need string, good, bad time.Duration, do func() error) {
		l.known[need] = true
		if idle || ctx.Err() != nil {
			return
		}
		later = append(later, func() {
			f.able.learn(need, good, bad, func() error {
				err := do()
				if ctx.Err() != nil {
					return errCut
				}
				return err
			})
		})
	}
	f.lookAtParts(ctx, l, tools, look)
	parts := slices.Sorted(maps.Keys(l.known))
	if keepsApart != nil {
		look(setApart, accessGood, again, keepsApart)
	}
	if limit := f.runMemory(c).Most; limit != 0 {
		look(holdsRun, accessGood, secretBad, func() error { return f.holdsMemory(ctx, c, limit) })
	}
	f.lookAtTools(ctx, tools, Tool.scoped, look)
	f.lookAtWords(ctx, c, look)
	if self.TakesAny() {
		f.lookAtSecrets(ctx, c, many, look)
	}
	if many && !self.TakesNone() {
		f.learnTrials(ctx, c, agents, look)
	}
	f.able.keepOnly(l.known, parts, began)
	for _, do := range later {
		l.all.Go(do)
	}
	return l, nil
}

func (f *Factory) lookAtTools(ctx context.Context, tools map[string]Tool, which func(Tool) bool, look learner) {
	began := time.Now()
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		if t := tools[name]; which(t) {
			look(toolOf(name, t.Version), accessGood, again, func() error {
				err := f.lacksTool(ctx, name, t)
				if err != nil && t.gone(name, err.Error()) {
					f.able.losesProgram(name, t, began)
				}
				return err
			})
		}
	}
}

func (f *Factory) lookAtParts(ctx context.Context, l *learning, tools map[string]Tool, look learner) {
	c := l.config
	f.lookAtTools(ctx, tools, Tool.everywhere, look)
	concealKeys(l.agents)
	for _, name := range slices.Sorted(maps.Keys(l.agents)) {
		since := f.able.asksSince(agentOf(name))
		look(agentOf(name), agentGood, agentBad, func() error { return f.answers(ctx, name, l.agents[name], c, l.agents, since) })
	}
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		r, begun := c.Repositories[name], f.begun.Repositories[name]
		look(repositoryOf(name), repositoryGood, again, func() error {
			err := r.there(ctx)
			if err != nil && begun != "" {
				return errors.New(begun)
			}
			return err
		})
		look(remoteOf(name), accessGood, pause, func() error {
			remote, err := r.remote(ctx)
			switch {
			case err != nil && begun != "":
				return errors.New(begun)
			case err != nil && !f.role.started:
				return noRemote(err.Error())
			case err != nil:
				return err
			}
			return r.lets(ctx, remote)
		})
	}
	if c.Machine.Check != "" {
		look(scriptOf(c.Machine.Check), accessGood, secretBad, func() error { return f.checkScript(ctx, c) })
	}
	for _, name := range slices.Sorted(maps.Keys(c.Checks)) {
		n := c.Checks[name]
		look(n.need(name), accessGood, secretBad, func() error {
			said, err := f.scriptSays(ctx, c, n.Script, f.environ(c), nil)
			if err != nil {
				return err
			}
			return saysWell(said)
		})
	}
}

func (f *Factory) lookAtSecrets(ctx context.Context, c Config, many bool, look learner) {
	names := slices.Sorted(maps.Keys(c.Secrets))
	if !many {
		unread := f.able.unreadSecrets()
		names = slices.DeleteFunc(names, func(name string) bool {
			return (c.Pool == nil || c.Pool.Secret != name) && !slices.Contains(unread, name) && len(f.able.ofTools([]string{secretOf(name)})) == 0
		})
	}
	for _, name := range names {
		look(secretOf(name), secretGood, secretBad, func() error {
			_, err := f.readWithTools(ctx, c, name)
			return err
		})
	}
}

func (f *Factory) noteCheck() error {
	f.able.noting.Lock()
	defer f.able.noting.Unlock()
	c := f.checkNow()
	same := *c
	same.At, same.Parts = time.Time{}, slices.Clone(c.Parts)
	for i := range same.Parts {
		same.Parts[i].At = time.Time{}
	}
	said, err := json.Marshal(same)
	if err != nil || string(said) == f.able.said {
		return err
	}
	text, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := replaceFile(f.runtime(checkFile), string(text)); err != nil {
		return err
	}
	if len(c.Answered) != 0 {
		f.share.hurry.Store(true)
	}
	f.able.said = string(said)
	return nil
}

func replaceFile(path, text string) error {
	part := path + ".part"
	return errors.Join(writeFile(part, text), os.Rename(part, path))
}

func (f *Factory) keptCheck() *cloud.Check {
	var c cloud.Check
	data, err := os.ReadFile(f.runtime(checkFile))
	if err != nil || json.Unmarshal(data, &c) != nil {
		return nil
	}
	return &c
}

func (f *Factory) awaitsCheck(ctx context.Context) (why string) {
	for ctx.Err() == nil {
		switch c := f.checkNow(); c.State {
		case cloud.CheckPassed:
			return ""
		case cloud.CheckFailed:
			return c.Says()
		}
		wait(ctx, every)
	}
	return ""
}

type Unpassed struct {
	Machine string
	State   string
	Why     string       `json:",omitempty"`
	Lacks   []cloud.Lack `json:",omitempty"`
}

func unpassed(name string, c *cloud.Check) (u Unpassed, is bool) {
	switch {
	case c == nil:
		return Unpassed{Machine: name, State: cloud.CheckRuns, Why: noCheck}, true
	case c.State == cloud.CheckPassed || c.State == cloud.CheckAgain:
		return u, false
	}
	u = Unpassed{Machine: name, State: c.State}
	for _, p := range c.Lacks() {
		u.Lacks = append(u.Lacks, cloud.Lack{What: p.Name, Why: p.Why})
	}
	if len(u.Lacks) == 0 {
		u.Why = c.Says()
	}
	return u, true
}

func (f *Factory) unpassed(hosts []cloud.Host) (all []Unpassed) {
	add := func(name string, c *cloud.Check) {
		if u, is := unpassed(name, c); is {
			all = append(all, u)
		}
	}
	if len(hosts) == 0 {
		if f.Serving() {
			add(f.fullName(), cmp.Or(f.keptCheck(), &cloud.Check{State: cloud.CheckRuns}))
		}
		return all
	}
	for _, h := range hosts {
		switch {
		case h.TakesNone():
		case h.This && f.Serving():
			add(cloud.NameOf(hosts, h.ID), cmp.Or(f.keptCheck(), &cloud.Check{State: cloud.CheckRuns}))
		case !h.This && h.Serves && !h.Gone && h.Cannot() == "":
			add(cloud.NameOf(hosts, h.ID), h.Check())
		}
	}
	return all
}

func (c Config) called(hosts []cloud.Host, name string) (found []cloud.Host) {
	shorts := cloud.Shorts(hosts)
	for _, h := range hosts {
		if h.Machine != "" && slices.Contains([]string{cloud.NameOf(hosts, h.ID), h.Machine, shorts[h.ID], c.Machines[h.Machine], fmt.Sprintf("machine %d", h.ID)}, name) {
			found = append(found, h)
		}
	}
	return found
}

func (f *Factory) hostNamed(ctx context.Context, name string) (h cloud.Host, called string, err error) {
	c, err := f.Config(ctx)
	if err != nil {
		return h, "", err
	}
	j, err := f.joined()
	if err != nil {
		return h, "", err
	}
	hosts := []cloud.Host{{This: true, Machine: hostname()}}
	if j != nil && len(j.Hosts) != 0 {
		hosts = j.Hosts
	}
	found := c.called(hosts, name)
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

func (f *Factory) checkOf(id int64) (c *cloud.Check, cannot string) {
	j, err := f.joined()
	if err != nil {
		return nil, err.Error()
	}
	if j == nil {
		return f.keptCheck(), ""
	}
	i := slices.IndexFunc(j.Hosts, func(h cloud.Host) bool { return h.ID == id })
	switch {
	case i < 0:
		return nil, "it is no machine of this factory any more"
	case j.Hosts[i].This:
		return f.keptCheck(), ""
	case j.Hosts[i].Gone || !j.Hosts[i].Serves:
		return nil, "its serve does not run"
	case j.Hosts[i].Cannot() != "":
		return nil, j.Hosts[i].Cannot()
	case j.Hosts[i].Check() == nil:
		return nil, noCheck
	}
	return j.Hosts[i].Check(), ""
}

func (f *Factory) CheckMachine(ctx context.Context, name string) (called string, c cloud.Check, err error) {
	h, called, err := f.hostNamed(ctx, name)
	if err != nil {
		return "", c, err
	}
	if !f.Serving() {
		return called, c, engine.Refusal("no serve runs here, and it is the serve that checks: run satelle serve")
	}
	if _, cannot := f.checkOf(h.ID); cannot != "" {
		return called, c, engine.Refusal(fmt.Sprintf("%s is not checked: %s", called, cannot))
	}
	one := ask{newUUID(), h.ID, time.Now()}
	text, err := json.Marshal(one)
	if err != nil {
		return called, c, err
	}
	file := f.runtime(asksFolder, one.ID+".json")
	if err := errors.Join(os.MkdirAll(f.runtime(asksFolder), 0o700), replaceFile(file, string(text))); err != nil {
		return called, c, err
	}
	defer os.Remove(file)
	for ctx.Err() == nil {
		now, cannot := f.checkOf(h.ID)
		switch {
		case !f.Serving():
			return called, c, errors.New("the serve here ended before the check of " + called)
		case cannot != "":
			return called, c, fmt.Errorf("the check of %s has no result: %s", called, cannot)
		case now != nil && (now.State == cloud.CheckPassed || now.State == cloud.CheckFailed) && slices.Contains(now.Answered, one.ID):
			return called, *now, nil
		case f.keptCheck() == nil && time.Since(one.At) >= silence:
			return called, c, errors.New("the serve here does not know the machine check: run satelle update, or start serve again")
		case time.Since(one.At) >= askLife:
			return called, c, fmt.Errorf("%s did not answer in %s", called, engine.Duration(askLife))
		}
		wait(ctx, every/2)
	}
	return called, c, ctx.Err()
}

func withheld(c *cloud.Check) (why string, is refusing, parts []string) {
	if c == nil {
		return "", perhaps, nil
	}
	if c.State != cloud.CheckFailed {
		return c.Says(), perhaps, nil
	}
	for _, p := range c.Lacks() {
		parts = append(parts, p.Name)
	}
	return c.Says(), wanting, parts
}
