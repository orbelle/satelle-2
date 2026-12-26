package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	looking    = 2 * time.Second
	agentGood  = 6 * time.Hour
	agentBad   = 15 * time.Minute
	secretGood = 10 * time.Minute
	accessGood = 10 * time.Minute
	secretBad  = time.Minute
	trying     = 2 * time.Minute
)

const (
	theHub    = "the hub"
	ofTool    = "tool "
	ofReading = "reading of "
	lacksFile = "lacks.json"
)

func agentOf(name string) string      { return cloud.OfAgent + name }
func secretOf(name string) string     { return cloud.OfSecret + name }
func repositoryOf(name string) string { return "repository " + name }
func remoteOf(name string) string     { return cloud.OfRemote + name }
func readingOf(name string) string    { return ofReading + remoteOf(name) }

type finding struct {
	until time.Time
	fault string
	reads bool
}

type onlyReads string

func (o onlyReads) Error() string { return string(o) }

func readsOnly(err error) bool {
	var o onlyReads
	return errors.As(err, &o)
}

type able struct {
	mu     sync.Mutex
	found  map[string]finding
	items  int
	full   string
	by     string
	unread string
	whole  bool
	denied string
	untold string
	looked bool
	hub    string
	noting sync.Mutex
	kept   string
	listed string
	stuck  map[string]stuck
}

func (a *able) offer(load *cloud.Load) offer {
	a.mu.Lock()
	defer a.mu.Unlock()
	o := offer{Items: a.items, Full: a.full, Pressed: a.by, Lacks: map[string]string{}, Load: load, KeyRefused: a.denied, KeyWaits: a.untold}
	if load != nil {
		o.Items = min(a.items, load.Number)
	}
	for _, need := range slices.Sorted(maps.Keys(a.found)) {
		if fault := a.found[need].fault; fault != "" {
			o.Lacks[need] = fault
		} else {
			o.Has = append(o.Has, need)
		}
		if a.found[need].reads {
			o.Has = append(o.Has, ofReading+need)
		}
	}
	for need, s := range a.stuck {
		o.Lacks[need] = s.why
	}
	return o
}

func (a *able) under(p Pressure) {
	full, by := p.over()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.full, a.by = full, by
}

func (a *able) may(items int, p Pressure) {
	a.under(p)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.items = items
}

func (a *able) heard(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.hub = ""
	if err != nil {
		a.hub = veil(err.Error())
	}
}

func (f *Factory) unchecked() bool {
	f.able.mu.Lock()
	defer f.able.mu.Unlock()
	return (f.role.started || f.remoteID != "") && !f.able.whole
}

func (f *Factory) noteLacks() error {
	f.able.noting.Lock()
	defer f.able.noting.Unlock()
	lacks := f.able.offer(nil).Lacks
	f.able.mu.Lock()
	hub := f.able.hub
	f.able.mu.Unlock()
	if hub != "" {
		lacks[theHub] = hub
	}
	text, err := json.Marshal(lacks)
	if err != nil || string(text) == f.able.kept {
		return err
	}
	part := f.runtime("lacks.part")
	if err := errors.Join(writeFile(part, string(text)), os.Rename(part, f.runtime(lacksFile))); err != nil {
		return err
	}
	f.able.kept = string(text)
	return nil
}

func (f *Factory) lacking() (all []cloud.Lack) {
	var lacks map[string]string
	if data, err := os.ReadFile(f.runtime(lacksFile)); err == nil {
		json.Unmarshal(data, &lacks)
	}
	return cloud.Lacking(lacks)
}

func (a *able) forget(need string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.found, need)
	a.looked = false
}

func (a *able) forgetTools() {
	a.mu.Lock()
	defer a.mu.Unlock()
	maps.DeleteFunc(a.found, func(need string, _ finding) bool { return strings.HasPrefix(need, ofTool) })
	a.looked = false
}

func (a *able) sees(known map[string]bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.looked = true
	for need := range known {
		if _, found := a.found[need]; !found {
			a.looked = false
		}
	}
}

func (a *able) hasLooked() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.looked
}

func (o offer) hasNot(needs []string) (why string, surely bool) {
	for _, need := range needs {
		if why := o.Lacks[need]; why != "" {
			return fmt.Sprintf("it has not got %s: %s", need, why), true
		}
		if !slices.Contains(o.Has, need) {
			return "it has not said that it has " + need, false
		}
	}
	return "", false
}

func (o offer) missing(needs []string) []string {
	return slices.DeleteFunc(slices.Clone(needs), func(need string) bool { return o.Lacks[need] == "" })
}

