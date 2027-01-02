package engine

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpScheduleHeld     = "schedule.held"
	OpScheduleReleased = "schedule.released"
)

const (
	FoundWork    = ReplyDone
	FoundNothing = "nothing"
	CauseNothing = "nothing"
	CauseAway    = "away"
	CauseOver    = "over"
)

const timeOfDay = "15:04"

type Run struct {
	Item     string
	Schedule string
	Machine  string `json:",omitempty"`
	Event    uint64
	Began    time.Time
	Ended    time.Time `json:",omitzero"`
	Cause    string    `json:",omitempty"`
	Reason   string    `json:",omitempty"`
	Because  []string  `json:",omitempty"`
}

type Woken struct {
	By    []Waker  `json:",omitempty"`
	Found []string `json:",omitempty"`
}

type Waker struct {
	What  string
	Title string `json:",omitempty"`
}

func (r *Run) Nothing() bool { return r != nil && r.Cause == CauseNothing }

func (r *Run) Failed() bool { return r != nil && r.Cause == CauseFail }

func (r *Run) Result() string {
	switch r.Cause {
	case "":
		return "goes on"
	case CauseNothing:
		return "found nothing to do"
	case CauseAway:
		return "left out"
	case CauseFail:
		return string(Failed)
	}
	return string(Passed)
}

type Timetable struct {
	Since    time.Time
	Held     *Pause
	Released time.Time
	Runs     map[string]*Runs
}

type Runs struct {
	Open, Last, Timed *Run

	Fails          time.Time
	Found, Finding map[string]time.Time
}

type held struct{ Reason string }

func (t *Timetable) of(machine string) Runs {
	if r := t.Runs[machine]; r != nil {
		return *r
	}
	return Runs{}
}

func (s Schedule) String() string {
	if s.At != "" {
		return "at " + s.At + " " + s.Zone
	}
	return "every " + s.Every.String()
}

func (s Schedule) after(from, first time.Time) time.Time {
	if s.At == "" {
		every := time.Duration(s.Every)
		return first.Add((from.Sub(first)/every + 1) * every)
	}
	at, _ := time.Parse(timeOfDay, s.At)
	zone, err := time.LoadLocation(s.Zone)
	if err != nil {
		zone = time.UTC
	}
	day := from.In(zone)
	for i := 0; ; i++ {
		if slot := time.Date(day.Year(), day.Month(), day.Day()+i, at.Hour(), at.Minute(), 0, 0, zone); slot.After(from) {
			return slot
		}
	}
}

func (s Schedule) next(t *Timetable, machine string) time.Time {
	from, first := t.Since, t.Since
	if last := t.of(machine).Timed; last != nil {
		first = last.Began
		if last.Ended.After(from) {
			from = last.Ended
		}
	}
	if t.Released.After(from) {
		from = t.Released
	}
	return s.after(from, first)
}

func (s Schedule) comes(t *Timetable, machine string, now time.Time) time.Time {
	if open := t.of(machine).Open; open != nil && len(open.Because) == 0 {
		return s.after(now, open.Began)
	}
	return s.next(t, machine)
}

func (s Schedule) machines(serving []string) []string {
	if s.On == OnFactory {
		return []string{""}
	}
	return serving
}

func (f *folder) stands(set *Set, at time.Time) {
	if set == nil {
		return
	}
	was := f.applied.set(f.applied.Current).Schedules
	for name, s := range set.Schedules {
		if old, ok := was[name]; !ok || old != s {
			f.timetable(name).Since = at
		}
	}
}

func (f *folder) timetable(name string) *Timetable {
	t := f.state.Schedules[name]
	if t == nil && f.live != nil {
		f.plans(name)
		t = f.state.Schedules[name]
	}
	if t == nil {
		t = &Timetable{Runs: map[string]*Runs{}}
		f.state.Schedules[name] = t
	}
	return t
}

func (f *folder) runs(v Created, item string, event uint64, at time.Time) *Run {
	t := f.timetable(v.Schedule)
	if t.Runs[v.On] == nil {
		t.Runs[v.On] = &Runs{}
	}
	run, of := &Run{Item: item, Schedule: v.Schedule, Machine: v.On, Event: event, Began: at}, t.Runs[v.On]
	of.Open, of.Finding = run, nil
	if v.Woken != nil {
		of.Finding = map[string]time.Time{}
		for _, what := range v.Woken.Found {
			of.Finding[what] = at
		}
		for _, w := range v.Woken.By {
			run.Because = append(run.Because, w.What)
		}
	}
	return run
}

