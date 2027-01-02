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
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	looking    = 2 * time.Second
	agentGood  = 6 * time.Hour
	agentBad   = 15 * time.Minute
	agentLate  = time.Minute
	secretGood = 10 * time.Minute
	accessGood = 10 * time.Minute
	secretBad  = time.Minute
	trying     = 2 * time.Minute
)

const (
	theHub    = "the hub"
	setApart  = cloud.KeptApart
	holdsRun  = "limit of memory of a run"
	ofTool    = "tool "
	toRead    = ", to read"
	lacksFile = "lacks.json"
)

func agentOf(name string) string      { return cloud.OfAgent + name }
func secretOf(name string) string     { return cloud.OfSecret + name }
func repositoryOf(name string) string { return "repository " + name }
func remoteOf(name string) string     { return cloud.OfRemote + name }
func readOf(name string) string       { return remoteOf(name) + toRead }

type finding struct {
	at    time.Time
	again time.Time
	until time.Time
	fault string
	none  bool
	tool  bool
	reads bool
	late  time.Time
	slow  string
	said  string
}

func (n finding) lacksSecret(need string) bool {
	return n.fault != "" && strings.HasPrefix(need, cloud.OfSecret)
}

type able struct {
	mu     sync.Mutex
	found  map[string]finding
	items  int
	unread string
	looked bool
	hub    string
	noting sync.Mutex
	kept   string
	said   string
	words  string
	listed string
	stuck  map[string]stuck
	slow   map[string]time.Time

	turn   sync.Mutex
	parts  []string
	agents map[string]Agent
	tools  map[string]Tool
	others []string
	tries  map[string]bool
	spare  map[string]bool
	passed bool
	many   bool
	asking map[string]time.Time
	asked  map[string]time.Time
	asks   []ask
	since  time.Time
	from   time.Time
}

func (a *able) offer(load *cloud.Load) offer {
	a.mu.Lock()
	defer a.mu.Unlock()
	o := offer{Items: a.items, Lacks: map[string]string{}, Load: load}
	if load != nil {
		o.Items = min(a.items, load.Number)
	}
	for _, need := range slices.Sorted(maps.Keys(a.found)) {
		switch found := a.found[need]; {
		case strings.HasPrefix(need, ofShown), found.none && !a.many:
		case found.fault != "":
			o.Lacks[need] = found.fault
			if found.reads {
				o.Has = append(o.Has, need+toRead)
			}
		default:
			o.Has = append(o.Has, need)
			if strings.HasPrefix(need, cloud.OfRemote) && !strings.HasSuffix(need, toRead) {
				o.Has = append(o.Has, need+toRead)
			}
		}
	}
	for need, s := range a.stuck {
		o.Lacks[need] = s.why
	}
	return o
}

func (a *able) may(items int) {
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

func (f *Factory) noteLacks() error {
	f.able.noting.Lock()
	defer f.able.noting.Unlock()
	lacks := f.able.offer(nil).Lacks
	maps.Copy(lacks, f.commandLacksHere())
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
	if err := replaceFile(f.runtime(lacksFile), string(text)); err != nil {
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
	delete(a.asking, need)
	a.looked, a.from = false, time.Now()
}

func (a *able) losesProgram(name string, t Tool, before time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if t.gone(name, a.found[toolOf(name, t.Version)].fault) {
		return
	}
	for _, user := range usersOf(t.program(name), a.agents) {
		need := agentOf(user)
		if was, ok := a.found[need]; ok && was.fault == "" && was.at.Before(before) {
			delete(a.found, need)
			delete(a.asking, need)
			delete(a.slow, user)
			a.looked, a.from = false, time.Now()
		}
	}
}

func (a *able) misses(need string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.found[need].fault != ""
}

func (a *able) cannotReach(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.ContainsFunc([]string{remoteOf(name), readOf(name)}, func(need string) bool {
		found := a.found[need]
		return found.fault != "" && !found.none
	})
}

func (a *able) neverPushes(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	tries, looked := a.tries[name]
	return looked && (!tries || a.found[remoteOf(name)].reads)
}

func (a *able) untried() (names []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for name, tries := range a.tries {
		if !tries {
			names = append(names, name)
		}
	}
	return names
}

func (a *able) reads(names []string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.ContainsFunc(names, func(name string) bool {
		found, ok := a.found[secretOf(name)]
		return ok && (found.fault == "" || found.tool)
	})
}

func (a *able) lacksToolFor(names []string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.ContainsFunc(names, func(name string) bool { return a.found[secretOf(name)].tool })
}

func (a *able) namedByTool(need string) bool {
	for _, t := range a.tools {
		if slices.ContainsFunc(t.Secrets, func(name string) bool { return secretOf(name) == need }) {
			return true
		}
	}
	return false
}

func (a *able) ofTools(needs []string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(needs), func(need string) bool { return !a.namedByTool(need) })
}

func (a *able) forgetTools() {
	a.mu.Lock()
	defer a.mu.Unlock()
	tool := func(need string) bool { return strings.HasPrefix(need, ofTool) || a.namedByTool(need) }
	maps.DeleteFunc(a.found, func(need string, _ finding) bool { return tool(need) })
	maps.DeleteFunc(a.asking, func(need string, _ time.Time) bool { return tool(need) })
	a.looked = false
}

func (a *able) lists(source string, many bool, agents map[string]Agent, tools map[string]Tool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.listed != "" && a.listed != source {
		maps.DeleteFunc(a.found, func(need string, was finding) bool { return !was.lacksSecret(need) })
		for need, was := range a.found {
			was.again = time.Time{}
			a.found[need] = was
		}
		clear(a.asking)
		a.looked, a.from = false, time.Now()
	}
	a.listed, a.many, a.agents, a.tools = source, many, agents, tools
}

func (a *able) rests(idle bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return idle && !a.wanted()
}

func (a *able) asksSince(need string) time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	was, found := a.found[need]
	switch {
	case !was.late.IsZero() && was.late.After(a.since):
		return was.late
	case !was.late.IsZero():
		return a.since
	case found || a.since.After(a.from):
		return time.Now()
	}
	return a.from
}