func (a *able) learn(need string, good, bad time.Duration, look func() error) {
	a.mu.Lock()
	was, ok := a.found[need]
	a.mu.Unlock()
	if ok && time.Now().Before(was.until) {
		return
	}
	now := finding{until: time.Now().Add(good)}
	if err := look(); err != nil {
		reads := readsOnly(err)
		if reads && was.reads {
			bad = good
		}
		now = finding{time.Now().Add(bad), veil(err.Error()), reads}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.found[need] = now
}

type learner func(need string, good, bad time.Duration, do func() error)

func (f *Factory) looks(ctx context.Context) (look learner, known map[string]bool) {
	known = map[string]bool{}
	return func(need string, good, bad time.Duration, do func() error) {
		known[need] = true
		if ctx.Err() == nil {
			f.able.learn(need, good, bad, do)
		}
	}, known
}

func (a *able) keepOnly(known map[string]bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	maps.DeleteFunc(a.found, func(need string, _ finding) bool { return !known[need] })
}

func (f *Factory) learnTools(ctx context.Context, source string, look learner) error {
	if f.able.listed != source {
		f.able.forgetTools()
		f.able.listed = source
	}
	tools, err := f.toolsAt(ctx, source)
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		t := tools[name]
		look(toolOf(name, t.Version), accessGood, again, func() error {
			_, err := f.toolFault(ctx, name, t)
			if err == nil {
				return nil
			}
			if why := f.begun.Tools[name]; why != "" {
				err = fmt.Errorf("%w; when it was started: %s", err, why)
			}
			return fmt.Errorf("%w; %s", err, f.mendsTool(name, t))
		})
	}
	return nil
}

func (f *Factory) learnAlone(ctx context.Context) error {
	source, err := f.source()
	if err != nil {
		return err
	}
	if f.lacksAt(ctx, source) != nil {
		return nil
	}
	look, known := f.looks(ctx)
	if err := f.learnTools(ctx, source, look); err != nil {
		return err
	}
	c, err := f.configAt(ctx, source)
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		look(repositoryOf(name), again, again, func() error { return c.Repositories[name].there(ctx) })
	}
	f.able.keepOnly(known)
	f.able.sees(known)
	return f.noteLacks()
}

func (a *able) reads(need string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.found[need].reads
}

func (a *able) onlyReads(need string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.found[need] = finding{time.Now().Add(accessGood), veil(err.Error()), true}
}

func (f *Factory) learn(ctx context.Context) error {
	source, err := f.source()
	if err != nil {
		return err
	}
	if f.lacksAt(ctx, source) != nil {
		return nil
	}
	unread := f.unreadable(ctx, source)
	f.able.mu.Lock()
	f.able.unread = unread
	f.able.mu.Unlock()
	c, err := f.configAt(ctx, source)
	if err != nil {
		return err
	}
	agents, err := f.agentsAt(ctx, source)
	if err != nil {
		return err
	}
	if err := f.settle(c); err != nil {
		return err
	}
	look, known := f.looks(ctx)
	self := f.self()
	number, _ := f.allows(c)
	f.able.may(number, c.Machine.Pressure)
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		r := c.Repositories[name]
		look(repositoryOf(name), again, again, func() error {
			err := r.there(ctx)
			if why := f.begun.Repositories[name]; err != nil && why != "" {
				return errors.New(why)
			}
			return err
		})
		good, tries := again, f.role.started || f.able.reads(remoteOf(name))
		fetches := tries || f.remoteID != "" && os.Getenv(gitToken) != ""
		if fetches {
			good = accessGood
		}
		look(remoteOf(name), good, again, func() error {
			remote, err := r.remote(ctx)
			if why := f.begun.Repositories[name]; err != nil && why != "" {
				return errors.New(why)
			}
			if err != nil || !fetches {
				return err
			}
			if !tries {
				return r.gives(ctx, remote)
			}
			return r.lets(ctx, remote)
		})
	}
	if err := f.learnTools(ctx, source, look); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(c.Secrets)) {
		if c.onlyRemotes(name) || !self.TakesAny() {
			continue
		}
		look(secretOf(name), secretGood, secretBad, func() error {
			ctx, cancel := context.WithTimeout(ctx, trying)
			defer cancel()
			_, err := f.read(ctx, name, c.Secrets[name])
			return err
		})
	}
	if self.TakesNone() {
		agents = nil
	}
	concealKeys(agents)
	comes := f.comes(f.remoteID)
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		bad := agentBad
		if comes && len(agents[name].given()) != 0 {
			bad = secretBad
		}
		look(agentOf(name), agentGood, bad, func() error {
			ctx, cancel := context.WithTimeout(ctx, trying)
			defer cancel()
			return f.answers(ctx, name, agents[name], c)
		})
	}
	if !self.TakesNone() {
		f.learnTrials(ctx, c, agents, look)
	}
	f.able.keepOnly(known)
	f.able.sees(known)
	if ctx.Err() == nil {
		refused, waits := f.judgeKeys(c, agents)
		f.able.mu.Lock()
		f.able.denied, f.able.untold, f.able.whole = refused, waits, refused == "" && waits == ""
		f.able.mu.Unlock()
	}
	return f.noteLacks()
}

func (r Repository) gives(ctx context.Context, remote string) error {
	ctx, cancel := context.WithTimeout(ctx, trying)
	defer cancel()
	if _, err := r.tree().git(ctx, "ls-remote", "--exit-code", remote, "refs/heads/"+r.Branch); err != nil {
		return fmt.Errorf("branch %s of the remote %s cannot be read: %w", r.Branch, remote, err)
	}
	return nil
}