func (f *folder) found(run *Run, at time.Time, what ...string) {
	if run == nil {
		return
	}
	if of := f.timetable(run.Schedule).Runs[run.Machine]; of.Finding != nil && of.Open != nil && of.Open.Item == run.Item {
		for _, w := range what {
			of.Finding[w] = at
		}
	}
}

func (f *folder) ran(it *Item, at time.Time, cause, reason string) {
	run := it.Run
	run.Ended, run.Cause, run.Reason = at, cause, reason
	of := f.timetable(run.Schedule).Runs[run.Machine]
	if of.Finding != nil && (cause != CauseNothing || it.Tries[""] != 0) {
		of.Found = of.Finding
	}
	of.Open, of.Finding = nil, nil
	if cause == CauseAway {
		return
	}
	of.Last = run
	if len(run.Because) == 0 {
		of.Timed = run
	}
	if cause != CauseFail {
		of.Fails = time.Time{}
	} else if of.Fails.IsZero() {
		of.Fails = at
	}
}

func (f *folder) scheduled(e ledger.Event) error {
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	t := f.timetable(e.Subject)
	switch e.Operation {
	case OpScheduleHeld:
		return with(e, func(v held) { t.Held = &Pause{At: at, By: e.Actor, Reason: v.Reason} })
	case OpScheduleReleased:
		t.Held, t.Released = nil, at
		return nil
	}
	return errors.New("this version does not know the operation")
}

func (v view) end(cause, reason string) []Action {
	a := v.base(KindEnd, reason)
	a.Cause = cause
	return []Action{a}
}

func (b *Book) scheduled(name string) (*Set, Schedule, *Timetable, error) {
	set := b.f.applied.set(b.f.applied.Current)
	s, ok := set.Schedules[name]
	if !ok {
		return nil, s, nil, refuse("the applied workflows have no schedule %q", name)
	}
	return set, s, b.f.timetable(name), nil
}

func (b *Book) run(id, name, machine, reason string, p Presence, due func(Schedule, *Timetable) error, by Actor) error {
	return b.record(by, RightChange, func() (entry, error) {
		set, s, t, err := b.scheduled(name)
		if err != nil {
			return entry{}, err
		}
		if (s.On == OnFactory) != (machine == "") {
			return entry{}, refuse("schedule %s is for each %s now", name, s.On)
		}
		if open := t.of(machine).Open; open != nil {
			return entry{}, refuse("the run of schedule %s before this one, %s, still goes", name, open.Item)
		}
		if err := due(s, t); err != nil {
			return entry{}, err
		}
		c := Created{Workflow: s.Workflow, Version: b.f.applied.Current, Title: name, Repository: s.Repository, Schedule: name, On: machine, Reason: reason}
		if s.WhenWaiting {
			fresh, found := b.deciding().wakes(t.of(machine).Found, p)
			c.Woken = &Woken{Found: found}
			if reason == "" {
				if len(fresh) == 0 {
					return entry{}, refuse("nothing new waits for schedule %s any more", name)
				}
				c.Woken.By, c.Reason = fresh, waitFor(fresh)
			}
		}
		return b.create(id, set.Workflows[s.Workflow].Start, c)
	})
}

func waitFor(all []Waker) string {
	if len(all) == 1 {
		return all[0].What + " waits for the orchestrator"
	}
	var names []string
	for _, w := range all {
		names = append(names, w.What)
	}
	last := len(names) - 1
	return strings.Join(names[:last], ", ") + " and " + names[last] + " wait for the orchestrator"
}

func (s Schedule) sleeps(t *Timetable) bool {
	return s.WhenWaiting && t.Held == nil && t.of("").Open == nil
}

func (b *Book) sleeping(kept func(*Timetable) bool) (names []string, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.sync(); err != nil {
		return nil, err
	}
	schedules := b.f.applied.set(b.f.applied.Current).Schedules
	for _, name := range slices.Sorted(maps.Keys(schedules)) {
		if t := b.f.timetable(name); schedules[name].sleeps(t) && kept(t) {
			names = append(names, name)
		}
	}
	return names, nil
}

