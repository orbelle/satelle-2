package host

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

type bounded struct {
	*Store
	to    uint64
	fresh []ledger.Event
}

func (b *bounded) Append([]ledger.Event) error { return errOnlyReads }

func (b *bounded) Read(after uint64) ([]ledger.Event, error) {
	if after >= b.to {
		return nil, nil
	}
	if len(b.fresh) != 0 && b.fresh[0].Sequence <= after+1 {
		return b.fresh[after+1-b.fresh[0].Sequence : b.to+1-b.fresh[0].Sequence], nil
	}
	return b.query("SELECT event FROM events WHERE sequence > ? AND sequence <= ? ORDER BY sequence", int64(after), int64(b.to))
}

type inquiry struct {
	ctx     context.Context
	f       *Factory
	by      *Opener
	store   *bounded
	book    *engine.Book
	at      time.Time
	rights  rights
	hosts   []cloud.Host
	rules   engine.Applied
	ruled   uint64
	facts   query.Facts
	telling *query.Telling
	tell    func([]byte) error
	told    bool
	fault   error
}

func Query(ctx context.Context, root string, by *Opener, question *query.Question, goes Going, tell func([]byte) error) error {
	err := fromHere(ctx, root, by, question, goes, tell)
	var lacks NotWhole
	switch {
	case !errors.As(err, &lacks):
		return err
	case question.After != nil || goes.Follow || goes.Wait != nil:
		lacks.What = "a question that goes on from an earlier answer, or with --follow or --wait,"
		return lacks
	}
	return queryPulled(ctx, root, question, tell)
}

