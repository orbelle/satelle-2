package factory

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

var (
	errFollows   = errors.New("a question that follows reads the whole ledger")
	errNotJoined = errors.New("this factory has not joined a server, so there is none to ask")
)

type Going struct {
	Follow bool
	Wait   *time.Duration
}

type Bounded struct {
	*Store
	To    uint64
	fresh []ledger.Event
}

func (b *Bounded) Append([]ledger.Event) error { return ErrOnlyReads }

func (b *Bounded) Read(after uint64) ([]ledger.Event, error) {
	if after >= b.To {
		return nil, nil
	}
	if len(b.fresh) != 0 && b.fresh[0].Sequence <= after+1 {
		return b.fresh[after+1-b.fresh[0].Sequence : b.To+1-b.fresh[0].Sequence], nil
	}
	return b.query("SELECT event FROM events WHERE sequence > ? AND sequence <= ? ORDER BY sequence", int64(after), int64(b.To))
}

type Inquiry struct {
	ctx     context.Context
	F       *Factory
	by      *Opener
	Store   *Bounded
	Book    *engine.Book
	At      time.Time
	Rights  Rights
	hosts   []cloud.Host
	rules   engine.Applied
	ruled   uint64
	Facts   query.Facts
	telling *query.Telling
	tell    func([]byte) error
	told    bool
	fault   error
}

func Query(ctx context.Context, root string, by *Opener, question *query.Question, goes Going, tell func([]byte) error) error {
	if !question.NeedsState() && !goes.Follow && goes.Wait == nil {
		return fromLedger(ctx, root, question, tell)
	}
	began := time.Now()
	f, err := Read(root, by)
	if err != nil {
		return err
	}
	defer f.Close()
	rules, err := f.Book.Applied()
	if err != nil {
		return err
	}
	if _, err := f.Source(); err != nil {
		return err
	}
	ruled, err := f.readTo()
	if err != nil {
		return err
	}
	bells := []string{f.Store.bell}
	if question.AsksRest() {
		bells = append(bells, bellOf(f.Runtime("joined.json")))
	}
	stays := goes.Follow || goes.Wait != nil
	l := &listener{}
	if stays {
		if l, err = listen(bells...); err != nil {
			return fmt.Errorf("what changes here cannot be watched: %w", err)
		}
		defer l.Close()
	}
	q := &Inquiry{ctx: ctx, F: f, by: by, Store: &Bounded{Store: f.Store}, Rights: Rights{F: f}, rules: rules, ruled: ruled, telling: question.Tell(), tell: tell}
	if err := q.Meets(); err != nil {
		return err
	}
	shelf, err := q.opens(question.After, goes)
	if shelf != nil {
		defer shelf.Close()
	}
	if err != nil {
		return err
	}
	var end time.Time
	if goes.Wait != nil {
		end = began.Add(*goes.Wait)
	}
	if err := q.begins(question.After, goes.Wait != nil); err != nil {
		return err
	}
	if err := Ended(ctx); err != nil && !q.told {
		return err
	}
	for rang := true; ; {
		if question.After != nil || stays {
			if err := q.goesOn(rang); err != nil {
				return err
			}
		}
		if !goes.Follow && (q.told || !stays || !end.After(time.Now())) {
			if !q.told {
				return q.says(q.telling.At(q.now(time.Now())))
			}
			return nil
		}
		if rang, err = q.waits(ctx, l, end); err != nil || ctx.Err() != nil {
			return err
		}
	}
}

func WithoutState(root string) (f *Factory, last ledger.Event, applied engine.Applied, err error) {
	f, err = open(root, func(f *Factory, _ string) error {
		newest, err := f.Store.Newest(1)
		if err != nil {
			return err
		}
		if len(newest) == 0 {
			return ErrNothingApplied
		}
		last = newest[0]
		if applied, err = f.Store.Applied(last.Sequence); err == nil {
			_, err = sourceOf(applied)
		}
		return err
	})
	return f, last, applied, err
}