func (s *session) wakes() (changed bool, err error) {
	now := s.Book.now()
	if s.Presence == nil || now.Before(s.sought.Add(s.Seeks)) {
		return false, nil
	}
	s.sought = now
	names, err := s.Book.sleeping(func(*Timetable) bool { return true })
	if err != nil || len(names) == 0 {
		return false, err
	}
	p := s.Presence()
	names, err = s.Book.sleeping(func(t *Timetable) bool {
		fresh, _ := s.Book.deciding().wakes(t.of("").Found, p)
		return len(fresh) != 0
	})
	if err != nil {
		return false, err
	}
	for _, name := range names {
		if !s.may() {
			break
		}
		id, err := s.NewID()
		if err != nil {
			return changed, err
		}
		if err := s.told(s.Book.run(id, name, "", "", p, func(d Schedule, t *Timetable) error {
			if !d.sleeps(t) {
				return refuse("schedule %s does not start for what waits now", name)
			}
			return nil
		}, s.By)); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

type planned struct {
	name, machine string
	finds         bool
}

func (b *Book) dueRuns(serving []string) (all []planned, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.sync(); err != nil {
		return nil, err
	}
	schedules := b.f.applied.set(b.f.applied.Current).Schedules
	for _, name := range slices.Sorted(maps.Keys(schedules)) {
		s, t := schedules[name], b.f.timetable(name)
		for _, machine := range s.machines(serving) {
			if t.of(machine).Open == nil && s.isDue(t, machine, b.now()) {
				all = append(all, planned{name, machine, s.WhenWaiting})
			}
		}
	}
	return all, nil
}

func (s Schedule) isDue(t *Timetable, machine string, now time.Time) bool {
	return t.Held == nil && !now.Before(s.next(t, machine))
}

func (s *session) schedules() (changed bool, err error) {
	if s.Machines == nil || !s.may() {
		return false, nil
	}
	serving, kept, known := s.Machines()
	if !known {
		return false, nil
	}
	for _, id := range s.live(func(it *Item) bool { return it.leftBehind(kept) }) {
		if err := s.told(s.Book.leaveOut(id, kept, s.By)); err != nil {
			return changed, err
		}
		changed = true
	}
	due, err := s.Book.dueRuns(serving)
	if err != nil {
		return changed, err
	}
	for _, p := range due {
		if p.machine != "" && s.Runs != nil && !s.Runs(p.name, p.machine) {
			continue
		}
		id, err := s.NewID()
		if err != nil {
			return changed, err
		}
		seen := Presence{There: true}
		if p.finds && s.Presence != nil {
			seen = s.Presence()
		}
		if err := s.told(s.Book.run(id, p.name, p.machine, "its time has come", seen, func(d Schedule, t *Timetable) error {
			if !d.isDue(t, p.machine, s.Book.now()) {
				return refuse("schedule %s is no longer due", p.name)
			}
			return nil
		}, s.By)); err != nil {
			return changed, err
		}
		changed = true
	}
	woke, err := s.wakes()
	return changed || woke, err
}

func (it *Item) leftBehind(kept []string) bool {
	return !it.Ended && it.Run != nil && it.Run.Machine != "" && !it.AtWork() && !slices.Contains(kept, it.Run.Machine)
}

func (b *Book) leaveOut(id string, kept []string, by Actor) error {
	return b.on(id, by, "", func(v view) (entry, error) {
		if !v.it.leftBehind(kept) {
			return entry{}, refuse("%s goes on: its machine serves again", id)
		}
		return entry{OpEnded, id, v.it.Step, v.end(CauseAway, "its machine has not served for too long")[0]}, nil
	})
}

func MaySchedule(by Actor) error {
	if !by.is(Orchestrator) {
		return refuse("a schedule is started, put on hold and taken off hold by a person of the factory or the orchestrator, and %s is neither", by.Name)
	}
	return nil
}

func (b *Book) StartSchedule(name, machine string, serving []string, newID func() (string, error), by Actor, seen ...Presence) (ids []string, err error) {
	p := Presence{There: true}
	if len(seen) != 0 {
		p = seen[0]
	}
	if err := MaySchedule(by); err != nil {
		return nil, err
	}
	if err := b.Follow(); err != nil {
		return nil, err
	}
	var s Schedule
	var free, open []string
	b.mu.Lock()
	err = b.f.applied.May(by, RightChange)
	var t *Timetable
	if err == nil {
		_, s, t, err = b.scheduled(name)
	}
	if err == nil {
		for _, m := range s.machines(serving) {
			switch run := t.of(m).Open; {
			case machine != "" && m != machine:
			case run != nil:
				open = append(open, run.Item)
			default:
				free = append(free, m)
			}
		}
	}
	b.mu.Unlock()
	switch {
	case err != nil:
		return nil, err
	case len(free) == 0 && len(open) != 0:
		return nil, refuse("the run of schedule %s before this one still goes: %s", name, strings.Join(open, ", "))
	case len(free) == 0 && s.On == OnFactory:
		return nil, refuse("schedule %s is for the factory and not for one machine", name)
	case len(free) == 0 && machine != "":
		return nil, refuse("%s does not serve this factory now", machine)
	case len(free) == 0:
		return nil, refuse("no machine serves this factory now")
	}
	for i, m := range free {
		id, err := newID()
		if err != nil {
			return ids, err
		}
		who := by
		if i != len(free)-1 {
			who.Act = ""
		}
		if err := b.run(id, name, m, by.Name+" started it", p, func(Schedule, *Timetable) error { return nil }, who); err != nil {
			return ids, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func (b *Book) HoldSchedule(name, reason string, by Actor) error {
	return b.record(by, RightChange, func() (entry, error) {
		_, _, t, err := b.scheduled(name)
		switch {
		case MaySchedule(by) != nil:
			return entry{}, MaySchedule(by)
		case err != nil:
			return entry{}, err
		case reason == "":
			return entry{}, refuse("a hold needs a reason")
		case t.Held != nil:
			return entry{}, refuse("schedule %s is already on hold", name)
		}
		return entry{op: OpScheduleHeld, item: name, payload: held{reason}}, nil
	})
}

func (b *Book) UnholdSchedule(name string, by Actor) error {
	return b.record(by, RightChange, func() (entry, error) {
		_, _, t, err := b.scheduled(name)
		switch {
		case MaySchedule(by) != nil:
			return entry{}, MaySchedule(by)
		case err != nil:
			return entry{}, err
		case t.Held == nil:
			return entry{}, refuse("schedule %s is not on hold", name)
		}
		return entry{op: OpScheduleReleased, item: name, payload: held{}}, nil
	})
}

type Scheduled struct {
	Name     string
	Workflow string
	When     string
	On       string
	Machine  string    `json:",omitempty"`
	Running  *Run      `json:",omitempty"`
	Last     *Run      `json:",omitempty"`
	Next     time.Time `json:",omitzero"`
	Held     *Pause    `json:",omitempty"`
	Waits    string    `json:",omitempty"`
}

func (s Scheduled) Due(now time.Time) bool {
	return s.Held == nil && s.Running == nil && !now.Before(s.Next)
}

func Schedules(applied Applied, state State, now time.Time, there, gone []string) (all []Scheduled) {
	schedules := applied.set(applied.Current).Schedules
	for _, name := range slices.Sorted(maps.Keys(schedules)) {
		s, t := schedules[name], state.Schedules[name]
		machines := s.machines(there)
		if s.On == OnMachine {
			machines = slices.Clone(machines)
			for _, m := range gone {
				if of := t.of(m); of.Open != nil || of.Last != nil {
					machines = append(machines, m)
				}
			}
		}
		if len(machines) == 0 {
			all = append(all, Scheduled{Name: name, Workflow: s.Workflow, When: s.String(), On: s.On, Held: t.Held})
		}
		for _, m := range machines {
			runs := t.of(m)
			row := Scheduled{Name: name, Workflow: s.Workflow, When: s.String(), On: s.On, Machine: m, Running: runs.Open, Last: runs.Last, Held: t.Held}
			if t.Held == nil {
				row.Next = s.comes(t, m, now)
			}
			all = append(all, row)
		}
	}
	return all
}

func Failures(applied Applied, state State, gone []string) (all []Entry) {
	schedules := applied.set(applied.Current).Schedules
	for _, name := range slices.Sorted(maps.Keys(schedules)) {
		t := state.Schedules[name]
		for _, machine := range slices.Sorted(maps.Keys(t.Runs)) {
			last := t.Runs[machine].Last
			if !last.Failed() || slices.Contains(gone, machine) || (machine == "") != (schedules[name].On == OnFactory) {
				continue
			}
			it := state.Items[last.Item]
			all = append(all, Entry{ID: it.ID, Title: it.Title, Step: it.Step, What: fmt.Sprintf("the last run of schedule %s failed: %s", name, last.Reason), Asks: Orchestrator, Since: last.Ended, Stands: Orchestrator, Fault: true})
		}
	}
	return all
}

func (s *Set) onlyScheduled(name string) bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(s.Schedules)), func(d Schedule) bool { return d.Workflow == name }) && s.Rules.Default != name &&
		!slices.ContainsFunc(s.Rules.Rule, func(r Rule) bool { return r.Workflow == name })
}
