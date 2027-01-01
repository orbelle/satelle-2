package factory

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
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	Looking    = 2 * time.Second
	AgentGood  = 6 * time.Hour
	AgentBad   = 15 * time.Minute
	AgentLate  = time.Minute
	SecretGood = 10 * time.Minute
	AccessGood = 10 * time.Minute
	SecretBad  = time.Minute
	Trying     = 2 * time.Minute
)

const (
	theHub    = "the hub"
	SetApart  = "agents kept from secrets"
	HoldsRun  = "limit of memory of a run"
	OfTool    = "tool "
	LacksFile = "lacks.json"
)

func AgentOf(name string) string      { return cloud.OfAgent + name }
func SecretOf(name string) string     { return cloud.OfSecret + name }
func RepositoryOf(name string) string { return "repository " + name }
func RemoteOf(name string) string     { return cloud.OfRemote + name }

type Found struct {
	At    time.Time
	Again time.Time
	Until time.Time
	Fault string
	None  bool
	tool  bool
	Late  time.Time
	Slow  string
	Said  string
}

func (n Found) lacksSecret(need string) bool {
	return n.Fault != "" && strings.HasPrefix(need, cloud.OfSecret)
}

type Able struct {
	Mu     sync.Mutex
	Found  map[string]Found
	Items  int
	Unread string
	Looked bool
	hub    string
	Noting sync.Mutex
	kept   string
	Said   string
	Words  string
	Listed string
	Stuck  map[string]Stuck
	Slow   map[string]time.Time

	Turn   sync.Mutex
	Parts  []string
	agents map[string]Agent
	tools  map[string]Tool
	Others []string
	Passed bool
	many   bool
	asking map[string]time.Time
	asked  map[string]time.Time
	Asks   []Ask
	since  time.Time
	From   time.Time
}

func (a *Able) Offer(load *cloud.Load) Offer {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	o := Offer{Items: a.Items, Lacks: map[string]string{}, Load: load}
	if load != nil {
		o.Items = min(a.Items, load.Number)
	}
	for _, need := range slices.Sorted(maps.Keys(a.Found)) {
		switch found := a.Found[need]; {
		case strings.HasPrefix(need, ofShown), found.None && !a.many:
		case found.Fault != "":
			o.Lacks[need] = found.Fault
		default:
			o.Has = append(o.Has, need)
		}
	}
	for need, s := range a.Stuck {
		o.Lacks[need] = s.why
	}
	return o
}

func (a *Able) May(items int) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	a.Items = items
}

func (a *Able) Heard(err error) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	a.hub = ""
	if err != nil {
		a.hub = Veil(err.Error())
	}
}

func (f *Factory) NoteLacks() error {
	f.Able.Noting.Lock()
	defer f.Able.Noting.Unlock()
	lacks := f.Able.Offer(nil).Lacks
	maps.Copy(lacks, f.commandLacksHere())
	f.Able.Mu.Lock()
	hub := f.Able.hub
	f.Able.Mu.Unlock()
	if hub != "" {
		lacks[theHub] = hub
	}
	text, err := json.Marshal(lacks)
	if err != nil || string(text) == f.Able.kept {
		return err
	}
	if err := ReplaceFile(f.Runtime(LacksFile), string(text)); err != nil {
		return err
	}
	f.Able.kept = string(text)
	return nil
}

func (f *Factory) Lacking() (all []cloud.Lack) {
	var lacks map[string]string
	if data, err := os.ReadFile(f.Runtime(LacksFile)); err == nil {
		json.Unmarshal(data, &lacks)
	}
	return cloud.Lacking(lacks)
}

func (a *Able) Forget(need string) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	delete(a.Found, need)
	delete(a.asking, need)
	a.Looked, a.From = false, time.Now()
}

func (a *Able) LosesProgram(name string, t Tool, before time.Time) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	if t.Gone(name, a.Found[ToolOf(name, t.Version)].Fault) {
		return
	}
	for _, user := range UsersOf(t.Program(name), a.agents) {
		need := AgentOf(user)
		if was, ok := a.Found[need]; ok && was.Fault == "" && was.At.Before(before) {
			delete(a.Found, need)
			delete(a.asking, need)
			delete(a.Slow, user)
			a.Looked, a.From = false, time.Now()
		}
	}
}

func (a *Able) Misses(need string) bool {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	return a.Found[need].Fault != ""
}

func (a *Able) CannotReach(name string) bool {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	found := a.Found[RemoteOf(name)]
	return found.Fault != "" && !found.None
}