func (r Repository) lets(ctx context.Context, remote string) error {
	if err := r.gives(ctx, remote); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, trying)
	defer cancel()
	if _, err := r.tree().git(ctx, "push", "--quiet", "--dry-run", remote, "refs/heads/"+r.Branch+":refs/heads/satelle/access"); err != nil {
		return onlyReads(fmt.Sprintf("it only reads: the remote %s takes no push, so it gets gates and commands without writes, and no step of an agent and no command with writes: %v", remote, err))
	}
	return nil
}

func (r Repository) there(ctx context.Context) error {
	if _, err := r.tree().line(ctx, "rev-parse", "--git-dir"); err != nil {
		return err
	}
	if r.tree().commit(ctx, "refs/heads/"+r.preferred()) == "" {
		return fmt.Errorf("it has no branch %s", r.preferred())
	}
	_, err := r.tree().git(ctx, "worktree", "list", "--porcelain")
	return err
}

func (f *Factory) tries(ctx context.Context, a Agent, dir string, c Config) engine.Report {
	s := session{id: newUUID(), dir: dir, config: c, prompt: question}
	defer os.RemoveAll(f.sessionDir(s.id))
	return f.ask(ctx, a, s, nil)
}

func fault(report engine.Report) error {
	why := strings.TrimSpace(string(report.Verdict) + ": " + report.Reason)
	switch {
	case report.Limit != nil:
		return engine.Waits(why)
	case report.Verdict != engine.Passed:
		return errors.New(why)
	}
	return nil
}

func (f *Factory) drains() (items []string) {
	add := func(id string) {
		if !slices.Contains(items, id) {
			items = append(items, id)
		}
	}
	_, may := f.role.may()
	if f.role.draining() || !may && f.role.loops.Load() {
		for _, a := range f.Book.Begun(func(engine.Action) bool { return true }) {
			if f.does(a) {
				add(a.Item)
			}
		}
	}
	if j, err := f.joined(); !may && j != nil && err == nil {
		events, _ := f.store.Read(j.Sent)
		for _, e := range events {
			if engine.EndsWork(e) {
				add(e.Subject)
			}
		}
	}
	files, _ := f.unrecorded()
	for _, a := range files {
		if _, err := f.store.after(a.last); err == nil {
			continue
		}
		for _, o := range a.results {
			if o.Result != nil {
				add(o.Item)
			}
		}
	}
	if !may {
		for _, id := range f.share.takenOver() {
			add(id)
		}
	}
	return items
}

func (f *Factory) offer(ctx context.Context) json.RawMessage { return f.offerWith(ctx, nil) }

func (f *Factory) given(ctx context.Context) string {
	c, err := f.Config(ctx)
	if err != nil {
		return ""
	}
	return c.Machines[f.fullName()]
}

func (f *Factory) fullName() string {
	name, _ := os.Hostname()
	for _, h := range f.role.known() {
		if h.This {
			name = cmp.Or(h.Machine, name)
		}
	}
	return name
}

func (f *Factory) offerWith(ctx context.Context, aside *ofAside) json.RawMessage {
	o := f.ownOffer()
	o.Runs, o.Room = f.running(), f.crowd.now()
	refused, drains, missing := f.refusals(), f.drains(), f.missingNow()
	stops, kept := f.stops.Load(), f.share.kept()
	does, short := f.doing(time.Now()), ""
	session, _ := f.sessionHeard()
	if err := f.lacks(ctx); err != nil {
		if o = (offer{Cannot: err.Error(), Runs: o.Runs}); o.Runs != nil {
			o.Runs.Unread = ""
		}
	} else if short = f.given(ctx); o.Items == 0 && o.Load == nil && o.Full == "" && o.Room == nil && o.Runs == nil && aside == nil && !stops && len(refused)+len(drains)+len(missing)+len(kept)+len(does)+len(o.Lacks) == 0 && short == "" && session.IsZero() {
		return nil
	}
	if f.unchecked() {
		o.Items = 0
	}
	o.Remote, o.Short, o.Missing, o.Does = f.remoteID, short, missing, does
	o.Aside, o.Ends, o.Refused, o.Drains = aside, f.ends.Load(), refused, drains
	o.Stops, o.Kept = stops, kept
	if !session.IsZero() {
		o.Session = &session
	}
	o.Waits = map[string]string{}
	f.Book.View(func(_ engine.Applied, state engine.State) {
		f.waits.Range(func(id, why any) bool {
			if it := state.Items[id.(string)]; it != nil && !it.Ended {
				o.Waits[it.ID] = veil(why.(obstacle).why)
				if why.(obstacle).full {
					o.Places = append(o.Places, it.ID)
				}
				if strings.HasPrefix(why.(obstacle).why, nobody) {
					o.Nowhere = append(o.Nowhere, it.ID)
				}
			}
			return true
		})
	})
	text, err := json.Marshal(o)
	if err != nil {
		return nil
	}
	return text
}