func fromHere(ctx context.Context, root string, by *Opener, question *query.Question, goes Going, tell func([]byte) error) error {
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
	if _, err := f.source(); err != nil {
		return err
	}
	ruled, err := f.readTo()
	if err != nil {
		return err
	}
	bells := []string{f.store.bell}
	if question.AsksRest() {
		bells = append(bells, bellOf(f.runtime("joined.json")))
	}
	stays := goes.Follow || goes.Wait != nil
	l := &listener{}
	if stays {
		if l, err = listen(bells...); err != nil {
			return fmt.Errorf("what changes here cannot be watched: %w", err)
		}
		defer l.Close()
	}
	q := &inquiry{ctx: ctx, f: f, by: by, store: &bounded{Store: f.store}, rights: rights{f: f}, rules: rules, ruled: ruled, telling: question.Tell(), tell: tell}
	if err := q.meets(); err != nil {
		return err
	}
	shelf, err := q.opens(question.After, goes)
	if shelf != nil {
		defer shelf.close()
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

func withoutState(root string) (f *Factory, last ledger.Event, applied engine.Applied, err error) {
	f, err = open(root, func(f *Factory, _ string) error {
		newest, err := f.store.newest(1)
		if err != nil {
			return err
		}
		if len(newest) == 0 {
			return errNothingApplied
		}
		last = newest[0]
		if applied, err = f.store.applied(last.Sequence); err == nil {
			_, err = sourceOf(applied)
		}
		return err
	})
	return f, last, applied, err
}

func fromLedger(ctx context.Context, root string, question *query.Question, tell func([]byte) error) error {
	f, last, applied, err := withoutState(root)
	if err != nil {
		return err
	}
	defer f.Close()
	q := &inquiry{ctx: ctx, f: f, store: &bounded{Store: f.store, to: last.Sequence}, rights: rights{f: f}, telling: question.Tell(), tell: tell}
	if err := q.meets(); err != nil {
		return err
	}
	all, err := q.rights.all(applied)
	if err != nil {
		return err
	}
	reads := func(string) error { return nil }
	if !all {
		beside, err := openStore(f.runtime("ledger.db"), "ro")
		if err != nil {
			return err
		}
		defer beside.Close()
		known := map[string]error{}
		reads = func(item string) error {
			if may, ok := known[item]; ok {
				return may
			}
			raised, found, err := beside.raised(item)
			if err != nil {
				q.fault = err
				return err
			}
			known[item] = q.rights.may(applied, raised, found)
			return known[item]
		}
	}
	q.facts = query.Facts{Event: last.Sequence, Hash: last.Hash, At: time.Now(), Applied: applied, Hosts: q.hosts, Events: q.events, Sorted: q.sorted, Reads: reads}
	return q.saysWhole(false)
}

func QueryServer(ctx context.Context, root string, question []byte, tell func([]byte) error) error {
	if _, err := query.ReadAsked(question); err != nil {
		return err
	}
	f, _, applied, err := withoutState(root)
	if errors.As(err, new(NotWhole)) {
		if f, err = Pull(ctx, root, nil); err == nil {
			applied = f.pull.book.Applied
		}
	}
	if err != nil {
		return err
	}
	defer f.Close()
	r := &rights{f: f}
	if all, err := r.all(applied); err != nil {
		return err
	} else if !all {
		if err := r.may(applied, engine.Raised{}, false); err != nil {
			return err
		}
	}
	j, err := f.joined()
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
	if r := f.reads; r.shelf != nil {
		r.shelf.close()
	}
	f.reads = nil
	return f.store.last()
}

func (q *inquiry) opens(after *query.Mark, goes Going) (shelf *stateShelf, err error) {
	host, _ := os.Hostname()
	clock := func() time.Time { return q.at }
	uses := func() (why, err error) {
		last, err := q.store.last()
		if err != nil {
			return nil, err
		}
		q.at, q.store.to = time.Now(), last
		if after != nil {
			if err := q.after(after, last); err != nil {
				return nil, err
			}
		}
		if goes.Follow {
			return errFollows, nil
		}
		s, why := openShelf(q.f.runtime(stateFile))
		if why != nil {
			return why, nil
		}
		if why = q.store.fits(s.stateHead, q.by.Form, q.store.to); why != nil {
			s.close()
			return why, nil
		}
		shelf = s
		q.book, err = q.f.restored(q.store, s, q.by, q.store.to, host, clock)
		return nil, err
	}
	err = q.f.usesOrMakes(q.ctx, uses, func(why error) (err error) {
		if !goes.Follow {
			q.f.madeAgain(q.by, q.store.to, why)
		}
		q.book, err = engine.Open(q.store, host, clock)
		return err
	})
	q.f.Book = q.book
	return shelf, err
}

func (q *inquiry) after(after *query.Mark, last uint64) error {
	switch {
	case after.Hash != "" && !q.store.holds(after.Event, after.Hash):
		return nil
	case after.Event > last:
		return fmt.Errorf("the question goes on from event %d, and the last event is %d", after.Event, last)
	}
	q.store.to, q.at = after.Event, after.At
	if after.At.IsZero() && after.Event != 0 {
		e, err := q.store.one(after.Event - 1)
		if err != nil {
			return err
		}
		q.at, _ = time.Parse(time.RFC3339Nano, e.At)
	}
	if now := time.Now(); q.at.After(now) {
		q.at = now
	}
	return nil
}

func (q *inquiry) begins(after *query.Mark, waits bool) error {
	if after != nil && after.Hash != "" && !q.store.holds(after.Event, after.Hash) {
		return q.anew(nil)
	}
	if err := q.sees(); err != nil {
		return err
	}
	if after != nil {
		return q.telling.From(&q.facts, after.Rest)
	}
	if waits {
		_, err := q.telling.Stands(&q.facts)
		return err
	}
	return q.saysWhole(false)
}

func (q *inquiry) meets() error {
	j, err := q.f.joined()
	if err != nil {
		return err
	}
	if q.hosts = nil; j != nil {
		q.hosts = j.Hosts
	}
	q.facts.Hosts = q.hosts
	q.f.role.know(q.hosts)
	return nil
}

func (q *inquiry) machine(worker string) string {
	if q.f.worksAt(worker) == 0 {
		name, _ := os.Hostname()
		return name
	}
	return cloud.Called(q.facts.State.Named(cmp.Or(q.f.named(worker), worker)), q.hosts)
}

func (q *inquiry) sees() error {
	var applied engine.Applied
	var state engine.State
	q.book.View(func(a engine.Applied, s engine.State) { applied, state = a, s })
	event, hash := q.book.Head()
	rules := applied
	if event < q.ruled {
		rules = q.rules
	}
	all, err := q.rights.all(rules)
	if err != nil {
		return err
	}
	q.facts = query.Facts{Event: event, Hash: hash, At: q.at, Applied: applied, State: state, Hosts: q.hosts, Due: q.book.Due, Item: q.book.Item, Worker: q.machine, Events: q.events, Sorted: q.sorted,
		Reads: func(item string) error {
			if all {
				return nil
			}
			it := state.Items[item]
			if it == nil {
				return q.rights.may(rules, engine.Raised{}, false)
			}
			return q.rights.may(rules, it.Raised, true)
		}}
	return nil
}

func (q *inquiry) now(at time.Time) *query.Facts {
	if at.After(q.at) {
		q.at = at
	}
	q.facts.At = q.at
	return &q.facts
}

func (q *inquiry) events(span ledger.Span, each func(ledger.Event) bool) error {
	text, args := "SELECT event FROM events WHERE sequence >= ? AND sequence <= ?", []any{int64(span.From), int64(min(span.To, q.store.to))}
	if span.Subject != "" {
		text, args = text+" AND json_extract(event, '$.Subject') = ?", append(args, span.Subject)
	}
	if text += " ORDER BY sequence"; span.Newest {
		text += " DESC"
	}
	var ended error
	err := q.store.each(func(e ledger.Event) bool {
		if ended = Ended(q.ctx); ended != nil {
			return false
		}
		return each(e) && q.fault == nil
	}, text, args...)
	return cmp.Or(q.fault, ended, err)
}

func (q *inquiry) sorted(down []bool, fill func(add func(id int64, by []any) error) error, see func(id int64) (more bool, err error)) error {
	if err := sorted(down, fill, see); err != nil {
		return err
	}
	if !q.store.holds(q.facts.Event, q.facts.Hash) {
		return fmt.Errorf("the ledger changed while it was read: entry %d is no longer in it", q.facts.Event)
	}
	return nil
}

type teller func([]byte) error

func (t teller) Write(text []byte) (int, error) { return len(text), t(text) }

func (q *inquiry) saysWhole(anew bool) error {
	out := bufio.NewWriterSize(teller(q.tell), 64<<10)
	if err := q.telling.Whole(&q.facts, anew, out); err != nil {
		return err
	}
	if err := Ended(q.ctx); err != nil {
		return err
	}
	q.told = true
	return out.Flush()
}

func (q *inquiry) says(line query.Line) error {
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

func (q *inquiry) changes(line query.Line, changed bool, err error) error {
	if err != nil || !changed {
		return err
	}
	return q.says(line)
}

func (q *inquiry) goesOn(rang bool) error {
	if rang {
		if err := q.meets(); err != nil {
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

func (q *inquiry) steps() error {
	event, hash := q.book.Head()
	if event != 0 && !q.store.holds(event, hash) {
		return q.anew(engine.Unfit{Why: fmt.Errorf("entry %d, which was read before, is no longer in it", event)})
	}
	fresh, err := q.store.Store.Read(event)
	if err != nil {
		return err
	}
	q.store.fresh = fresh
	defer func() { q.store.fresh = nil }()
	for _, e := range fresh {
		at, _ := time.Parse(time.RFC3339Nano, e.At)
		if now := time.Now(); at.After(now) {
			at = now
		}
		if err := q.turnsUntil(at); err != nil {
			return err
		}
		q.now(at)
		q.store.to = e.Sequence
		if err := q.book.Follow(); err != nil {
			return q.anew(engine.Unfit{Why: err})
		}
		if err := q.sees(); err != nil {
			return err
		}
		q.facts.Fresh = []ledger.Event{e}
		if err := q.changes(q.telling.Changes(&q.facts)); err != nil {
			return err
		}
		q.facts.Fresh = nil
	}
	return nil
}

func (q *inquiry) turnsUntil(end time.Time) error {
	for turn := q.telling.Turn(); !turn.IsZero() && !turn.After(end); turn = q.telling.Turn() {
		if err := q.changes(q.telling.Changes(q.now(turn))); err != nil {
			return err
		}
	}
	return nil
}

func (q *inquiry) anew(why error) (err error) {
	if q.store.to, err = q.store.last(); err != nil {
		return err
	}
	q.f.madeAgain(q.by, q.store.to, why)
	q.store.fresh, q.ruled = nil, 0
	q.now(time.Now())
	done, err := q.f.takesTurn(q.ctx)
	if err != nil {
		return err
	}
	err = q.book.Restart()
	done()
	if err != nil {
		return err
	}
	if err := q.sees(); err != nil {
		return err
	}
	return q.saysWhole(true)
}

func (q *inquiry) waits(ctx context.Context, l *listener, end time.Time) (rang bool, err error) {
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