func (a *able) awaits(name string, since time.Time) {
	if a.slow == nil {
		a.slow = map[string]time.Time{}
	}
	a.slow[name] = since
}

func (a *able) isAwaited(name string, checked time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	at, slow := a.slow[name]
	return slow && checked.Equal(at)
}

func (a *able) askedAt() time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.since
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

func (a *able) learn(need string, good, bad time.Duration, look func() error) {
	began := time.Now()
	a.mu.Lock()
	was, ok := a.found[need]
	asking, asks := a.asking[need]
	if ok && began.Before(was.again) && !was.at.Before(a.since) || asks && !asking.Before(a.since) {
		a.mu.Unlock()
		return
	}
	if a.asking == nil {
		a.asking = map[string]time.Time{}
	}
	a.asking[need] = began
	a.mu.Unlock()
	err := look()
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.asking[need].Equal(began) {
		return
	}
	delete(a.asking, need)
	if errors.Is(err, errCut) {
		return
	}
	ended := time.Now()
	now := finding{at: began, again: ended.Add(good / 2), until: ended.Add(good)}
	var late slowly
	var well saysWell
	switch {
	case errors.As(err, &well):
		now.said = veil(string(well))
	case errors.As(err, &late):
		now.late, now.slow, now.fault = late.at, veil(late.why), was.fault
		now.again, now.until = late.at.Add(agentLate), late.at.Add(agentLate)
	case err != nil:
		now.again, now.until = ended.Add(bad), ended.Add(bad)
		now.fault, now.none = veil(err.Error()), errors.As(err, new(noRemote))
		now.tool, now.reads = lacksOnlyTool(err), errors.As(err, new(takesNoPush))
	}
	a.found[need] = now
}

func lacksOnlyTool(err error) bool {
	var unread unreadSecret
	return errors.As(err, &unread) && unread.tool
}

func (a *able) fails(need string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	delete(a.asking, need)
	a.found[need] = finding{at: now, again: now.Add(secretBad), until: now.Add(secretBad), fault: veil(err.Error()), tool: lacksOnlyTool(err)}
}

func (a *able) recalls(lacks []cloud.Lack) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, l := range lacks {
		if _, known := a.found[l.What]; !known && strings.HasPrefix(l.What, cloud.OfSecret) {
			a.found[l.What] = finding{fault: l.Why}
		}
	}
}

func (a *able) unreadSecrets() (names []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, need := range slices.Sorted(maps.Keys(a.found)) {
		if a.found[need].lacksSecret(need) {
			names = append(names, strings.TrimPrefix(need, cloud.OfSecret))
		}
	}
	return names
}

type learner func(need string, good, bad time.Duration, do func() error)

func (a *able) keepOnly(l *learning, parts []string, began time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	maps.DeleteFunc(a.found, func(need string, was finding) bool {
		return !l.known[need] && !(was.lacksSecret(need) && was.at.After(began))
	})
	a.parts, a.tries, a.spare = parts, l.tries, l.spare
}

func (r Repository) gives(ctx context.Context, remote string) error {
	ctx, cancel := context.WithTimeout(ctx, gitLimit())
	defer cancel()
	if _, err := r.tree().git(ctx, "ls-remote", "--exit-code", remote, "refs/heads/"+r.Branch); err != nil {
		return fmt.Errorf("branch %s of the remote %s cannot be read: %w", r.Branch, remote, err)
	}
	return nil
}

type takesNoPush struct {
	remote string
	reads  bool
	cause  error
}

func (t takesNoPush) Error() string {
	if t.reads {
		return fmt.Sprintf("the remote %s takes no push, and it can be read: only work that pushes is kept away: %v", t.remote, t.cause)
	}
	return fmt.Sprintf("the remote %s takes no push: %v", t.remote, t.cause)
}

func (t takesNoPush) Unwrap() error { return t.cause }

