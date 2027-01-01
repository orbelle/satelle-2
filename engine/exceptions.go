package engine

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpExceptionBegun = "exception.begun"
	OpExceptionRan   = "exception.ran"
	OpExceptionEnded = "exception.ended"
)

type Exception struct {
	ID         string
	Repository string
	Reason     string
	Request    string
	By         string
	At         time.Time
	Until      time.Time
	Machine    string          `json:",omitempty"`
	Ran        []OwnedRun      `json:",omitempty"`
	Ended      *ExceptionEnded `json:",omitempty"`
}

type OwnedRun struct {
	Mark    string
	Command string
	At      time.Time
	Machine string `json:",omitempty"`
}

type ExceptionEnded struct {
	Mark string `json:",omitempty"`
	By   string
	At   time.Time
	What string
}

var NoException error = Refusal("no exception is open, and none lacks the words on what was changed")

func (e ExceptionEnded) Fault() error {
	if blank(e.What) {
		return refuse("an exception is ended with words that say what was changed")
	}
	return nil
}

type NewException struct {
	ID         string
	Request    string
	Repository string
	Reason     string
	At         time.Time
	Until      time.Time
	Machine    string `json:",omitempty"`
}

type exceptionBegun struct {
	ID         string
	Repository string
	Reason     string
	At         time.Time
	Until      time.Time
	Machine    string `json:",omitempty"`
}

type exceptionRan struct {
	ID string
	OwnedRun
	Text string `json:",omitempty"`
}

type exceptionEnded struct {
	ID   string
	Mark string `json:",omitempty"`
	What string
	At   time.Time
	Text string
}

type lifting struct{ Action }

func (x Exception) Open(now time.Time) bool { return x.Ended == nil && now.Before(x.Until) }

func (x Exception) LacksWords(now time.Time) bool { return x.Ended == nil && !now.Before(x.Until) }

func (x Exception) Has(mark string) bool {
	return slices.ContainsFunc(x.Ran, func(r OwnedRun) bool { return r.Mark == mark })
}

func ExceptionIn(all []Exception, id string) *Exception {
	for i := range all {
		if all[i].ID == id {
			return &all[i]
		}
	}
	return nil
}

func (o NewException) MayBegin(all []Exception, longest time.Duration, now time.Time) error {
	lasts := o.Until.Sub(o.At)
	switch {
	case blank(o.Reason):
		return refuse("an exception needs a reason")
	case longest <= 0:
		return refuse("this factory sets no longest time for an exception, so none is opened: longest_exception in owns.toml sets it")
	case lasts <= 0:
		return refuse("an exception needs a time that is more than nothing")
	case lasts > longest:
		return refuse("an exception for %s is longer than the %s that longest_exception in owns.toml allows", lasts, longest)
	}
	for _, x := range all {
		if x.Ended != nil {
			continue
		}
		stands := "is open until " + x.Until.UTC().Format(time.RFC3339)
		if x.LacksWords(now) {
			stands = "ended by itself, and nobody has said what was changed"
		}
		return refuse("exception %s for repository %s %s: satelle exception end WHAT comes first", x.ID, x.Repository, stands)
	}
	return nil
}

func (a Applied) MayOpenException(by Actor) error {
	_, err := a.opensException(by)
	return err
}

func (a Applied) opensException(by Actor) (string, error) {
	if by.Kind != ledger.KindPerson || by.For != "" {
		return "", refuse("an exception is opened only by a person with the right %s, and %s is not one", RightAnswer, by.Name)
	}
	return a.role(by, RightAnswer)
}

func (a Applied) MayEndException(by Actor) error {
	_, err := a.endsException(by)
	return err
}

func (a Applied) endsException(by Actor) (string, error) {
	if by.For != "" || by.Kind != ledger.KindPerson && (by.Kind != ledger.KindAgent || !by.is(Orchestrator)) {
		return "", refuse("an exception is ended by a person with the right %s or by the orchestrator, and %s is neither", RightAnswer, by.Name)
	}
	return a.sets(by)
}

func (b *Book) BeginException(o NewException, longest time.Duration, by Actor) error {
	return b.beginException(o, by, func() error { return o.MayBegin(b.f.state.Exceptions, longest, b.now()) })
}

func (b *Book) CarryException(o NewException, by Actor) error {
	return b.beginException(o, by, func() error { return nil })
}

func (b *Book) beginException(o NewException, by Actor, may func() error) error {
	return b.judged(by, func() (string, error) { return b.f.applied.opensException(by) }, func() ([]entry, error) {
		if ExceptionIn(b.f.state.Exceptions, o.ID) != nil {
			return nil, ErrDone
		}
		if err := may(); err != nil {
			return nil, err
		}
		if !b.f.applied.TakesRequests() {
			return nil, NoRequests
		}
		on := ""
		if o.Machine != "" {
			on = " on " + o.Machine
		}
		at, until := o.At.UTC().Format(time.RFC3339), o.Until.UTC().Format(time.RFC3339)
		raised, err := b.raise(o.Request, Created{Workflow: b.f.applied.set(b.f.applied.Current).Requests.Workflow,
			Title: fmt.Sprintf("Bring repository %s into line: exception %s", o.Repository, o.ID),
			Text: fmt.Sprintf("Exception %s let a session run commands that repository %s owns. What was changed under it is to be brought into line there.\n\nReason: %s\n\nOpened by %s%s at %s, until %s at the latest.",
				o.ID, o.Repository, o.Reason, by.account(), on, at, until)}, by, by.For, 0)
		if err != nil {
			return nil, err
		}
		all := []entry{raised}
		if b.now().Before(o.Until) {
			made := raised.payload.(Created)
			all = append(all, entry{OpPaused, o.Request, raised.step, Action{Workflow: made.Workflow, Version: made.Version, Step: raised.step, Visit: 1,
				Reason: "exception " + o.ID + " has not ended", Until: o.Until.UTC(), By: by.Name}})
		}
		return append(all, entry{OpExceptionBegun, o.Request, raised.step, exceptionBegun{o.ID, o.Repository, o.Reason, o.At.UTC(), o.Until.UTC(), o.Machine}}), nil
	})
}