func fromLedger(ctx context.Context, root string, question *query.Question, tell func([]byte) error) error {
	f, last, applied, err := WithoutState(root)
	if err != nil {
		return err
	}
	defer f.Close()
	q := &Inquiry{ctx: ctx, F: f, Store: &Bounded{Store: f.Store, To: last.Sequence}, Rights: Rights{F: f}, telling: question.Tell(), tell: tell}
	if err := q.Meets(); err != nil {
		return err
	}
	all, err := q.Rights.all(applied)
	if err != nil {
		return err
	}
	reads := func(string) error { return nil }
	if !all {
		beside, err := OpenStoreAs(f.Runtime("ledger.db"), "ro")
		if err != nil {
			return err
		}
		defer beside.Close()
		known := map[string]error{}
		reads = func(item string) error {
			if may, ok := known[item]; ok {
				return may
			}
			raised, found, err := beside.Raised(item)
			if err != nil {
				q.fault = err
				return err
			}
			known[item] = q.Rights.may(applied, raised, found)
			return known[item]
		}
	}
	q.Facts = query.Facts{Event: last.Sequence, Hash: last.Hash, At: time.Now(), Applied: applied, Hosts: q.hosts, Events: q.events, Sorted: q.sorted, Reads: reads}
	return q.saysWhole(false)
}

func QueryServer(ctx context.Context, root string, question []byte, tell func([]byte) error) error {
	if _, err := query.ReadAsked(question); err != nil {
		return err
	}
	f, _, applied, err := WithoutState(root)
	if err != nil {
		return err
	}
	defer f.Close()
	r := &Rights{F: f}
	if all, err := r.all(applied); err != nil {
		return err
	} else if !all {
		if err := r.may(applied, engine.Raised{}, false); err != nil {
			return err
		}
	}
	j, err := f.Membership()
	if err != nil {
		return err
	}
	if j == nil {
		return errNotJoined
	}
	s, err := client.SignedIn(j.Server)
	if err != nil {
		return err
	}
	answer, err := s.Query(ctx, j.Name, question)
	if err != nil {
		return err
	}
	return tell(append(answer, '\n'))
}

func (f *Factory) readTo() (uint64, error) {
	f.keepState()
	if r := f.Reads; r.shelf != nil {
		r.shelf.Close()
	}
	f.Reads = nil
	return f.Store.Last()
}

func (q *Inquiry) opens(after *query.Mark, goes Going) (shelf *stateShelf, err error) {
	host, _ := os.Hostname()
	clock := func() time.Time { return q.At }
	uses := func() (why, err error) {
		last, err := q.Store.Last()
		if err != nil {
			return nil, err
		}
		q.At, q.Store.To = time.Now(), last
		if after != nil {
			if err := q.after(after, last); err != nil {
				return nil, err
			}
		}
		if goes.Follow {
			return errFollows, nil
		}
		s, why := OpenShelf(q.F.Runtime(StateFile))
		if why != nil {
			return why, nil
		}
		if why = q.Store.fits(s.StateHead, q.by.Form, q.Store.To); why != nil {
			s.Close()
			return why, nil
		}
		shelf = s
		q.Book, err = q.F.restored(q.Store, s, q.by, q.Store.To, host, clock)
		return nil, err
	}
	err = q.F.usesOrMakes(q.ctx, uses, func(why error) (err error) {
		if !goes.Follow {
			q.F.MadeAgain(q.by, q.Store.To, why)
		}
		q.Book, err = engine.Open(q.Store, host, clock)
		return err
	})
	q.F.Book = q.Book
	return shelf, err
}