func (r Repository) lets(ctx context.Context, remote string, narrow bool) error {
	if err := r.gives(ctx, remote); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, gitLimit())
	defer cancel()
	if _, err := r.tree().git(ctx, "push", "--quiet", "--dry-run", remote, "refs/heads/"+r.Branch+":refs/heads/satelle/access"); err != nil {
		return takesNoPush{remote, narrow, err}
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

func (f *Factory) notSent(refusals, notes, exceptions int, unread error) string {
	last, ahead := f.store.last()
	j, unjoined := f.joined()
	asides, unrecorded := f.unrecorded()
	stories, unkept := f.keptStories()
	if err := errors.Join(ahead, unjoined, unrecorded, unkept, unread); err != nil {
		return veil("what cannot be read, and so may be missing elsewhere: " + err.Error())
	}
	switch {
	case j != nil && last > j.Sent:
		return fmt.Sprintf("events %d to %d of the ledger", j.Sent+1, last)
	case len(asides) != 0:
		return "events of the ledger that were set aside"
	case len(stories) != 0:
		return "story " + stories[0].ID
	case notes != 0:
		return "that a note was given"
	case refusals != 0:
		return "that an act was refused"
	case exceptions != 0:
		return "what ran under an exception"
	}
	f.able.mu.Lock()
	defer f.able.mu.Unlock()
	for _, need := range slices.Sorted(maps.Keys(f.able.stuck)) {
		if s := f.able.stuck[need]; s.sends {
			return need + ": " + s.why
		}
	}
	return ""
}

func (f *Factory) offer(ctx context.Context) offers.Received { return f.offerWith(ctx, nil) }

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

func (f *Factory) offerWith(ctx context.Context, aside *ofAside) offers.Received {
	counted := f.countedOverrun()
	o := f.ownOffer()
	o.Overrun = counted
	o.Runs, o.Room = f.running(), f.crowd.now()
	still := f.still.says()
	drains, missing, stops, kept := f.drains(), f.missingNow(), f.stops.Load(), f.share.kept()
	refused, unreadRefusals := f.refusals()
	notes, unreadNotes := f.givens()
	exceptions, unreadExceptions := f.offeredExceptions()
	for said, err := range map[string]error{refusalsUnread: unreadRefusals, givensUnread: unreadNotes, "what ran under an exception here is not told: ": unreadExceptions} {
		if err != nil {
			f.tell(said + err.Error())
		}
	}
	unsent := f.notSent(len(refused), len(notes), len(exceptions), errors.Join(unreadRefusals, unreadNotes, unreadExceptions))
	does, short := f.doing(time.Now()), ""
	session, _ := f.sessionHeard()
	if err := f.lacks(ctx); err != nil {
		if o = (offer{Cannot: err.Error(), Runs: o.Runs}); o.Runs != nil {
			o.Runs.Unread = ""
		}
	} else {
		short = f.given(ctx)
	}
	o.Short, o.Type, o.Tags, o.MaxStories, o.CanRun, o.Missing, o.Does = short, f.begun.Type, f.begun.Tags, f.begun.MaxStories, f.begun.CanRun, missing, does
	o.Unbrought, o.Still = f.share.allUnbrought(), still
	o.Sessions = true
	o.Aside, o.Ends, o.Refused, o.Drains, o.Cut = aside, f.ends.Load(), refused, drains, f.cuts()
	o.Unsent, o.Stops, o.Kept, o.Notes, o.Exceptions, o.Pool = unsent, stops, kept, notes, exceptions, f.hiring.offer()
	o.Scripts, o.Heavy, o.Turns, o.Making = f.scripts.list(), f.share.heavy(), f.turnsOffered(), f.makesState()
	heard, _ := f.results()
	for _, name := range slices.Sorted(maps.Keys(heard)) {
		o.Heard = append(o.Heard, heard[name])
	}
	if prime, _ := cloud.PrimeOf(f.role.known()); prime.This {
		o.Turn = f.program.given()
		if due, err := f.Book.Due(); err == nil {
			o.Files = f.filesMissing(ctx, f.overdueWork(due))
		}
	}
	if !session.IsZero() {
		o.Session = &session
	}
	f.able.mu.Lock()
	o.Asks = f.able.asks
	agents := f.able.agents
	f.able.mu.Unlock()
	o.Absent = f.absentOf(agents)
	o.Waits, o.PlacesAt = map[string]string{}, map[string][]string{}
	f.Book.View(func(_ engine.Applied, state engine.State) {
		f.waits.Range(func(id, why any) bool {
			if it := state.Items[id.(string)]; it != nil && !it.Ended {
				o.Waits[it.ID] = veil(why.(obstacle).why)
				if why.(obstacle).full {
					o.Places = append(o.Places, it.ID)
					o.PlacesAt[it.ID] = why.(obstacle).at
				}
				if strings.HasPrefix(why.(obstacle).why, nobody) {
					o.Nowhere = append(o.Nowhere, it.ID)
				}
			}
			return true
		})
	})
	said, _ := offers.Write(o)
	return said
}
