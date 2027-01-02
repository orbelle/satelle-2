package engine

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

type Refusal string

func (r Refusal) Error() string { return string(r) }

type Crowded struct{ Refusal }

func (c Crowded) Unwrap() error { return c.Refusal }

func refuse(format string, args ...any) error { return Refusal(fmt.Sprintf(format, args...)) }

var (
	ErrMoved = errors.New("the ledger has moved on")
	ErrDone  = errors.New("the ledger already holds this act")

	ErrOvertaken = errors.New("another commit was applied since this one was chosen")
)

type Store interface {
	Read(after uint64) ([]ledger.Event, error)
	Append(events []ledger.Event) error
}

type Book struct {
	mu     sync.Mutex
	store  Store
	now    func() time.Time
	host   string
	f      *folder
	shelf  Shelf
	past   func() ([]byte, error)
	later  []ledger.Event
	short  *folder
	lost   func(why error) (done func(), err error)
	heard  map[uint64]Script
	around time.Duration
	met    map[string]firstSeen
}

func Open(store Store, host string, now func() time.Time) (*Book, error) {
	b := &Book{store: store, now: now, host: host, f: newFolder()}
	return b, b.sync()
}

func (b *Book) sync() error {
	if err := b.load(); err != nil {
		return err
	}
	events, err := b.store.Read(b.f.head.Sequence)
	if err != nil {
		return err
	}
	for _, e := range events {
		err := b.f.follow(e)
		if err != nil && b.shelf != nil {
			return b.anew(b.f.unfit(err))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (b *Book) Follow() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sync()
}

func (b *Book) Head() (sequence uint64, hash string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.f.head.Sequence, b.f.head.Hash
}

func (b *Book) Restart() error {
	return b.Replace(func() error { return nil })
}

func (b *Book) Replace(take func() error) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := take(); err != nil {
		return err
	}
	return b.anew(nil)
}

func (b *Book) Note(op, item string, payload any, by Actor) error {
	return b.Act("", op, item, payload, by)
}

func (b *Book) Act(right, op, item string, payload any, by Actor) error {
	return b.record(by, right, func() (entry, error) { return entry{op: op, item: item, payload: payload}, nil })
}

func (b *Book) Did(act string) (did bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	err := b.soundly(func() { _, did = b.f.act(act) })
	return did && err == nil
}

func (f *folder) act(act string) (made, bool) {
	if m, ok := f.acts[act]; ok || act == "" || f.shelf == nil {
		return m, ok
	}
	subject, sequence, found, err := f.shelf.Act(act)
	if err != nil {
		f.fault = err
	}
	return made{subject, sequence}, found && err == nil
}

type entry struct {
	op, item, step string
	payload        any
}

func (b *Book) on(id string, by Actor, right string, build func(view) (entry, error)) error {
	return b.record(by, right, b.opened(id, build))
}

func (b *Book) opened(id string, build func(view) (entry, error)) func() (entry, error) {
	return func() (entry, error) {
		v, err := b.view(id)
		if err != nil {
			return entry{}, err
		}
		return build(v)
	}
}

func (b *Book) work(id string, by Actor, build func() ([]entry, error)) error {
	return b.judged(by, func() (string, error) { return b.f.applied.works(by, b.f.item(id)) }, build)
}

func (b *Book) working(id string, by Actor, build func(view) (entry, error)) error {
	return b.work(id, by, one(b.opened(id, build)))
}

func (b *Book) record(by Actor, right string, build func() (entry, error)) error {
	return b.recordAll(by, right, one(build))
}

func one(build func() (entry, error)) func() ([]entry, error) {
	return func() ([]entry, error) {
		n, err := build()
		return []entry{n}, err
	}
}

func (b *Book) lifts(build func() (entry, error)) func() ([]entry, error) {
	return func() ([]entry, error) {
		n, err := build()
		if err != nil || n.op != OpMoved || b.f.item(n.item).Paused == nil {
			return []entry{n}, err
		}
		moved := n.payload.(Action)
		a := b.deciding().view(b.f.item(n.item)).base("", moved.Reason)
		a.By = moved.By
		return []entry{{OpUnpaused, n.item, n.step, a}, n}, nil
	}
}

func (b *Book) recordAll(by Actor, right string, build func() ([]entry, error)) error {
	return b.judged(by, func() (string, error) { return b.f.applied.role(by, right) }, build)
}

func (b *Book) judged(by Actor, may func() (string, error), build func() ([]entry, error)) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if by.Name == "" || !ledger.ValidKind(by.Kind) {
		return refuse("every record names who made it and of what kind they are")
	}
	for {
		if err := b.sync(); err != nil {
			return err
		}
		events, err := b.judge(by, may, build)
		if b.f.fault != nil {
			if err := b.anew(b.f.fault); err != nil {
				return err
			}
			continue
		}
		if err != nil || len(events) == 0 {
			return err
		}
		err = b.store.Append(events)
		if errors.Is(err, ErrMoved) {
			continue
		}
		if err != nil {
			return err
		}
		for _, e := range events {
			err := b.f.follow(e)
			if err != nil && b.shelf != nil {
				return b.anew(b.f.unfit(err))
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
}

func (b *Book) judge(by Actor, may func() (string, error), build func() ([]entry, error)) ([]ledger.Event, error) {
	if _, done := b.f.act(by.Act); done {
		return nil, ErrDone
	}
	role, err := may()
	if err != nil {
		return nil, err
	}
	if err := b.f.causes(by); err != nil {
		return nil, err
	}
	all, err := build()
	if err != nil || len(all) == 0 {
		return nil, err
	}
	for _, n := range all {
		if err := b.f.applied.mayRecord(by, b.f.state.Items[n.item], n); err != nil {
			return nil, err
		}
	}
	orchestrates, err := b.deciding().orchestrated(by, all)
	if err != nil {
		return nil, err
	}
	takes := b.deciding().taking(by, all)
	events, at := []ledger.Event{b.f.head}, b.now().UTC().Format(time.RFC3339Nano)
	ended := map[uint64]bool{}
	for i, n := range all {
		evidence, err := json.Marshal(n.payload)
		if err == nil && role != "" {
			evidence, err = withField(evidence, "ByRole", role)
		}
		if err == nil && by.SignedIn != "" {
			evidence, err = withField(evidence, "SignedIn", by.SignedIn)
		}
		if err == nil && by.Wish != 0 {
			evidence, err = withField(evidence, "ForMessage", by.Wish)
		}
		if err == nil && len(orchestrates) != 0 {
			evidence, err = withField(evidence, orchestratesField, orchestrates[i])
		}
		if err == nil && len(takes) != 0 && takes[i] != nil {
			evidence, err = withField(evidence, bySessionField, takes[i])
		}
		if tags := b.f.tagsOfEnded(n, ended); err == nil && len(tags) != 0 {
			evidence, err = withField(evidence, "MachineTags", tags)
		}
		if begun := b.begunSince(n); err == nil && len(begun) != 0 {
			evidence, err = withField(evidence, begunField, begun)
		}
		if clock := b.clockOf(n); err == nil && clock != nil && bytes.HasPrefix(evidence, []byte("{")) {
			evidence, err = withField(evidence, clockField, clock)
		}
		if err != nil {
			return nil, err
		}
		events = ledger.Append(events, ledger.Event{At: at, Actor: by.Name, ActorKind: by.Kind,
			Session: by.Act, Host: cmp.Or(by.Place, b.host), Operation: n.op, Subject: n.item, Station: n.step, Evidence: string(evidence)})
	}
	return events[1:], nil
}

func (b *Book) Made(act string) (subject string, sequence uint64, ok bool, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var m made
	err = b.soundly(func() { m, ok = b.f.act(act) })
	return m.subject, m.sequence, ok, err
}

func (b *Book) Due() ([]Action, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.sync(); err != nil {
		return nil, err
	}
	b.meets()
	items, queues := b.deciding().due()
	return append(items, queues...), nil
}

func (b *Book) View(see func(Applied, State)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.load()
	see(b.f.applied, b.f.state)
}

func (b *Book) Left(a Action) (time.Duration, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	it := b.f.state.Items[a.Item]
	if it == nil || a.Kind != KindAgent && a.Kind != KindCold || !it.Waiting[key(a.Gate, a.Part)] {
		return 0, false
	}
	v := deciding(b.f.applied, b.f.state, b.now()).view(it)
	left, _, set := v.patience(a.Gate, a.Part, v.flow.asks(it))
	return max(0, left), set
}

func (b *Book) RunsUntil(a Action, s Script) (until time.Time) {
	b.View(func(_ Applied, state State) {
		it := state.Items[a.Item]
		if it == nil || it.Rests {
			return
		}
		d := b.deciding()
		if !s.Began.IsZero() {
			d.heard = map[uint64]Script{a.seq: s}
		}
		v := d.view(it)
		it = v.it
		open, is := it.Open[key(a.Gate, a.Part)]
		if !is || open.seq != a.seq {
			return
		}
		began := cmp.Or(open.Began, open.Started)
		switch {
		case !open.Tells || open.Asked:
		case !s.Began.IsZero():
			began = s.Began.Add(open.Rest)
		case open.Began.IsZero():
			began = open.Started.Add(cmp.Or(b.around, Around))
		}
		ends := func(limit Duration, since time.Time) {
			if at := since.Add(time.Duration(limit)); limit != 0 && !since.IsZero() && (until.IsZero() || at.Before(until)) {
				until = at
			}
		}
		ends(v.set.Gates[a.Gate].most(open.Asked), began)
		if it.Request == nil && it.Call == nil && it.Paused == nil && len(it.Waiting) == 0 && v.step.Queue == "" {
			if !it.Unbegun {
				began = it.Began
			}
			ends(v.step.stay(), began)
		}
	})
	return until
}

type Standing struct {
	Gate    string
	Verdict Verdict
	Running bool
}

func (b *Book) Standing(id string) []Standing {
	b.mu.Lock()
	defer b.mu.Unlock()
	it := b.f.state.Items[id]
	if it == nil {
		return nil
	}
	v := deciding(b.f.applied, b.f.state, b.now()).view(it)
	var out []Standing
	add := func(groups [][]string, since uint64, fresh bool) {
		for _, name := range slices.Concat(groups...) {
			s := Standing{Gate: name}
			s.Verdict, _, _ = v.gate(name, since, fresh)
			for _, open := range it.Open {
				s.Running = s.Running || open.Gate == name
			}
			if i := slices.IndexFunc(out, func(o Standing) bool { return o.Gate == name }); i >= 0 {
				out[i] = s
				continue
			}
			out = append(out, s)
		}
	}
	add([][]string{v.step.Needs}, it.EnteredBy, false)
	add(v.step.Gates, it.EnteredBy, false)
	if r := it.Request; r != nil {
		add(r.Gates, r.seq, true)
	}
	return out
}

func (b *Book) view(id string) (view, error) {
	b.f.item(id)
	return b.deciding().open(id)
}

func (d decider) open(id string) (view, error) {
	it := d.state.Items[id]
	if it == nil {
		return view{}, refuse("there is no item %s", id)
	}
	v := d.view(it)
	if it.Ended {
		return v, refuse("%s ended at %s", id, it.Step)
	}
	return v, nil
}

func (b *Book) Apply(set *Set, by Actor) (stuck []string, err error) {
	return b.Bring(set, Brought{}, "", by)
}

func (b *Book) Bring(set *Set, how Brought, over string, by Actor) (stuck []string, err error) {
	if _, err := Check(set); err != nil {
		return nil, err
	}
	version := set.Version()
	err = b.recordAll(by, RightManage, func() ([]entry, error) {
		applied := b.f.applied
		if over != "" && over != applied.Current {
			return nil, ErrOvertaken
		}
		if err := b.managed(set); err != nil {
			return nil, err
		}
		cannot, err := b.brings(set, how, by)
		if err != nil {
			return nil, err
		}
		if applied.Current == version {
			return nil, refuse("these workflows are already applied")
		}
		if err := b.widens(set, how); err != nil {
			return nil, err
		}
		how.Cannot = cannot
		stuck = b.deciding().sticks(version, set, by)
		all := []entry{{OpApplied, version, "", appliedEvent{version, set, set.Commit, how}}}
		if ended := applied.Running.endedBy(applied.set(applied.Current), set); len(ended) != 0 {
			all = append(all, entry{op: OpRunningSet, payload: runningEvent{Changes: ended, Reason: fmt.Sprintf("commit %.12s changes %s", set.Source, MachinesFile), Ends: set.Source}})
		}
		return all, nil
	})
	if err != nil {
		return nil, err
	}
	return stuck, nil
}

func (b *Book) MayBring(set *Set, how Brought, by Actor) (err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	unread := b.soundly(func() { err = b.mayBring(set, how, by) })
	return cmp.Or(unread, err)
}

func (b *Book) mayBring(set *Set, how Brought, by Actor) error {
	if err := b.f.applied.May(by, RightManage); err != nil {
		return err
	}
	if b.f.applied.set(b.f.applied.Current).Applies == nil {
		if err := b.managed(set); err != nil {
			return err
		}
	}
	_, err := b.brings(set, how, by)
	return err
}

func (b *Book) BroughtBy(item string) (commit string, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	err = b.soundly(func() {
		commit = ""
		it := b.f.item(item)
		if it == nil || it.Revision.ID == "" {
			return
		}
		for version, how := range b.f.applied.Brought {
			if how.As == "" && how.Item == item && how.Revision == it.Revision.ID {
				b.f.fetch(version)
				commit = b.f.applied.set(version).Source
			}
		}
	})
	return commit, err
}

func (b *Book) managed(set *Set) error {
	needsRole := func(m staff.Member) bool { return !m.Service && m.Role != "" && m.Name != b.f.applied.Maker }
	switch {
	case len(b.f.applied.Members) == 0:
		return nil
	case len(set.Roles) == 0 && slices.ContainsFunc(b.f.applied.Members, needsRole):
		return refuse("this factory has members, and each has a role that the settings describe: these describe none")
	case !b.f.applied.StaffOf(set).Managed():
		return refuse("by these settings no member of the factory has the right %s", RightManage)
	}
	return nil
}

func (b *Book) brings(set *Set, how Brought, by Actor) (cannot string, err error) {
	current := b.f.applied.set(b.f.applied.Current)
	rule := current.Applies
	switch {
	case b.f.applied.Current == "" && set.Applies != nil:
		if how.As != AsFirst {
			return "", refuse("this commit names workflow %s as the one that applies commits of the factory, and nothing is applied yet: the first one is applied in person, with --first REASON", set.Applies.Workflow)
		}
		return "", b.inPerson(set, set.Applies, how, by)
	case how.As == AsFirst && b.f.applied.Current != "":
		return "", refuse("commit %s is applied, so this is not the first one", current.Source)
	case rule == nil && how.As != "":
		return "", refuse("%s, so this needs no exception", NoneApplies)
	case rule == nil:
		return "", nil
	}
	instead := fmt.Sprintf("raise a story that workflow %s takes, and its step applies what it landed", rule.Workflow)
	if how.As == AsRepair {
		if err := b.inPerson(current, rule, how, by); err != nil {
			return "", err
		}
		if how.Item == "" {
			if how.Cannot == "" {
				return "", refuse("workflow %s can run as far as is known, so there is nothing to repair: %s; or name its story that stands still with --story ID", rule.Workflow, instead)
			}
			return how.Cannot, nil
		}
		return b.stands(rule, how.Item)
	}
	if how.Item == "" || by.Kind != ledger.KindSatelle {
		return "", refuse("only a step of a story in workflow %s applies a commit of the factory: %s", rule.Workflow, instead)
	}
	v, err := b.applier(rule, how.Item)
	switch {
	case err != nil:
		return "", refuse("%v: %s", err, instead)
	case v.it.Repository != rule.Repository:
		return "", refuse("%s is for repository %q, and the factory is repository %s: %s", how.Item, v.it.Repository, rule.Repository, instead)
	case v.it.Open[""].Kind != KindCommand:
		return "", refuse("no command of a step of %s is under way, and only that applies a commit of the factory", how.Item)
	case v.it.Revision.ID != how.Revision:
		return "", refuse("%s is at revision %s and not at %s", how.Item, v.it.Revision.ID, how.Revision)
	}
	return "", nil
}

func (b *Book) widens(set *Set, how Brought) error {
	was, now := b.f.applied.set(b.f.applied.Current).Applies, set.Applies
	if was == nil || !was.Manage || how.As != "" || now != nil && now.Manage && now.Orchestrator == was.Orchestrator {
		return nil
	}
	if led := b.f.item(how.Item).Led; led != "" && b.f.applied.staff().May(led, RightManage) {
		return nil
	}
	return refuse("this commit changes who may start a change of the process, and %s was last raised, worded or moved by nobody who has the right %s: somebody who has it words or moves the story first", how.Item, RightManage)
}

func (b *Book) inPerson(set *Set, rule *Applies, how Brought, by Actor) error {
	crew := b.f.applied.madeBy(by.Maker).StaffOf(set)
	who := Actor{Name: by.account(), Roles: crew.RolesOf(by.account())}
	switch {
	case by.Kind != ledger.KindPerson || !crew.Named(who.Name) || !slices.ContainsFunc(rule.By, who.is):
		return refuse("only %s applies a commit without a story, in person, and %s is not that person", strings.Join(rule.By, " or "), by.Name)
	case how.Reason == "":
		return refuse("a commit that is applied without a story needs a reason")
	}
	return nil
}

func (b *Book) applier(rule *Applies, id string) (view, error) {
	v, err := b.view(id)
	switch {
	case err != nil:
		return v, err
	case v.it.Trial != nil:
		return v, refuse("%s is a trial, and a trial puts nothing in force", id)
	case v.it.IsTask():
		return v, refuse("%s is a task, and only a story applies a commit of the factory", id)
	case v.it.Workflow != rule.Workflow:
		return v, refuse("%s is in workflow %s, and only workflow %s applies commits of the factory", id, v.it.Workflow, rule.Workflow)
	}
	return v, nil
}

func (b *Book) stands(rule *Applies, id string) (string, error) {
	v, err := b.applier(rule, id)
	if err != nil {
		return "", err
	}
	it := v.it
	if len(it.Open) != 0 || it.Request != nil || it.Paused == nil && !v.step.Park && !it.Stayed {
		return "", refuse("%s does not stand still at %s, so workflow %s can run: the story applies it, or it is put on hold first", id, it.Step, rule.Workflow)
	}
	awaits, _ := v.awaits()
	return strings.TrimSuffix(fmt.Sprintf("%s is at %s and %s: %s", id, it.Step, awaits, it.Stay), ": "), nil
}

func (b *Book) Create(id string, c Created, by Actor) error {
	return b.record(by, RightAsk, func() (entry, error) { return b.raise(id, c, by, by.For, 0) })
}

func (b *Book) raise(id string, c Created, by Actor, person string, ahead int) (entry, error) {
	set := b.f.applied.set(b.f.applied.Current)
	n := Created{Workflow: cmp.Or(c.Workflow, set.Choose(c.Category, c.Tags, c.Repository)), Version: b.f.applied.Current,
		Category: c.Category, Tags: c.Tags, Revision: c.Revision, Reason: c.Reason,
		Title: c.Title, Text: c.Text, Repository: c.Repository, Origin: c.Origin, From: c.From, For: person, Alert: c.Alert, Code: c.Code, Process: c.Process, Takes: c.Takes, Attachments: c.Attachments}
	n.Revision = b.f.applied.kept(n.Revision, n.Repository, n.Version, n.Workflow)
	flow, ok := set.Workflows[n.Workflow]
	if !ok {
		return entry{}, refuse("%s has no workflow: %q is not an applied one", id, n.Workflow)
	}
	if err := b.f.applied.mayStart(by, n.Workflow); err != nil {
		return entry{}, err
	}
	if flow.Place() == flow.Start && !n.Process {
		note, err := deciding(b.f.applied, b.f.state, b.now()).room("no new story is taken", c.Category, c.Tags, ahead)
		if err != nil {
			return entry{}, err
		}
		n.Reason = noted(c.Reason, note)
	}
	return b.create(id, flow.Start, n)
}

func (b *Book) create(id, step string, c Created) (entry, error) {
	if id == "" || b.f.state.Items[id] != nil {
		return entry{}, refuse("a new item needs an ID of its own, and %q is not one", id)
	}
	return entry{OpCreated, id, step, c}, nil
}

func (b *Book) Describe(id, category string, tags []string, by Actor) error {
	return b.on(id, by, RightChange, func(v view) (entry, error) {
		return entry{OpDescribed, id, v.it.Step, Created{Category: category, Tags: tags}}, nil
	})
}

func isTag(tag string) bool { return tag != "" && !strings.ContainsFunc(tag, unicode.IsSpace) }

func (b *Book) Tag(ids, add, remove []string, reason string, by Actor) (changed []string, err error) {
	err = b.recordAll(by, RightChange, func() (entries []entry, err error) {
		changed = nil
		if !by.is(Orchestrator) {
			return nil, refuse("the tags of a story are changed by a person of the factory or the orchestrator, and %s is neither", by.Name)
		}
		for _, tag := range add {
			if !isTag(tag) {
				return nil, refuse("%q is no tag to add: a tag is one word", tag)
			}
			if slices.Contains(remove, tag) {
				return nil, refuse("tag %s is both added and removed", tag)
			}
		}
		for i, id := range ids {
			it := b.f.state.Items[id]
			switch {
			case it == nil:
				return nil, refuse("there is no item %s", id)
			case slices.Contains(ids[:i], id):
				return nil, refuse("%s is named twice", id)
			}
			for _, tag := range slices.Concat(add, remove) {
				names, brings := b.f.applied.fixes(it, tag), b.f.applied.brings(it, tag)
				switch {
				case names != "" || brings != "" && it.Ended:
					return nil, refuse("tag %s of %s is not changed this way, because %s names it: satelle story revise changes it while the story is open", tag, id, cmp.Or(names, brings))
				case brings != "" && slices.Contains(remove, tag):
					return nil, refuse("tag %s of %s is not taken away this way, because %s names it: only a person of the factory takes it away, with satelle story revise, while the story is open", tag, id, brings)
				case brings != "" && blank(reason):
					return nil, refuse("tag %s of %s needs a reason, because %s names it", tag, id, brings)
				}
			}
			if v := it.retag(add, remove); v.Reason != "" {
				if !blank(reason) {
					v.Reason += ": " + reason
				}
				changed = append(changed, id)
				entries = append(entries, entry{OpTagged, id, it.Step, v})
			}
		}
		return entries, nil
	})
	return changed, err
}

func (it *Item) retag(add, remove []string) (v tagged) {
	for _, tag := range add {
		if !slices.Contains(it.Tags, tag) {
			v.Added = include(v.Added, tag)
		}
	}
	for _, tag := range remove {
		if slices.Contains(it.Tags, tag) {
			v.Removed = include(v.Removed, tag)
		}
	}
	var said []string
	if len(v.Added) != 0 {
		said = append(said, "added "+strings.Join(v.Added, ", "))
	}
	if len(v.Removed) != 0 {
		said = append(said, "removed "+strings.Join(v.Removed, ", "))
	}
	v.Reason = strings.Join(said, "; ")
	return v
}

func (v view) tags(r *Result, open Attempt) (added []entry) {
	it, may := v.it, v.applied.MayTag(open.Action)
	of := "step " + open.Step
	if r.Gate != "" {
		of = "gate " + r.Gate
	}
	var had []string
	for _, t := range r.Tags {
		why := ""
		if names := v.applied.fixes(it, t.Tag); !slices.Contains(may, t.Tag) {
			why = of + " does not list it in adds_tags"
		} else if names != "" {
			why = names + " names it"
		} else if blank(t.Reason) {
			why = "it has no reason"
		}
		if why != "" {
			r.Reason = strings.TrimPrefix(fmt.Sprintf("%s; tag %q is not added: %s", r.Reason, t.Tag, why), "; ")
			continue
		}
		if slices.Contains(it.Tags, t.Tag) || slices.Contains(had, t.Tag) {
			continue
		}
		had = append(had, t.Tag)
		added = append(added, entry{OpTagged, it.ID, it.Step, tagged{Added: []string{t.Tag}, Gate: r.Gate, Agent: open.Agent, Reason: "added " + t.Tag + ": " + t.Reason}})
	}
	r.Tags = nil
	return added
}

func (v view) keeps(tags []string, by Actor) error {
	if by.Kind == ledger.KindPerson && by.is(Orchestrator) {
		return nil
	}
	for _, tag := range v.it.Tags {
		if names := v.applied.brings(v.it, tag); names != "" && !slices.Contains(tags, tag) {
			return refuse("tag %s of %s is taken away only by a person of the factory, because %s names it", tag, v.it.ID, names)
		}
	}
	return nil
}

func (v view) rewordable() error {
	it, id := v.it, v.it.ID
	if err := v.excepted(); err != nil {
		return err
	}
	for _, open := range it.Open {
		what := "the work of step " + it.Step
		if open.Gate != "" {
			what = WorkOf(open.Gate)
		}
		return refuse("%s cannot be revised while %s is under way", id, what)
	}
	if it.Request != nil && !v.queues() {
		return refuse("%s cannot be revised while its move to %s is being judged", id, it.Request.To)
	}
	if it.Task != "" {
		return refuse("%s cannot be revised while %s carries it", id, it.Task)
	}
	return nil
}

func (b *Book) Reword(id string, c Created, by Actor) error {
	return b.working(id, by, func(v view) (entry, error) { return v.reword(c, by) })
}

func (b *Book) RewordSince(id string, said uint64, c Created, by Actor) error {
	return b.working(id, by, func(v view) (entry, error) {
		if v.it.Said() != said {
			return entry{}, refuse("%s was changed since this was asked", id)
		}
		return v.reword(c, by)
	})
}

func (v view) reword(c Created, by Actor) (entry, error) {
	it := v.it
	if err := v.rewordable(); err != nil {
		return entry{}, err
	}
	if err := v.keeps(c.Tags, by); err != nil {
		return entry{}, err
	}
	if c.Repository != it.Repository && (!it.IsTask() || c.Repository != "") {
		return v.rehome(c)
	}
	if to := v.set.Choose(c.Category, c.Tags, it.Repository); to != it.Workflow && to != v.set.Choose(it.Category, it.Tags, it.Repository) {
		return entry{}, refuse("%s is on workflow %q and cannot be moved to workflow %q", it.ID, it.Workflow, to)
	}
	n := Created{Title: c.Title, Text: c.Text, Category: c.Category, Tags: c.Tags, Withdrawn: it.Request != nil, Origin: c.Origin}
	if !v.letIn() {
		return entry{OpReworded, it.ID, it.Step, n}, nil
	}
	n.Workflow, n.Version, n.Repository, n.Reason = it.Workflow, it.Version, it.Repository, "changed since it was let in"
	return entry{OpReworded, it.ID, v.flow.Start, n}, nil
}

func (v view) rehome(c Created) (entry, error) {
	it := v.it
	if c.Repository == "" || it.IsTask() || v.left() {
		return entry{}, refuse("%s is for repository %q and cannot be moved to repository %q: only a story that has not left step %s is given another", it.ID, it.Repository, c.Repository, v.flow.Place())
	}
	set := v.set
	to := set.Choose(c.Category, c.Tags, c.Repository)
	flow, ok := set.Workflows[to]
	if !ok {
		return entry{}, refuse("%s has no workflow in repository %q: %q is not one of its version", it.ID, c.Repository, to)
	}
	if it.Trial != nil {
		if err := set.fits(flow, it.Trial.Ends, it.Trial.Secrets); err != nil {
			return entry{}, err
		}
	}
	note, err := v.joins(flow, flow.Start, c.Category, c.Tags)
	if err != nil {
		return entry{}, err
	}
	return entry{OpReworded, it.ID, flow.Start, Created{Title: c.Title, Text: c.Text, Category: c.Category, Tags: c.Tags, Reason: note,
		Repository: c.Repository, Workflow: to, Version: it.Version, Origin: c.Origin}}, nil
}

func (b *Book) Revise(id string, r Revision, by Actor) error {
	return b.revise(id, r, by, func(*Item) bool { return true })
}

func (b *Book) revise(id string, r Revision, by Actor, unmoved func(*Item) bool) error {
	return b.on(id, by, RightChange, func(v view) (entry, error) {
		if _, working := v.it.Open[""]; working {
			return entry{}, refuse("%s is being worked on, so its revision is not settled", id)
		}
		if !unmoved(v.it) {
			return entry{}, refuse("%s was worked on since revision %s was read", id, r.ID)
		}
		r = v.applied.keptOf(v.it, r)
		if v.it.Revision.equal(r) {
			return entry{}, refuse("%s is already at revision %s", id, r.ID)
		}
		return entry{OpRevised, id, v.it.Step, r}, nil
	})
}

func (b *Book) Do(a Action, by Actor, worker string) error {
	return b.begin(a, by, worker, Author{})
}

func (b *Book) Start(a Action, by Actor) error {
	return b.record(by, RightChange, func() (entry, error) { return b.start(a, by, a.Kind != KindOffer) })
}

func (b *Book) begin(a Action, by Actor, worker string, author Author) error {
	return b.begins(a, by, worker, author, false)
}

func (b *Book) begins(a Action, by Actor, worker string, author Author, done bool) error {
	return b.recordAll(by, RightChange, func() ([]entry, error) {
		if a.Kind != KindOffer && by.Kind != ledger.KindSatelle {
			return nil, refuse("only Satelle carries out what is due, and %s is not Satelle", by.Name)
		}
		if a.Kind == KindTask || a.Kind == KindOffer {
			return one(func() (entry, error) { return b.start(a, by, false) })()
		}
		v, err := b.view(a.Item)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(v.item(v.it), func(due Action) bool { return reflect.DeepEqual(due, a) }) {
			return nil, refuse("%s for %s is no longer due: it has moved on since", a.Kind, a.Item)
		}
		op := map[Kind]string{KindMove: OpMoved, KindSkip: OpSkipped, KindStand: OpStood, KindStay: OpStayed, KindDecline: OpDeclined, KindGoOn: OpUnpaused, KindEnd: OpEnded, KindAdopt: OpAdopted}[a.Kind]
		n := a
		n.Revision.Paths = nil
		switch {
		case a.Kind == KindExpire:
			r := a.Answer(Cannot, a.Reason)
			r.Overrun = a.Overrun
			return []entry{{OpFinished, a.Item, a.Step, r}}, nil
		case a.begins():
			if a.Kind != KindPerson && !done && b.f.state.Pool.Stops(worker) {
				return nil, refuse("the work of %s at %s is not started: %s is being %s", a.Item, a.Step, b.f.state.Pool.Machine, b.f.state.Pool.undergoes())
			}
			op = OpStarted
			n.Passes = v.passesOver(a)
			n.Session = author.Session
			n.Family = author.Family
			n.Agent = cmp.Or(author.Agent, a.Agent)
			n.Model = author.Model
			n.Effort = author.Effort
			n.Code = author.Code
			n.For = author.For
			n.Reason = cmp.Or(author.Reason, a.Reason)
			if a.Kind != KindPerson {
				n.Worker, n.Machine, n.MachineTags, n.Overdue = worker, author.Machine, author.MachineTags, author.Overdue
				n.Tells = author.Tells
			} else {
				unlike := ""
				if a.Last != nil {
					unlike = strings.TrimSpace(a.Last.String() + "\n" + author.Shows)
				}
				if n.Question = v.question(a.Gate, unlike); n.Question != nil {
					n.First = v.set.Gates[a.Gate].Orchestrator || b.f.applied.set(b.f.applied.Current).Actions.OrchestratorFirst()
				} else {
					n.Unlike = unlike
				}
			}
		case op == "":
			return nil, refuse("there is nothing to record for %s", a.Kind)
		}
		return b.lifts(func() (entry, error) { return entry{op, a.Item, a.Step, n}, nil })()
	})
}

func (b *Book) start(a Action, by Actor, demand bool) (entry, error) {
	id := a.Item
	a.Item = ""
	if err := b.f.applied.starts(a, by, demand); err != nil {
		return entry{}, err
	}
	if a.Kind == KindWait {
		return entry{}, refuse("queue %s cannot be started now: %s", a.Queue, a.Reason)
	}
	_, due := deciding(b.f.applied, b.f.state, b.now()).due()
	if !slices.ContainsFunc(due, func(d Action) bool { return reflect.DeepEqual(d, a) }) {
		return entry{}, refuse("queue %s has changed since this task was due", a.Queue)
	}
	if demand {
		a.Reason += fmt.Sprintf(", and %s started it on demand", by.Name)
	}
	return b.create(id, a.Step, Created{Workflow: a.Workflow, Version: a.Version, Queue: a.Queue, Carries: a.Carries, Reason: a.Reason})
}

func (b *Book) Finish(r Result, by Actor) error {
	if err := attachable(r.Attachments); err != nil {
		return err
	}
	return b.work(r.Item, by, func() ([]entry, error) {
		if err := b.f.item(r.Item).late(r); err != nil {
			return nil, err
		}
		v, err := b.view(r.Item)
		if err != nil {
			return nil, err
		}
		n, raised, err := b.finish(v, r, by)
		return append([]entry{n}, raised...), err
	})
}

func (b *Book) finish(v view, r Result, by Actor) (n entry, raised []entry, err error) {
	it, what := v.it, "the step's work"
	if r.After != nil {
		after := v.applied.keptOf(it, *r.After)
		r.After = &after
	}
	if r.Gate != "" {
		what = WorkOf(r.Gate)
	}
	open, ok := it.Open[key(r.Gate, r.Part)]
	switch {
	case r.Visit != it.Visit:
		return entry{}, nil, refuse("the result is for an earlier stay at a step, and %s is now at %s", it.ID, it.Step)
	case r.Revision != it.Revision.ID:
		return entry{}, nil, refuse("the result is for revision %s, and %s is now at %s", r.Revision, it.ID, it.Revision.ID)
	case !ok:
		return entry{}, nil, refuse("%s of %s is not under way", what, it.ID)
	case r.Attempt != open.Attempt:
		return entry{}, nil, refuse("attempt %d at %s was superseded by attempt %d", r.Attempt, what, open.Attempt)
	case r.Call == nil && r.Verdict != Passed && r.Verdict != Failed && r.Verdict != Cannot:
		return entry{}, nil, refuse("%q is not a result", r.Verdict)
	}
	if open.Kind == KindPerson {
		switch lets := v.set.Gates[r.Gate].lets(open, by); {
		case !lets && !open.asks(by):
			return entry{}, nil, refuse("%s is for the person %s to answer, and %s is not", what, open.Person, by.Name)
		case lets && blank(r.Reason):
			return entry{}, nil, refuse("%s is not answered: the orchestrator answers with its reason", what)
		case lets:
			r.ByRole = Orchestrator
		}
	} else if by.Kind != ledger.KindSatelle {
		return entry{}, nil, refuse("%s cannot report the result of %s, which Satelle runs", by.Name, what)
	}
	if err := r.ruled(open.Criteria, it.Worded, what); err != nil {
		return entry{}, nil, err
	}
	if g := v.set.Gates[r.Gate]; open.Kind == KindCold && r.Verdict != Cannot {
		switch {
		case r.Session == "":
			return entry{}, nil, refuse("%s was judged by a session that is not named", what)
		case slices.Contains(it.Sessions, r.Session):
			return entry{}, nil, refuse("%s was judged by session %s, which took part in the work", what, r.Session)
		case g.OtherFamily && (r.Family == "" || slices.Contains(it.Families, r.Family)):
			return entry{}, nil, refuse("%s asks for another model family than %s", what, strings.Join(it.Families, ", "))
		}
	}
	if r.Wording != nil && !it.IsTask() {
		return entry{}, nil, refuse("%s cannot be given a title by its script: only a task can", it.ID)
	}
	if r.Call != nil {
		call, err := open.calls(r)
		if err != nil {
			return entry{}, nil, err
		}
		r.Call, r.Back, r.Along, r.Branch, r.Stories, r.Verdict = call, nil, nil, nil, nil, ""
		if err := v.mayAsk(*call); err == nil {
			r.First = b.f.applied.set(b.f.applied.Current).Actions.OrchestratorFirst()
			added := v.tags(&r, open)
			return entry{OpAsked, it.ID, it.Step, r}, added, nil
		} else {
			r.Call, r.Verdict, r.Reason = nil, Failed, err.Error()
		}
	}
	if r.Verdict != Passed && r.Stories != nil {
		r.Stories = nil
		r.Reason = strings.TrimPrefix(r.Reason+"; the stories that it gave are ignored, because it did not pass", "; ")
	}
	if r.Stories != nil {
		if raised, err = b.raises(v, r, by); err != nil {
			r.Stories, r.Verdict, r.Reason = nil, Failed, err.Error()
		}
	}
	if r.Verdict != Passed {
		r.Wording = nil
	}
	if open.Look != nil && r.Verdict != Cannot {
		if err := v.answered(open.Look, r.Report); err != nil {
			return entry{}, nil, refuse("%s answered %q, and that does not count: %v; its reason was: %s", what, r.Answer, err, r.Reason)
		}
	}
	if open.Backlog != nil && r.Verdict != Cannot && !slices.Contains(roomWords[r.Verdict], r.Answer) {
		return entry{}, nil, refuse("%s %s with the answer %q, and that does not count; its reason was: %s", what, r.Verdict, r.Answer, r.Reason)
	}
	if r.Verdict == Passed && r.Answer != "" && len(open.Words) != 0 && !slices.Contains(open.Words, r.Answer) {
		return entry{}, nil, refuse("%s passed with the answer %q, and that does not count: the answers are %s; its reason was: %s", what, r.Answer, strings.Join(open.Words, " and "), r.Reason)
	}
	if r.Verdict != Passed && len(r.Back) != 0 {
		r.Back = nil
		r.Reason = strings.TrimPrefix(r.Reason+"; what it sent back is ignored, because it did not pass", "; ")
	}
	if r.Verdict != Passed && len(r.Along) != 0 {
		r.Along = nil
		r.Reason = strings.TrimPrefix(r.Reason+"; what it named to take along is ignored, because it did not pass", "; ")
	}
	for _, back := range r.Back {
		if r.Gate != "" || !slices.ContainsFunc(it.Carries, func(c Carried) bool { return c.Item == back.Item }) {
			return entry{}, nil, refuse("%s cannot send back %s, which it does not carry", it.ID, back.Item)
		}
	}
	r.Along = slices.Clone(r.Along)
	for i, a := range r.Along {
		r.Along[i].Refused = v.staysBehind(r, i, a.Item)
	}
	if r.Verdict != Cannot || r.Gate != "" {
		r.Missed = ""
	}
	r.Again = open.Kind == KindCold && r.Verdict == Cannot && r.Unread && !slices.Contains(it.Unread, r.spot())
	it.triesOnceMore(&r, open)
	added := v.tags(&r, open)
	return entry{OpFinished, it.ID, it.Step, r}, append(added, raised...), nil
}

func (it *Item) triesOnceMore(r *Result, open Attempt) {
	r.Overran = r.Overran && open.Kind == KindCommand && open.NoPlace
	r.Unstarted = r.Unstarted && (open.Kind == KindAgent || open.Kind == KindCold)
	first := it.spoiledAt(key(r.Gate, r.Part))
	fresh := first == nil || first.Overran != r.Overran || first.Unstarted != r.Unstarted
	if r.Verdict == Passed || fresh && r.Verdict != Cannot {
		r.Overran, r.Unstarted = false, false
	}
	if !r.spoiled() {
		return
	}
	r.Again = fresh
	switch {
	case r.Again:
		if it.Revision.ID != "" {
			r.After = nil
		}
	case r.Overran:
		r.Reason = fmt.Sprintf("it was tried twice: first %s; then %s", first.Reason, r.Reason)
	default:
		r.Reason = fmt.Sprintf("the program did not start, and it was tried twice: on %s %s; on %s %s", first.where(), first.Reason, open.Where(), r.Reason)
	}
}

func (v view) staysBehind(r Result, line int, id string) string {
	task, it := v.it, v.state.Items[id]
	switch {
	case r.Gate != "" || !task.IsTask():
		return "only a step of a task takes items along"
	case slices.ContainsFunc(r.Along[:line], func(a Along) bool { return a.Item == id }):
		return "it is named earlier in the file"
	case it == nil:
		return "there is no such item"
	case it.Task != "":
		return "it is carried by " + it.Task
	case waitsIn(v.item(it)) == "":
		return "it waits in no queue, and is at " + it.Step
	case it.Repository != task.Repository:
		return fmt.Sprintf("it is of repository %q, and %s is of %q", it.Repository, task.ID, task.Repository)
	case it.branch() != task.branch():
		return fmt.Sprintf("it is of %s, and %s is of %s", it.branch(), task.ID, task.branch())
	}
	return ""
}

func (it *Item) branch() string {
	if it.Branch == nil {
		return "the default branch"
	}
	return "branch " + it.Branch.Name
}

func (b *Book) limited(r Result, by Actor) error {
	return b.record(by, "", func() (entry, error) {
		it := b.f.state.Items[r.Item]
		if it == nil {
			return entry{}, refuse("there is no item %s", r.Item)
		}
		if r.After != nil {
			after := b.f.applied.keptOf(it, *r.After)
			r.After = &after
		}
		return entry{OpLimited, it.ID, it.Step, r}, nil
	})
}

func (b *Book) await(a Action, reason string, by Actor) error {
	return b.on(a.Item, by, "", func(v view) (entry, error) {
		if !slices.ContainsFunc(v.item(v.it), func(due Action) bool { return reflect.DeepEqual(due, a) }) {
			return entry{}, refuse("%s for %s is no longer due: it has moved on since", a.Kind, a.Item)
		}
		return entry{OpWaited, a.Item, a.Step, Action{Kind: a.Kind, Gate: a.Gate, Part: a.Part, Agent: a.Agent, Reason: reason}}, nil
	})
}

func (b *Book) resume(id string, by Actor) error {
	return b.on(id, by, "", func(v view) (entry, error) {
		if len(v.it.Waiting) == 0 {
			return entry{}, refuse("%s waits for no agent", id)
		}
		return entry{OpResumed, id, v.it.Step, Action{Reason: "no agent that it needs is at its limit"}}, nil
	})
}

func (b *Book) Away(from time.Time, by Actor) error {
	var ids []string
	b.View(func(applied Applied, state State) {
		for _, id := range state.Live {
			if deciding(applied, state, b.now()).view(state.Items[id]).timed() {
				ids = append(ids, id)
			}
		}
	})
	for _, id := range ids {
		err := b.on(id, by, "", func(v view) (entry, error) {
			return entry{OpResumed, id, v.it.Step, Action{From: &from, Reason: "no machine was prime, and that time counts against no limit"}}, nil
		})
		if err != nil && !errors.As(err, new(Refusal)) {
			return err
		}
	}
	return nil
}

func (b *Book) Move(id, to, step, reason string, by Actor) error {
	return b.unsticks(id, by, b.leaves(id, func(v view) (entry, error) { return v.admit(v.leave(to, step, reason, by)) }))
}

func (b *Book) leaving(id string, by Actor, build func(view) (entry, error)) error {
	return b.work(id, by, one(b.leaves(id, build)))
}

func (b *Book) leaves(id string, build func(view) (entry, error)) func() (entry, error) {
	return func() (entry, error) {
		v, err := b.view(id)
		if err != nil && (v.it == nil || !slices.ContainsFunc(v.flow.Routes, func(r Route) bool { return v.flow.covers(r, v.it.Step) })) {
			return entry{}, err
		}
		return build(v)
	}
}

func (b *Book) MoveSince(id string, entered uint64, to, step, reason string, by Actor) error {
	return b.unsticks(id, by, b.leaves(id, func(v view) (entry, error) {
		if v.it.EnteredBy != entered {
			return entry{}, v.it.Left()
		}
		return v.admit(v.leave(to, step, reason, by))
	}))
}

func (it *Item) Left() error {
	return refuse("this was asked at an earlier step, and %s is now at %s", it.ID, it.Step)
}

func (v view) take(to, step, reason string, by Actor) (entry, error) {
	it, id := v.it, v.it.ID
	if it.Paused != nil {
		err := v.excepted()
		if !v.flow.Steps[to].End {
			err = v.resting()
		}
		if err != nil {
			return entry{}, err
		}
	}
	if it.Ended && it.Run != nil {
		return entry{}, refuse("%s is a run of schedule %s that ended, and goes no further", id, it.Run.Schedule)
	}
	if it.Ended && !v.step.End {
		return entry{}, refuse("%s is a trial that ended at %s, and goes no further", id, it.Step)
	}
	if it.Request != nil && !v.rests() && (it.Request.To == to || !v.queues()) {
		return entry{}, refuse("a move of %s to %s is already being judged", id, it.Request.To)
	}
	denied := refuse("the workflow has no route for %s from %s to %s", id, it.Step, to)
	for _, r := range v.flow.Routes {
		if !v.flow.covers(r, it.Step) || r.To != to && !(r.To == Prior && to == it.Prior) {
			continue
		}
		if rule := v.unmet(r.When); rule != "" {
			denied = refuse("the route from %s to %s is only %s", it.Step, to, rule)
			continue
		}
		role := by.Name
		if len(r.By) != 0 {
			i := slices.IndexFunc(r.By, by.is)
			if i < 0 {
				denied = refuse("the route from %s to %s is for %s, and %s is not one", it.Step, to, strings.Join(r.By, " or "), by.Name)
				continue
			}
			role = r.By[i]
		}
		to, onto, err := v.target(r.To, step)
		if err != nil {
			return entry{}, err
		}
		a := v.base("", reason)
		a.To = to
		v.changes(&a, onto)
		a.Cause = CauseRequest
		a.By = by.Name
		a.Role = role
		if len(r.Gates) != 0 {
			a.To = r.To
			a.At = step
			a.Gates = r.Gates
			return entry{OpRequested, id, it.Step, a}, nil
		}
		return entry{OpMoved, id, it.Step, a}, nil
	}
	return entry{}, denied
}

func (v view) admit(e entry, err error) (entry, error) {
	if err != nil {
		return entry{}, err
	}
	a := e.payload.(Action)
	to := a.To
	if e.op == OpRequested {
		if to, _, err = v.target(a.To, a.At); err != nil {
			return entry{}, err
		}
	}
	if err := v.unsaid(to, a.Reason); err != nil {
		return entry{}, err
	}
	if e.op == OpRequested && v.judgesRoom(a.Gates) != "" {
		return e, nil
	}
	note, err := v.joins(v.applied.set(a.Onto).Workflows[v.it.Workflow], to, v.it.Category, v.it.Tags)
	if err != nil {
		return entry{}, err
	}
	if e.op != OpRequested {
		a.Reason = noted(a.Reason, note)
		e.payload = a
	}
	return e, nil
}

func (b *Book) Adopt(id, step, reason string, by Actor) error {
	return b.unsticks(id, by, b.opened(id, func(v view) (entry, error) {
		v = v.with(by)
		stuck := v.nobodys()
		if err := v.resting(); err != nil {
			return entry{}, err
		}
		if t := v.it.Trial; t != nil {
			return entry{}, refuse("%s is a trial, and stays on commit %s until it ends", id, t.Commit)
		}
		if v.step.Park && !stuck {
			return entry{}, refuse("%s is set aside at %s, and leaves it only by a route", id, v.it.Step)
		}
		if v.it.Request != nil && !v.queues() && (!stuck || v.judging()) {
			return entry{}, refuse("a move of %s to %s is already being judged", id, v.it.Request.To)
		}
		if v.it.Version == v.applied.Current {
			return entry{}, refuse("%s is already on the applied workflow", id)
		}
		if stuck {
			return v.adopts(step, reason, by)
		}
		for _, r := range v.flow.Routes {
			if v.flow.covers(r, v.it.Step) && v.flow.Steps[r.To].Park && v.unmet(r.When) == "" {
				return entry{}, refuse("the workflow of %s can stop it, by its route from %s to %s", id, v.it.Step, r.To)
			}
		}
		to, onto, err := v.resume(v.it.Step, step)
		if err != nil {
			return entry{}, err
		}
		a := v.base("", reason)
		a.To = to
		a.By = by.Name
		v.changes(&a, onto)
		return v.admit(entry{OpAdopted, id, v.it.Step, a}, nil)
	}))
}

func (v view) resting() error {
	if v.it.Paused != nil {
		return refuse("%s is on hold: take it off first", v.it.ID)
	}
	return nil
}

func (v view) pausable(by Actor) error {
	switch {
	case !by.is(Orchestrator):
		return refuse("a story is put on hold by a person of the factory or the orchestrator, and %s is neither", by.Name)
	case v.it.IsTask():
		return refuse("%s is a task, and only a story is put on hold", v.it.ID)
	case v.it.Paused != nil:
		return refuse("%s is already on hold", v.it.ID)
	}
	return nil
}

func (v view) unpausable(by Actor) error {
	if !by.is(Orchestrator) {
		return refuse("a hold is taken off by a person of the factory or the orchestrator, and %s is neither", by.Name)
	}
	if v.it.Paused == nil {
		return refuse("%s is not on hold", v.it.ID)
	}
	return v.excepted()
}

func (b *Book) Pause(id, after string, until time.Time, reason string, by Actor) error {
	return b.working(id, by, func(v view) (entry, error) {
		if err := v.pausable(by); err != nil {
			return entry{}, err
		}
		other := v.state.Items[after]
		switch {
		case reason == "":
			return entry{}, refuse("a hold needs a reason")
		case after != "" && !until.IsZero():
			return entry{}, refuse("a hold waits for a story or for a time, not for both")
		case after == "" && until.IsZero() && b.f.applied.set(b.f.applied.Current).forAll() != 0:
			return entry{}, refuse("this factory sets how long an item may stand still, so a hold needs an end: give it a time with --until, or the story that it waits for")
		case after == id:
			return entry{}, refuse("%s cannot wait for itself", id)
		case after != "" && other == nil:
			return entry{}, refuse("there is no item %s to wait for", after)
		case other != nil && other.Ended:
			return entry{}, refuse("%s has already ended at %s", after, other.Step)
		case !until.IsZero() && !until.After(v.now):
			return entry{}, refuse("%s has already passed", until.UTC().Format(time.RFC3339))
		}
		a := v.base("", reason)
		a.After, a.Until, a.By = after, until.UTC(), by.Name
		return entry{OpPaused, id, v.it.Step, a}, nil
	})
}

func (b *Book) Order(ids []string, by Actor) error {
	return b.record(by, RightChange, func() (entry, error) {
		if !by.is(Orchestrator) {
			return entry{}, refuse("stories are put in order by a person of the factory or the orchestrator, and %s is neither: ask one of them for it", by.Name)
		}
		for i, id := range ids {
			v, err := b.view(id)
			switch {
			case v.it == nil:
				return entry{}, refuse("there is no item %s: satelle story ls lists the stories", id)
			case v.it.Ended:
				return entry{}, refuse("%s ended at %s, and only an open story is put in order: leave it out", id, v.it.Step)
			case err != nil:
				return entry{}, err
			case len(v.it.Carries) != 0:
				return entry{}, refuse("%s is a task: name a story that it carries, and the task has the place of that story", id)
			case v.it.IsTask():
				return entry{}, refuse("%s is a task that carries no story, and only stories are put in order: leave it out", id)
			case slices.Contains(ids[:i], id):
				return entry{}, refuse("%s is named twice: name it once, at the place that it should have", id)
			}
			if err := b.f.applied.MayLead(by, v.it); err != nil {
				return entry{}, err
			}
		}
		return entry{op: OpOrdered, payload: ordered{b.keepsPlaces(ids, by)}}, nil
	})
}

func (b *Book) keepsPlaces(ids []string, by Actor) []string {
	line, at := slices.Clone(ids), 0
	for _, id := range b.f.state.Line {
		it := b.f.item(id)
		if it == nil || it.Ended {
			continue
		}
		if !slices.Contains(ids, id) && b.f.applied.MayLead(by, it) != nil {
			line = slices.Insert(line, min(at, len(line)), id)
		}
		at++
	}
	return line
}

func (b *Book) Unpause(id, reason string, by Actor) error {
	return b.working(id, by, func(v view) (entry, error) {
		if err := v.unpausable(by); err != nil {
			return entry{}, err
		}
		a := v.base("", reason)
		a.By = by.Name
		return entry{OpUnpaused, id, v.it.Step, a}, nil
	})
}

func (b *Book) Begun(want func(Action) bool) (found []Action) {
	b.mu.Lock()
	defer b.mu.Unlock()
	d := b.deciding()
	for _, id := range b.f.state.Live {
		it := b.f.state.Items[id]
		for _, k := range slices.Sorted(maps.Keys(it.Open)) {
			open, v := it.Open[k], d.view(it)
			a := open.Action
			a.Request = v.requested()
			if open.Asked {
				a = v.pending(open.Gate, open.Part, v.set.Gates[open.Gate], open)
			}
			if a.Kind != KindPerson && a.Kind != KindExpire && want(a) {
				found = append(found, a)
			}
		}
	}
	return found
}

func (b *Book) LapseBut(id, worker, reason string, by Actor, goes func(Action) bool) error {
	var on, left []Action
	for _, a := range b.Begun(func(a Action) bool { return a.Item == id && a.Worker == worker }) {
		if goes != nil && goes(a) {
			on = append(on, a)
		} else {
			left = append(left, a)
		}
	}
	if len(on) == 0 {
		return b.Lapse(id, worker, reason, by)
	}
	for _, a := range left {
		if err := b.lose(a, reason, by); err != nil {
			return err
		}
	}
	return nil
}

func (b *Book) lose(a Action, reason string, by Actor) error {
	return b.on(a.Item, by, "", func(v view) (entry, error) {
		open, ok := v.it.Open[key(a.Gate, a.Part)]
		if !ok || v.it.Visit != a.Visit || open.Attempt != a.Attempt {
			return entry{}, refuse("attempt %d for %s is no longer under way", a.Attempt, a.Item)
		}
		return entry{OpLapsed, a.Item, v.it.Step, Action{Worker: cmp.Or(open.Worker, a.Worker), Gate: a.Gate, Part: a.Part, Attempt: a.Attempt, Reason: reason, Lacks: a.Lacks}}, nil
	})
}

func (b *Book) Lapse(id, worker, reason string, by Actor) error {
	return b.on(id, by, "", func(v view) (entry, error) {
		if !v.it.held(worker) {
			return entry{}, refuse("worker %s holds nothing of %s", worker, id)
		}
		return entry{OpLapsed, id, v.it.Step, Action{Worker: worker, Reason: reason}}, nil
	})
}