func (a *Able) reads(names []string) bool {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	return slices.ContainsFunc(names, func(name string) bool {
		found, ok := a.Found[SecretOf(name)]
		return ok && (found.Fault == "" || found.tool)
	})
}

func (a *Able) lacksToolFor(names []string) bool {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	return slices.ContainsFunc(names, func(name string) bool { return a.Found[SecretOf(name)].tool })
}

func (a *Able) namedByTool(need string) bool {
	for _, t := range a.tools {
		if slices.ContainsFunc(t.Secrets, func(name string) bool { return SecretOf(name) == need }) {
			return true
		}
	}
	return false
}

func (a *Able) OfTools(needs []string) []string {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	return slices.DeleteFunc(slices.Clone(needs), func(need string) bool { return !a.namedByTool(need) })
}

func (a *Able) ForgetTools() {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	tool := func(need string) bool { return strings.HasPrefix(need, OfTool) || a.namedByTool(need) }
	maps.DeleteFunc(a.Found, func(need string, _ Found) bool { return tool(need) })
	maps.DeleteFunc(a.asking, func(need string, _ time.Time) bool { return tool(need) })
	a.Looked = false
}

func (a *Able) Lists(source string, many bool, agents map[string]Agent, tools map[string]Tool) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	if a.Listed != "" && a.Listed != source {
		maps.DeleteFunc(a.Found, func(need string, was Found) bool { return !was.lacksSecret(need) })
		for need, was := range a.Found {
			was.Again = time.Time{}
			a.Found[need] = was
		}
		clear(a.asking)
		a.Looked, a.From = false, time.Now()
	}
	a.Listed, a.many, a.agents, a.tools = source, many, agents, tools
}

func (a *Able) Rests(idle bool) bool {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	return idle && !a.wanted()
}

func (a *Able) AsksSince(need string) time.Time {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	was, found := a.Found[need]
	switch {
	case !was.Late.IsZero() && was.Late.After(a.since):
		return was.Late
	case !was.Late.IsZero():
		return a.since
	case found || a.since.After(a.From):
		return time.Now()
	}
	return a.From
}

func (a *Able) Awaits(name string, since time.Time) {
	if a.Slow == nil {
		a.Slow = map[string]time.Time{}
	}
	a.Slow[name] = since
}

func (a *Able) IsAwaited(name string, checked time.Time) bool {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	at, slow := a.Slow[name]
	return slow && checked.Equal(at)
}

func (a *Able) AskedAt() time.Time {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	return a.since
}

func (a *Able) Sees(known map[string]bool) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	a.Looked = true
	for need := range known {
		if _, found := a.Found[need]; !found {
			a.Looked = false
		}
	}
}

func (a *Able) HasLooked() bool {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	return a.Looked
}

func (o Offer) HasNot(needs []string) (why string, surely bool) {
	return query.HasNot(o.Has, o.Lacks, needs)
}

func (o Offer) MissingOf(needs []string) []string {
	return slices.DeleteFunc(slices.Clone(needs), func(need string) bool { return o.Lacks[need] == "" })
}

func (a *Able) Learn(need string, good, bad time.Duration, look func() error) {
	began := time.Now()
	a.Mu.Lock()
	was, ok := a.Found[need]
	asking, asks := a.asking[need]
	if ok && began.Before(was.Again) && !was.At.Before(a.since) || asks && !asking.Before(a.since) {
		a.Mu.Unlock()
		return
	}
	if a.asking == nil {
		a.asking = map[string]time.Time{}
	}
	a.asking[need] = began
	a.Mu.Unlock()
	err := look()
	a.Mu.Lock()
	defer a.Mu.Unlock()
	if !a.asking[need].Equal(began) {
		return
	}
	delete(a.asking, need)
	if errors.Is(err, ErrCut) {
		return
	}
	ended := time.Now()
	now := Found{At: began, Again: ended.Add(good / 2), Until: ended.Add(good)}
	var late Slowly
	var well SaysWell
	switch {
	case errors.As(err, &well):
		now.Said = Veil(string(well))
	case errors.As(err, &late):
		now.Late, now.Slow, now.Fault = late.At, Veil(late.Why), was.Fault
		now.Again, now.Until = late.At.Add(AgentLate), late.At.Add(AgentLate)
	case err != nil:
		now.Again, now.Until = ended.Add(bad), ended.Add(bad)
		now.Fault, now.None = Veil(err.Error()), errors.As(err, new(NoRemote))
		now.tool = lacksOnlyTool(err)
	}
	a.Found[need] = now
}

