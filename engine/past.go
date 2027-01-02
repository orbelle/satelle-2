package engine

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpPast      = "branch.past"
	OpPastSeen  = "branch.seen"
	OpExplained = "branch.explained"
)

type Past struct {
	Repository string
	Branch     string
	Commit     string
	Author     string
	At         time.Time
	Subject    string
}

func (p Past) name() string { return fmt.Sprintf("commit %.12s of %s", p.Commit, p.Repository) }

type Stray struct {
	Past
	Event     uint64
	Reached   time.Time
	Said      bool
	Explained string
}

type pastEvent struct {
	Past   Past
	Reason string
}

type pastRuling struct {
	Event  uint64
	Story  string `json:",omitempty"`
	Reason string
}

type Brings struct {
	Item      string
	Revisions []Revision
}

func (b Brings) Last() Revision { return b.Revisions[len(b.Revisions)-1] }

type Landings struct {
	Landed   []Brings
	Underway []Brings
	Commands []uint64
	Since    time.Time
	Base     string
}

type landings struct {
	landed []Brings
	since  time.Time
	base   string
}

func (it *Item) keeps(r Revision) {
	if r.ID == "" {
		return
	}
	if i := slices.IndexFunc(it.revisions, func(o Revision) bool { return o.ID == r.ID }); i >= 0 {
		if r.Base == "" || r.bare() {
			r = it.revisions[i]
		}
		it.revisions = slices.Delete(slices.Clone(it.revisions), i, i+1)
	}
	it.revisions = append(it.revisions, Revision{ID: r.ID, Base: r.Base, Change: r.Change})
}

func (it *Item) brings() Brings { return Brings{it.ID, slices.Clone(it.revisions)} }

func (f *folder) lands(it *Item, operation string) {
	if it.Repository == "" || it.Trial != nil {
		return
	}
	at := f.state.landings[it.Repository]
	if at == nil {
		at = &landings{}
		f.state.landings[it.Repository] = at
	}
	if at.since.IsZero() && !it.IsTask() {
		at.since = f.at
	}
	if at.base == "" && !at.since.IsZero() && it.Branch == nil {
		at.base = it.Revision.Base
	}
	cause := it.Last.Cause
	switch {
	case operation == OpEnded && it.Run != nil:
		cause = it.Run.Cause
	case operation != OpMoved:
		return
	}
	if it.Ended && (cause == CausePass || cause == CauseSkip) && len(it.revisions) != 0 {
		at.landed = append(at.landed, it.brings())
	}
}

func (s State) Landings(repository string) Landings {
	at := s.landings[repository]
	if at == nil {
		return Landings{}
	}
	l := Landings{Landed: slices.Clone(at.landed), Since: at.since, Base: at.base}
	for _, id := range s.Live {
		it := s.Items[id]
		if it.Trial != nil || it.Repository != repository {
			continue
		}
		if len(it.revisions) != 0 {
			l.Underway = append(l.Underway, it.brings())
		}
		if open, ok := it.Open[""]; ok && open.Kind == KindCommand {
			l.Commands = append(l.Commands, open.seq)
		}
	}
	return l
}

func (s State) Strays() []Stray { return slices.Clone(s.strays) }

func (s State) stray(found func(Stray) bool) int { return slices.IndexFunc(s.strays, found) }

func (f *folder) strayed(e ledger.Event) error {
	switch e.Operation {
	case OpPast:
		at, err := time.Parse(time.RFC3339Nano, e.At)
		if err != nil {
			return err
		}
		return with(e, func(v pastEvent) {
			f.state.strays = append(f.state.strays, Stray{Past: v.Past, Event: e.Sequence, Reached: at})
		})
	case OpPastSeen, OpExplained:
		return with(e, func(v pastRuling) {
			i := f.state.stray(func(s Stray) bool { return s.Event == v.Event })
			if i < 0 {
				return
			}
			f.state.strays[i].ruled(e.Operation, v)
		})
	}
	return errors.New("this version does not know the operation")
}

func (s *Stray) ruled(operation string, v pastRuling) {
	s.Said = true
	if operation == OpExplained {
		s.Explained = strings.TrimPrefix(v.Reason, s.name()+" ")
	}
}

func StrayOf(e ledger.Event) (s Stray, there bool) {
	f := newFolder()
	if e.Operation != OpPast || f.strayed(e) != nil {
		return s, false
	}
	return f.state.strays[0], true
}

func Ruled(e ledger.Event) (event uint64, rule func(*Stray)) {
	if e.Operation != OpPastSeen && e.Operation != OpExplained {
		return 0, nil
	}
	var v pastRuling
	if with(e, func(of pastRuling) { v = of }) != nil {
		return 0, nil
	}
	return v.Event, func(s *Stray) { s.ruled(e.Operation, v) }
}

func (b *Book) Strayed(list []Past, by Actor) error {
	return b.recordAll(by, "", func() (entries []entry, err error) {
		for _, p := range list {
			if b.f.state.stray(func(s Stray) bool { return s.Repository == p.Repository && s.Commit == p.Commit }) >= 0 {
				continue
			}
			entries = append(entries, entry{op: OpPast, payload: pastEvent{p,
				fmt.Sprintf("%s reached branch %s without a story: by %s at %s: %s", p.name(), p.Branch, p.Author, p.At.UTC().Format(time.DateTime+" MST"), p.Subject)}})
		}
		return entries, nil
	})
}

func (b *Book) SawPast(event uint64, by Actor) error {
	return b.judged(by, func() (string, error) {
		if b.f.state.endedAt(event) >= 0 {
			return b.f.applied.sets(by)
		}
		return b.f.applied.role(by, RightChange)
	}, one(func() (entry, error) {
		if i := b.f.state.endedAt(event); i >= 0 {
			return entry{op: OpRunningSeen, payload: pastRuling{Event: event, Reason: fmt.Sprintf("the end of the running settings by commit %.12s was seen", b.f.state.unseen[i].Commit)}}, nil
		}
		i := b.f.state.stray(func(s Stray) bool { return s.Event == event && !s.Said })
		if i < 0 {
			return entry{}, refuse("event %d is nothing that waits to be seen", event)
		}
		if by.Kind != ledger.KindPerson {
			return entry{}, refuse("only a person says that they saw it, and %s is none", by.Name)
		}
		return entry{op: OpPastSeen, payload: pastRuling{Event: event, Reason: b.f.state.strays[i].name() + " was seen"}}, nil
	}))
}

func (b *Book) Explain(event uint64, story, reason string, by Actor) error {
	return b.record(by, RightChange, func() (entry, error) {
		i := b.f.state.stray(func(s Stray) bool { return s.Event == event })
		it := b.f.state.Items[story]
		switch {
		case by.Kind != ledger.KindPerson:
			return entry{}, refuse("only a person says what such a commit was, and %s is none", by.Name)
		case i < 0:
			return entry{}, refuse("event %d is no commit that reached a branch without a story", event)
		case strings.TrimSpace(reason) == "":
			return entry{}, refuse("it needs a reason")
		case story != "" && (it == nil || it.IsTask()):
			return entry{}, refuse("there is no story %s", story)
		}
		what := "was meant"
		if story != "" {
			what = "belongs to " + story
		}
		return entry{op: OpExplained, item: story, payload: pastRuling{event, story, fmt.Sprintf("%s %s: %s", b.f.state.strays[i].name(), what, reason)}}, nil
	})
}