func (b *Book) RanUnderException(id string, runs []OwnedRun, by Actor) error {
	return b.recordAll(by, "", func() (entries []entry, err error) {
		x := ExceptionIn(b.f.state.Exceptions, id)
		if x == nil {
			return nil, refuse("there is no exception %s", id)
		}
		it := b.f.item(x.Request)
		text, had := it.Text, slices.Clone(x.Ran)
		for _, r := range runs {
			if slices.ContainsFunc(had, func(o OwnedRun) bool { return o.Mark == r.Mark }) {
				continue
			}
			v := exceptionRan{ID: id, OwnedRun: r}
			if !slices.ContainsFunc(had, func(o OwnedRun) bool { return o.Command == r.Command }) {
				text += "\n\nRan under it: " + r.Command
				v.Text = text
			}
			had = append(had, r)
			entries = append(entries, entry{OpExceptionRan, x.Request, it.Step, v})
		}
		return entries, nil
	})
}

func (b *Book) EndException(end ExceptionEnded, by Actor) (ended []string, err error) {
	err = b.endException(end, by, func() (all []Exception, err error) {
		ended = nil
		for _, x := range b.f.state.Exceptions {
			if x.Ended == nil {
				all, ended = append(all, x), append(ended, x.ID)
			}
		}
		if len(all) == 0 {
			err = NoException
		}
		return all, err
	})
	return ended, err
}

func (b *Book) CarryExceptionEnd(id string, end ExceptionEnded, by Actor) error {
	return b.endException(end, by, func() ([]Exception, error) {
		x := ExceptionIn(b.f.state.Exceptions, id)
		switch {
		case x == nil:
			return nil, refuse("there is no exception %s", id)
		case x.Ended != nil && x.Ended.Mark == end.Mark:
			return nil, ErrDone
		case x.Ended != nil:
			return nil, refuse("%s has ended exception %s already", x.Ended.By, id)
		}
		return []Exception{*x}, nil
	})
}

func (b *Book) endException(end ExceptionEnded, by Actor, which func() ([]Exception, error)) error {
	return b.judged(by, func() (string, error) { return b.f.applied.endsException(by) }, func() (entries []entry, err error) {
		if err := end.Fault(); err != nil {
			return nil, err
		}
		all, err := which()
		if err != nil {
			return nil, err
		}
		now := b.now()
		at := end.At
		if at.IsZero() {
			at = now
		}
		for _, x := range all {
			it := b.f.item(x.Request)
			text := fmt.Sprintf("%s\n\nWhat was changed, as %s said at %s: %s", it.Text, by.account(), at.UTC().Format(time.RFC3339), strings.TrimSpace(end.What))
			entries = append(entries, entry{OpExceptionEnded, x.Request, it.Step, exceptionEnded{x.ID, end.Mark, end.What, at.UTC(), text}})
			if x.Open(now) && it.Paused != nil {
				a := b.deciding().view(it).base("", "exception "+x.ID+" has ended")
				a.By = by.Name
				entries = append(entries, entry{OpUnpaused, x.Request, it.Step, lifting{a}})
			}
		}
		return entries, nil
	})
}

func (v view) excepted() error {
	now := v.now
	if p := v.it.Paused; p != nil && p.At.After(now) {
		now = p.At
	}
	for _, x := range v.state.Exceptions {
		if x.Request == v.it.ID && x.Open(now) {
			return refuse("%s waits for the end of exception %s, which satelle exception end WHAT ends", v.it.ID, x.ID)
		}
	}
	return nil
}

func excepts(all []Exception, e ledger.Event) (_ []Exception, text string, err error) {
	all = slices.Clone(all)
	switch e.Operation {
	case OpExceptionBegun:
		err = with(e, func(v exceptionBegun) {
			all = append(all, Exception{ID: v.ID, Repository: v.Repository, Reason: v.Reason, Request: e.Subject, By: cmp.Or(signedIn(e), e.Actor), At: v.At, Until: v.Until, Machine: v.Machine})
		})
	case OpExceptionRan:
		err = with(e, func(v exceptionRan) {
			if x := ExceptionIn(all, v.ID); x != nil {
				x.Ran, text = slices.Concat(x.Ran, []OwnedRun{v.OwnedRun}), v.Text
			}
		})
	case OpExceptionEnded:
		err = with(e, func(v exceptionEnded) {
			if x := ExceptionIn(all, v.ID); x != nil {
				x.Ended, text = &ExceptionEnded{Mark: v.Mark, By: cmp.Or(signedIn(e), e.Actor), At: v.At, What: v.What}, v.Text
			}
		})
	}
	return all, text, err
}

func (f *folder) excepts(e ledger.Event) error {
	all, text, err := excepts(f.state.Exceptions, e)
	if err != nil {
		return err
	}
	f.state.Exceptions = all
	if it := f.item(e.Subject); it != nil && text != "" {
		it.Text, it.Worded = text, e.Sequence
	}
	return nil
}

func ExceptionsBy(events []ledger.Event) (all []Exception, err error) {
	for _, e := range events {
		if all, _, err = excepts(all, e); err != nil {
			return nil, err
		}
	}
	return all, nil
}