func lacksOnlyTool(err error) bool {
	var unread UnreadSecret
	return errors.As(err, &unread) && unread.tool
}

func (a *Able) Fails(need string, err error) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	now := time.Now()
	delete(a.asking, need)
	a.Found[need] = Found{At: now, Again: now.Add(SecretBad), Until: now.Add(SecretBad), Fault: Veil(err.Error()), tool: lacksOnlyTool(err)}
}

func (a *Able) Recalls(lacks []cloud.Lack) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	for _, l := range lacks {
		if _, known := a.Found[l.What]; !known && strings.HasPrefix(l.What, cloud.OfSecret) {
			a.Found[l.What] = Found{Fault: l.Why}
		}
	}
}

func (a *Able) UnreadSecrets() (names []string) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	for _, need := range slices.Sorted(maps.Keys(a.Found)) {
		if a.Found[need].lacksSecret(need) {
			names = append(names, strings.TrimPrefix(need, cloud.OfSecret))
		}
	}
	return names
}

type Learner func(need string, good, bad time.Duration, do func() error)

func (a *Able) KeepOnly(known map[string]bool, parts []string, began time.Time) {
	a.Mu.Lock()
	defer a.Mu.Unlock()
	maps.DeleteFunc(a.Found, func(need string, was Found) bool {
		return !known[need] && !(was.lacksSecret(need) && was.At.After(began))
	})
	a.Parts = parts
}

func (r Repository) gives(ctx context.Context, remote string) error {
	ctx, cancel := context.WithTimeout(ctx, Trying)
	defer cancel()
	if _, err := r.Tree().Git(ctx, "ls-remote", "--exit-code", remote, "refs/heads/"+r.Branch); err != nil {
		return fmt.Errorf("branch %s of the remote %s cannot be read: %w", r.Branch, remote, err)
	}
	return nil
}

func (r Repository) Lets(ctx context.Context, remote string) error {
	if err := r.gives(ctx, remote); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, Trying)
	defer cancel()
	if _, err := r.Tree().Git(ctx, "push", "--quiet", "--dry-run", remote, "refs/heads/"+r.Branch+":refs/heads/satelle/access"); err != nil {
		return fmt.Errorf("the remote %s%s%w", remote, takesNoPush, err)
	}
	return nil
}

func (r Repository) There(ctx context.Context) error {
	if _, err := r.Tree().Line(ctx, "rev-parse", "--git-dir"); err != nil {
		return err
	}
	if r.Tree().Commit(ctx, "refs/heads/"+r.Preferred()) == "" {
		return fmt.Errorf("it has no branch %s", r.Preferred())
	}
	_, err := r.Tree().Git(ctx, "worktree", "list", "--porcelain")
	return err
}

func (f *Factory) Tries(ctx context.Context, a Agent, dir string, c Config) engine.Report {
	s := AgentSession{ID: NewUUID(), Dir: dir, Config: c, Prompt: Question}
	defer os.RemoveAll(f.SessionDir(s.ID))
	return f.AskAgent(ctx, a, s, nil)
}

func Fault(report engine.Report) error {
	why := strings.TrimSpace(string(report.Verdict) + ": " + report.Reason)
	switch {
	case report.Limit != nil:
		return engine.Waits(why)
	case report.Verdict != engine.Passed:
		return errors.New(why)
	}
	return nil
}

func (f *Factory) Drains() (items []string) {
	add := func(id string) {
		if !slices.Contains(items, id) {
			items = append(items, id)
		}
	}
	_, may := f.Role.May()
	if f.Role.Draining() || !may && f.Role.Loops.Load() {
		for _, a := range f.Book.Begun(func(engine.Action) bool { return true }) {
			if f.Does(a) {
				add(a.Item)
			}
		}
	}
	if j, err := f.Membership(); !may && j != nil && err == nil {
		events, _ := f.Store.Read(j.Sent)
		for _, e := range events {
			if engine.EndsWork(e) {
				add(e.Subject)
			}
		}
	}
	files, _ := f.Unrecorded()
	for _, a := range files {
		if _, err := f.Store.After(a.Last); err == nil {
			continue
		}
		for _, o := range a.Results {
			if o.Result != nil {
				add(o.Item)
			}
		}
	}
	if !may {
		for _, id := range f.Share.takenOver() {
			add(id)
		}
	}
	return items
}