func (q *Inquiry) after(after *query.Mark, last uint64) error {
	switch {
	case after.Hash != "" && !q.Store.Holds(after.Event, after.Hash):
		return nil
	case after.Event > last:
		return fmt.Errorf("the question goes on from event %d, and the last event is %d", after.Event, last)
	}
	q.Store.To, q.At = after.Event, after.At
	if after.At.IsZero() && after.Event != 0 {
		e, err := q.Store.One(after.Event - 1)
		if err != nil {
			return err
		}
		q.At, _ = time.Parse(time.RFC3339Nano, e.At)
	}
	if now := time.Now(); q.At.After(now) {
		q.At = now
	}
	return nil
}

func (q *Inquiry) begins(after *query.Mark, waits bool) error {
	if after != nil && after.Hash != "" && !q.Store.Holds(after.Event, after.Hash) {
		return q.anew(nil)
	}
	if err := q.Sees(); err != nil {
		return err
	}
	if after != nil {
		return q.telling.From(&q.Facts, after.Rest)
	}
	if waits {
		_, err := q.telling.Stands(&q.Facts)
		return err
	}
	return q.saysWhole(false)
}

func (q *Inquiry) Meets() error {
	j, err := q.F.Membership()
	if err != nil {
		return err
	}
	if q.hosts = nil; j != nil {
		q.hosts = j.Hosts
	}
	q.Facts.Hosts = q.hosts
	q.F.Role.Know(q.hosts)
	return nil
}

func (q *Inquiry) machine(worker string) string {
	if q.F.WorksAt(worker) == 0 {
		name, _ := os.Hostname()
		return name
	}
	return cloud.Called(q.Facts.State.Named(cmp.Or(q.F.NameOf(worker), worker)), q.hosts)
}

func (q *Inquiry) Sees() error {
	var applied engine.Applied
	var state engine.State
	q.Book.View(func(a engine.Applied, s engine.State) { applied, state = a, s })
	event, hash := q.Book.Head()
	rules := applied
	if event < q.ruled {
		rules = q.rules
	}
	all, err := q.Rights.all(rules)
	if err != nil {
		return err
	}
	q.Facts = query.Facts{Event: event, Hash: hash, At: q.At, Applied: applied, State: state, Hosts: q.hosts, Due: q.Book.Due, Item: q.Book.Item, Worker: q.machine, Events: q.events, Sorted: q.sorted,
		Reads: func(item string) error {
			if all {
				return nil
			}
			it := state.Items[item]
			if it == nil {
				return q.Rights.may(rules, engine.Raised{}, false)
			}
			return q.Rights.may(rules, it.Raised, true)
		}}
	return nil
}

func (q *Inquiry) now(at time.Time) *query.Facts {
	if at.After(q.At) {
		q.At = at
	}
	q.Facts.At = q.At
	return &q.Facts
}

func (q *Inquiry) events(span ledger.Span, each func(ledger.Event) bool) error {
	text, args := "SELECT event FROM events WHERE sequence >= ? AND sequence <= ?", []any{int64(span.From), int64(min(span.To, q.Store.To))}
	if span.Subject != "" {
		text, args = text+" AND json_extract(event, '$.Subject') = ?", append(args, span.Subject)
	}
	if text += " ORDER BY sequence"; span.Newest {
		text += " DESC"
	}
	var ended error
	err := q.Store.Each(func(e ledger.Event) bool {
		if ended = Ended(q.ctx); ended != nil {
			return false
		}
		return each(e) && q.fault == nil
	}, text, args...)
	return cmp.Or(q.fault, ended, err)
}

func (q *Inquiry) sorted(down []bool, fill func(add func(id int64, by []any) error) error, see func(id int64) (more bool, err error)) error {
	if err := sorted(down, fill, see); err != nil {
		return err
	}
	if !q.Store.Holds(q.Facts.Event, q.Facts.Hash) {
		return fmt.Errorf("the ledger changed while it was read: entry %d is no longer in it", q.Facts.Event)
	}
	return nil
}

type teller func([]byte) error