func (f *Factory) notSent(Refusals, notes, exceptions int, unread error) string {
	last, ahead := f.Store.Last()
	j, unjoined := f.Membership()
	asides, unrecorded := f.Unrecorded()
	stories, unkept := f.KeptStories()
	if err := errors.Join(ahead, unjoined, unrecorded, unkept, unread); err != nil {
		return Veil("what cannot be read, and so may be missing elsewhere: " + err.Error())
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
	case Refusals != 0:
		return "that an act was refused"
	case exceptions != 0:
		return "what ran under an exception"
	}
	f.Able.Mu.Lock()
	defer f.Able.Mu.Unlock()
	for _, need := range slices.Sorted(maps.Keys(f.Able.Stuck)) {
		if s := f.Able.Stuck[need]; s.Sends {
			return need + ": " + s.why
		}
	}
	return ""
}

func (f *Factory) Offer(ctx context.Context) json.RawMessage { return f.OfferWith(ctx, nil) }

func (f *Factory) given(ctx context.Context) string {
	c, err := f.Config(ctx)
	if err != nil {
		return ""
	}
	return c.Machines[f.FullName()]
}

func (f *Factory) FullName() string {
	name, _ := os.Hostname()
	for _, h := range f.Role.Known() {
		if h.This {
			name = cmp.Or(h.Machine, name)
		}
	}
	return name
}

func (f *Factory) OfferWith(ctx context.Context, aside *OfAside) json.RawMessage {
	o := f.OwnOffer()
	o.Runs, o.Room = f.Running(), f.Crowd.now()
	still := f.Still.says()
	drains, missing, stops, kept := f.Drains(), f.missingNow(), f.Stops.Load(), f.Share.kept()
	refused, unreadRefusals := f.Refusals()
	notes, unreadNotes := f.Givens()
	exceptions, unreadExceptions := f.offeredExceptions()
	for said, err := range map[string]error{RefusalsUnread: unreadRefusals, GivensUnread: unreadNotes, "what ran under an exception here is not told: ": unreadExceptions} {
		if err != nil {
			f.Say(said + err.Error())
		}
	}
	unsent := f.notSent(len(refused), len(notes), len(exceptions), errors.Join(unreadRefusals, unreadNotes, unreadExceptions))
	does, short := f.Doing(time.Now()), ""
	session, _ := f.SessionHeard()
	if err := f.Lacks(ctx); err != nil {
		if o = (Offer{Cannot: err.Error(), Runs: o.Runs}); o.Runs != nil {
			o.Runs.Unread = ""
		}
	} else {
		short = f.given(ctx)
	}
	o.Short, o.Type, o.Tags, o.MaxStories, o.CanRun, o.Missing, o.Does = short, f.Begun.Type, f.Begun.Tags, f.Begun.MaxStories, f.Begun.CanRun, missing, does
	o.Unbrought, o.Still = f.Share.allUnbrought(), still
	o.Aside, o.Ends, o.Refused, o.Drains, o.Cut = aside, f.Ends.Load(), refused, drains, f.Cuts()
	o.Unsent, o.Stops, o.Kept, o.Notes, o.Exceptions, o.Pool = unsent, stops, kept, notes, exceptions, f.Hiring.offer()
	o.Scripts, o.Heavy, o.Turns, o.Making = f.Scripts.List(), f.Share.Heavy(), f.turnsOffered(), f.MakesState()
	heard, _ := f.Results()
	for _, name := range slices.Sorted(maps.Keys(heard)) {
		o.Heard = append(o.Heard, heard[name])
	}
	if prime, _ := cloud.PrimeOf(f.Role.Known()); prime.This {
		o.Turn = f.Program.Given()
		if due, err := f.Book.Due(); err == nil {
			o.Files = f.FilesMissing(ctx, f.overdueWork(due))
		}
	}
	if !session.IsZero() {
		o.Session = &session
	}
	f.Able.Mu.Lock()
	o.Asks = f.Able.Asks
	agents := f.Able.agents
	f.Able.Mu.Unlock()
	o.Absent = f.AbsentOf(agents)
	o.Waits, o.PlacesAt = map[string]string{}, map[string][]string{}
	f.Book.View(func(_ engine.Applied, state engine.State) {
		f.Waits.Range(func(id, why any) bool {
			if it := state.Items[id.(string)]; it != nil && !it.Ended {
				o.Waits[it.ID] = Veil(why.(Obstacle).Why)
				if why.(Obstacle).Full {
					o.Places = append(o.Places, it.ID)
					o.PlacesAt[it.ID] = why.(Obstacle).At
				}
				if strings.HasPrefix(why.(Obstacle).Why, Nobody) {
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