func (t teller) Write(text []byte) (int, error) { return len(text), t(text) }

func (q *Inquiry) saysWhole(anew bool) error {
	out := bufio.NewWriterSize(teller(q.tell), 64<<10)
	if err := q.telling.Whole(&q.Facts, anew, out); err != nil {
		return err
	}
	if err := Ended(q.ctx); err != nil {
		return err
	}
	q.told = true
	return out.Flush()
}

func (q *Inquiry) says(line query.Line) error {
	if err := Ended(q.ctx); err != nil && !q.told {
		return err
	}
	text, err := line.JSON()
	if err != nil {
		return err
	}
	q.told = true
	return q.tell(text)
}

func (q *Inquiry) changes(line query.Line, changed bool, err error) error {
	if err != nil || !changed {
		return err
	}
	return q.says(line)
}

func (q *Inquiry) goesOn(rang bool) error {
	if rang {
		if err := q.Meets(); err != nil {
			return err
		}
		if err := q.steps(); err != nil {
			return err
		}
	}
	if err := q.turnsUntil(time.Now()); err != nil {
		return err
	}
	return q.changes(q.telling.Rest(q.now(time.Now())))
}

func (q *Inquiry) steps() error {
	event, hash := q.Book.Head()
	if event != 0 && !q.Store.Holds(event, hash) {
		return q.anew(engine.Unfit{Why: fmt.Errorf("entry %d, which was read before, is no longer in it", event)})
	}
	fresh, err := q.Store.Store.Read(event)
	if err != nil {
		return err
	}
	q.Store.fresh = fresh
	defer func() { q.Store.fresh = nil }()
	for _, e := range fresh {
		at, _ := time.Parse(time.RFC3339Nano, e.At)
		if now := time.Now(); at.After(now) {
			at = now
		}
		if err := q.turnsUntil(at); err != nil {
			return err
		}
		q.now(at)
		q.Store.To = e.Sequence
		if err := q.Book.Follow(); err != nil {
			return q.anew(engine.Unfit{Why: err})
		}
		if err := q.Sees(); err != nil {
			return err
		}
		q.Facts.Fresh = []ledger.Event{e}
		if err := q.changes(q.telling.Changes(&q.Facts)); err != nil {
			return err
		}
		q.Facts.Fresh = nil
	}
	return nil
}

func (q *Inquiry) turnsUntil(end time.Time) error {
	for turn := q.telling.Turn(); !turn.IsZero() && !turn.After(end); turn = q.telling.Turn() {
		if err := q.changes(q.telling.Changes(q.now(turn))); err != nil {
			return err
		}
	}
	return nil
}

func (q *Inquiry) anew(why error) (err error) {
	if q.Store.To, err = q.Store.Last(); err != nil {
		return err
	}
	q.F.MadeAgain(q.by, q.Store.To, why)
	q.Store.fresh, q.ruled = nil, 0
	q.now(time.Now())
	done, err := q.F.TakesTurn(q.ctx)
	if err != nil {
		return err
	}
	err = q.Book.Restart()
	done()
	if err != nil {
		return err
	}
	if err := q.Sees(); err != nil {
		return err
	}
	return q.saysWhole(true)
}

func (q *Inquiry) waits(ctx context.Context, l *listener, end time.Time) (rang bool, err error) {
	next := end
	for _, turn := range []time.Time{q.telling.Turn(), q.telling.RestTurn()} {
		if !turn.IsZero() && (next.IsZero() || turn.Before(next)) {
			next = turn
		}
	}
	var over <-chan time.Time
	if !next.IsZero() {
		timer := time.NewTimer(time.Until(next))
		defer timer.Stop()
		over = timer.C
	}
	select {
	case <-ctx.Done():
		return false, nil
	case <-over:
		return false, nil
	case _, more := <-l.rings:
		if !more {
			return false, errors.New("what changes here can no longer be watched")
		}
		return true, nil
	}
}
