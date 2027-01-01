package pages

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	flat "github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	shape = 2

	patient = time.Second
	begins  = 100
	far     = 10 * batch
	round   = time.Second
	disused = 24 * time.Hour
)

var states = []any{engine.Item{}, engine.Set{}, engine.Applied{}, engine.State{}, side{}, aside{}, trouble{}, engine.Stray{}, ledger.Event{}, numbers{}, []stay{}}

var ofForm = sync.OnceValue(func() string {
	return formsOf(states...)
})

func formsOf(all ...any) string {
	var forms strings.Builder
	for _, v := range all {
		forms.WriteString(flat.Form(v))
	}
	sum := sha256.Sum256([]byte(forms.String()))
	return fmt.Sprintf("%d-%s", shape, hex.EncodeToString(sum[:8]))
}

func layout() *flat.Layout { return flat.LayoutOf(append(engine.Shelved(), states...)...) }

func (h *Pages) form() string { return ofForm() + h.site.Form }

type side struct {
	log     []noted
	judges  map[string]judge
	ways    []visit
	stays   []stay
	runs    []string
	carried []string
	trail   *engine.Trail
	proven  []check
	facts   facts
}

type aside struct{ Last, Since, Until time.Time }

type opened func() ([]store.StateRow, error)

type stock struct {
	*store.State
	open  opened
	rows  map[string]store.StateRow
	sides map[string]*side
	held  map[string]bool
	err   error
}

func (o *stock) failed(err error) error {
	if err != nil && !errors.Is(err, cloud.ErrNotFound) {
		o.err = cmp.Or(o.err, err)
	}
	return err
}

func (o *stock) Read(data []byte, into any) error { return o.Layout.Read(data, into) }

func (o *stock) Head() (uint64, string) { return o.State.Sequence, o.State.Hash }

func (o *stock) given(rows []store.StateRow, err error) ([]engine.ShelfRow, error) {
	if err != nil {
		return nil, o.failed(err)
	}
	var all []engine.ShelfRow
	for _, r := range rows {
		if !r.Small {
			if err := o.takes(r); err != nil {
				return nil, err
			}
		}
		all = append(all, engine.ShelfRow{ID: r.ID, Small: r.Small, Data: r.Data})
	}
	return all, nil
}

func (o *stock) takes(r store.StateRow) error {
	s := &side{}
	if err := o.Read(r.Side, s); err != nil {
		return err
	}
	o.sides[r.ID] = s
	return nil
}

func (o *stock) Rows() ([]engine.ShelfRow, error) {
	rows, err := o.open()
	for _, r := range rows {
		o.held[r.ID] = true
	}
	return o.given(rows, err)
}

func (o *stock) Row(id string) ([]byte, bool, error) {
	rows, err := o.State.Small([]string{id})
	if err != nil || len(rows) == 0 {
		return nil, false, o.failed(err)
	}
	return rows[0].Data, true, nil
}

func (o *stock) wants(ids []string) error {
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return o.sides[id] != nil || o.rows[id].ID != "" })
	if len(ids) == 0 {
		return nil
	}
	rows, err := o.State.Whole(ids)
	for _, r := range rows {
		o.rows[r.ID] = r
	}
	return o.failed(err)
}

func (o *stock) Item(id string) ([]byte, error) {
	if err := o.wants([]string{id}); err != nil {
		return nil, err
	}
	r, ok := o.rows[id]
	if !ok {
		return nil, cloud.ErrNotFound
	}
	delete(o.rows, id)
	return r.Data, o.takes(r)
}

func (o *stock) Set(version string) ([]byte, error) {
	data, err := o.State.Set(version)
	return data, o.failed(err)
}

func (o *stock) Act(act string) (subject string, sequence uint64, found bool, err error) {
	rows, err := o.State.Acts([]string{act})
	if err != nil || len(rows) == 0 {
		return "", 0, false, o.failed(err)
	}
	var e ledger.Event
	err = o.Read(rows[0].Body, &e)
	return e.Subject, e.Sequence, err == nil, err
}

func (o *stock) Small(ids []string) ([]engine.ShelfRow, error) { return o.given(o.State.Small(ids)) }

func (o *stock) Ended(since time.Time) ([]engine.ShelfRow, error) {
	return o.given(o.State.Ended(since))
}

func (k *kept) opens(o *store.State, open opened) (err error) {
	k.stock = &stock{State: o, open: open, rows: map[string]store.StateRow{}, sides: map[string]*side{}, held: map[string]bool{}}
	k.head = o.Sequence
	if k.book, err = engine.Resume(k, k.stock, "", time.Now); err != nil {
		return err
	}
	k.sees()
	if len(o.Aside) != 0 {
		var a aside
		if err := k.stock.Read(o.Aside, &a); err != nil {
			return err
		}
		k.last, k.since, k.until = a.Last, a.Since, a.Until
	}
	k.troubling()
	return k.broke
}

func (k *kept) troubling() {
	var ids []uint64
	for _, t := range k.state.Troubles {
		ids = append(ids, t.ID)
	}
	k.troublesOf(ids...)
	for _, t := range k.state.Troubles {
		if at := k.troubles[t.ID]; at != nil {
			at.Trouble = t
		}
	}
}

func (k *kept) sees() {
	members, out := k.applied.Members, k.applied.Out
	k.book.View(func(applied engine.Applied, state engine.State) { k.applied, k.state = applied, state })
	if k.crewed {
		k.applied.Members, k.applied.Out = members, out
	}
}

func (k *kept) fails(err error) {
	if err != nil && !errors.Is(err, cloud.ErrNotFound) {
		k.broke = cmp.Or(k.broke, err)
	}
}

func (k *kept) meets(ids ...string) {
	if k.stock == nil {
		return
	}
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return k.state.Items[id] != nil })
	if len(ids) != 0 {
		k.fails(k.book.Meets(false, ids...))
		k.sees()
	}
}

func (k *kept) items(ids ...string) (all []*engine.Item) {
	if k.stock != nil {
		some := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == "" || k.stock.sides[id] != nil })
		if len(some) != 0 {
			if k.live == nil {
				k.meets(some...)
				some = slices.DeleteFunc(some, func(id string) bool { return k.state.Items[id] == nil || k.born[id] })
				k.fails(k.stock.wants(some))
			}
			k.fails(k.book.Meets(true, some...))
			k.fails(k.book.Refers(some...))
			k.sees()
		}
	}
	for _, id := range ids {
		if it := k.state.Items[id]; it != nil {
			all = append(all, it)
		}
	}
	return all
}

func (k *kept) meetsEnded(talks bool) {
	if talks {
		ids, err := k.stock.Talking()
		k.fails(err)
		k.items(ids...)
		return
	}
	rows, err := k.stock.given(k.stock.Every())
	k.fails(err)
	k.fails(k.book.MeetsAll(rows))
	k.sees()
}

func (k *kept) item(id string) *engine.Item {
	if all := k.items(id); len(all) != 0 {
		return all[0]
	}
	return nil
}

func (k *kept) small(id string) *engine.Item {
	k.meets(id)
	return k.state.Items[id]
}

func (k *kept) side(id string) *side {
	k.item(id)
	s := k.stock.sides[id]
	if s == nil {
		s = &side{judges: map[string]judge{}, facts: newFacts()}
		k.stock.sides[id] = s
	}
	return s
}

func (k *kept) troublesOf(ids ...uint64) {
	ids = slices.DeleteFunc(slices.Clone(ids), func(id uint64) bool { return k.troubles[id] != nil })
	if len(ids) == 0 {
		return
	}
	if k.live != nil {
		for _, t := range k.state.Troubles {
			if slices.Contains(ids, t.ID) {
				k.troubles[t.ID] = &trouble{Trouble: t, since: t.ID}
				if turns := k.live.Turns; turns != nil {
					k.troubles[t.ID].since = max(t.ID, turns.Of[t.ID])
				}
			}
		}
		return
	}
	bodies, err := k.stock.State.Troubles(ids)
	k.fails(err)
	for _, body := range bodies {
		k.keepsTrouble(body)
	}
}

func (k *kept) keepsTrouble(body []byte) *trouble {
	t := &trouble{}
	k.fails(k.stock.Read(body, t))
	if k.troubles[t.ID] == nil {
		k.troubles[t.ID] = t
	}
	return k.troubles[t.ID]
}

func (k *kept) troubleOf(id uint64) *trouble {
	k.troublesOf(id)
	return k.troubles[id]
}

func settling(acts []cloud.Act) (all []string) {
	for _, a := range acts {
		all = append(all, a.ID, cloud.BackOf(a.ID), a.To)
		for i := range a.Attachments {
			all = append(all, cloud.DetachOf(a.ID, i+1))
		}
	}
	return slices.DeleteFunc(all, func(id string) bool { return !cloud.ActID(id) })
}

func (k *kept) knows(acts []cloud.Act, more ...string) {
	more = append(more, settling(acts)...)
	more = slices.DeleteFunc(more, func(id string) bool { _, known := k.acts[id]; return known || !cloud.ActID(id) })
	if len(more) == 0 {
		return
	}
	if k.live != nil {
		settled, err := k.live.Settled(more)
		k.fails(err)
		maps.Copy(k.acts, settled)
		return
	}
	rows, err := k.stock.State.Acts(more)
	k.fails(err)
	for _, r := range rows {
		var e ledger.Event
		k.fails(k.stock.Read(r.Body, &e))
		k.acts[r.ID] = e
	}
}

func (k *kept) settled(act string) ledger.Event {
	k.knows(nil, act)
	return k.acts[act]
}

func (k *kept) strays(since time.Time) (all []engine.Stray) {
	bodies, err := k.stock.State.Strays(since)
	k.fails(err)
	for _, body := range bodies {
		var s engine.Stray
		k.fails(k.stock.Read(body, &s))
		all = append(all, s)
	}
	return all
}

func (k *kept) folds(o *store.State, open opened, events []ledger.Event, rest func()) (n int, fault, err error) {
	if err := k.opens(o, open); err != nil {
		return 0, nil, err
	}
	var ids []string
	for _, e := range events {
		ids = append(append(ids, e.Subject), taken(e)...)
	}
	k.items(ids...)
	for i, e := range events {
		rest()
		if err := k.take(e); err != nil {
			if of := cmp.Or(k.stock.err, k.broke); of != nil {
				return i, nil, of
			}
			if errors.Is(err, flat.ErrDamaged) {
				return i, nil, err
			}
			return i, err, nil
		}
	}
	return len(events), nil, nil
}

func (h *Pages) forwards(o *store.State, pace *pace, most int) (k *kept, n int, err error) {
	if h.stays(o) {
		return nil, 0, nil
	}
	events, err := o.Events(most)
	if err != nil || len(events) == 0 {
		return nil, 0, err
	}
	rest := func() {
		if len(events) == most {
			pace.rest()
		}
	}
	open := sync.OnceValues(o.Held)
	k = newKept(h.source.Around(o).Called())
	n, fault, err := k.folds(o, open, events, rest)
	if err != nil {
		return nil, 0, err
	}
	if fault != nil && n != 0 {
		k = newKept(h.source.Around(o).Called())
		if _, again, err := k.folds(o, open, events[:n], rest); err != nil || again != nil {
			return nil, 0, cmp.Or(err, again)
		}
	}
	change := store.StateChange{StateHead: o.StateHead}
	if n != 0 {
		if change, err = k.changes(o); err != nil {
			return nil, 0, err
		}
	}
	if fault != nil {
		former, err := o.Former()
		if err != nil {
			return nil, 0, err
		}
		change.Stopped, change.Fault, change.Program = events[n].Sequence, fault.Error(), h.site.Version
		change.Made = change.Made || former == nil
	}
	rest()
	if err := o.Write(change); err != nil {
		return nil, n, err
	}
	if o.StateHead = change.StateHead; n == 0 {
		k = nil
	}
	return k, n, nil
}

func (h *Pages) stays(o *store.State) bool {
	return o.Stopped == o.Sequence+1 && o.Program == h.site.Version && !o.Remake
}

func (h *Pages) late(o *store.State) bool { return o.Remake || o.Sequence < o.Head && !h.stays(o) }

func (h *Pages) forward(o *store.State, wait time.Duration, pace *pace, most int, named ...string) (n int, shown bool, err error) {
	why := ""
	_, err = o.Forward(wait, func(o *store.State) error {
		k, folded, err := h.forwards(o, pace, most)
		if n = folded; err != nil || h.late(o) || !o.Made || o.Ready {
			return err
		}
		switch {
		case o.Counted != o.Sequence:
			why = byEvents
		case len(named) != 0 || !h.fits(o):
			why = byOther
		default:
			return nil
		}
		s, err := h.worksOut(o, k, named)
		if err != nil {
			return err
		}
		return o.Show(s)
	})
	if errors.Is(err, flat.ErrDamaged) {
		return 0, false, o.MakeAgain()
	}
	if err != nil {
		return n, false, err
	}
	h.site.folded(n)
	if why != "" {
		h.site.shown(why)
	}
	return n, why != "", nil
}

func (k *kept) changes(o *store.State) (c store.StateChange, err error) {
	kept, err := k.book.Keep()
	if err != nil {
		return c, err
	}
	c.StateHead = store.StateHead{Sequence: kept.Sequence, Hash: kept.Hash, Made: o.Made || kept.Sequence >= o.Head}
	c.Rest = kept.Rest
	if c.Aside, err = flat.Write(aside{k.last, k.since, k.until}); err != nil {
		return c, err
	}
	c.Sets, c.Acts = kept.Sets, map[string][]byte{}
	k.sees()
	for _, row := range kept.Items {
		it, err := k.rowed(row)
		if err != nil {
			return c, err
		}
		c.Items = append(c.Items, it)
		if delete(k.stock.held, it.ID); it.Held {
			k.stock.held[it.ID] = true
		}
	}
	for id := range k.wrote.acts {
		if c.Acts[id], err = flat.Write(k.acts[id]); err != nil {
			return c, err
		}
	}
	for id, there := range k.wrote.troubles {
		t := k.troubles[id]
		if !there {
			continue
		}
		body, err := flat.Write(*t)
		if err != nil {
			return c, err
		}
		c.Troubles = append(c.Troubles, store.StateTrouble{ID: id, Ended: t.ended, Body: body})
	}
	for _, s := range k.wrote.strays {
		body, err := flat.Write(*s)
		if err != nil {
			return c, err
		}
		c.Strays = append(c.Strays, store.StateStray{Event: s.Event, Reached: s.Reached, Body: body})
	}
	return c, k.broke
}

func (k *kept) rowed(row engine.KeptItem) (r store.StateItem, err error) {
	it, s := k.state.Items[row.ID], k.side(row.ID)
	r = store.StateItem{ID: row.ID, Place: row.Place, Held: row.Held, Small: row.Small, Brief: row.Row, Body: row.Whole,
		Ended: it.Ended, Seq: row.End, Entered: it.Entered, Raised: it.Raised.At, First: it.First,
		Work: aStory(it), Task: it.IsTask(), Nothing: it.Run.Nothing(), Finished: it.Finished(),
		Title: it.Title, Stands: it.Step, Flow: it.Workflow, Category: it.Category, Repository: it.Repository, Source: strings.ToLower(from(it)), Words: k.words(it),
		Talks: len(it.Messages)+len(it.Wishes) != 0, Homes: s.runs, Tags: it.Tags, Writers: it.Contributors()}
	kept := *s
	if s.trail != nil {
		trail := *s.trail
		trail.Applied = engine.Applied{}
		kept.trail = &trail
		r.Breached = len(k.breaches(it)) != 0
	}
	if r.Side, err = flat.Write(kept); err == nil {
		r.Stays, err = flat.Write(s.stays)
	}
	if n := len(s.stays); n != 0 {
		r.Stood = s.stays[n-1].at
	}
	if it.Ended && it.Entered.After(r.Stood) {
		r.Stood = it.Entered
	}
	if n := len(s.proven); n != 0 {
		r.Checked = s.proven[n-1].at
	}
	if r.Lands = len(s.runs) != 0; !it.IsTask() {
		for _, step := range k.workflow(it).Steps {
			r.Lands = r.Lands || step.Queue != ""
		}
	}
	if len(r.Homes) == 0 {
		r.Homes = k.homesOf(it.Repository, it.Carries)
	}
	if len(r.Homes) == 0 {
		r.Homes = []string{""}
	}
	if it.Run != nil && !it.Run.Ended.IsZero() {
		r.Schedule = it.Run.Schedule
	}
	if it.Alerts != nil && !it.Alerts.Question && it.Trial == nil {
		r.Alert = store.AlertKey(it.Raised.By, it.Alerts.Mark, it.Alerts.Notice)
	}
	for _, name := range []string{it.Raised.By, it.Raised.For} {
		if it.RaisedBy(name) && !slices.Contains(r.People, name) {
			r.People = append(r.People, name)
		}
	}
	for i, v := range s.ways {
		if !v.Skipped && (i == 0 || s.ways[i-1].Step != v.Step) && !slices.Contains(r.Visited, v.Step) {
			r.Visited = append(r.Visited, v.Step)
		}
	}
	return r, err
}

type numbers struct {
	Last  time.Time
	Rows  []measure
	Waits int
	Needs int
	Clear []uint64
	Ends  []time.Time
	Word  string
}

type Works interface {
	Behind(ctx context.Context, form, program string, factories ...int64) ([]store.Behind, error)
	StateOf(ctx context.Context, factory int64, form string) (*store.State, error)
	DropStates(ctx context.Context, form string, old time.Duration) error
	Unname(ctx context.Context) error
	KeepForm(ctx context.Context, form string, layout *flat.Layout) error
	Unfilled(ctx context.Context) ([]store.Unfilled, error)
	Fill(ctx context.Context, factory int64, form string, part func(o *store.State) (store.FillPart, error), rest func()) error
	Mend(ctx context.Context, factory int64) (more bool, err error)
	Turn(ctx context.Context, factory int64, turns *engine.Turns) error
}

func (h *Pages) Run(ctx context.Context, of Works, fails func(error)) {
	said := ""
	each := time.NewTicker(round)
	defer each.Stop()
	dropped, unnamed := time.Time{}, time.Time{}
	for {
		var more bool
		var err error
		if time.Since(unnamed) > time.Hour {
			unnamed, err = time.Now(), of.Unname(ctx)
		}
		if err == nil {
			more, err = h.Round(ctx, of, true)
		}
		if err == nil && time.Since(dropped) > time.Hour {
			dropped, err = time.Now(), of.DropStates(ctx, h.form(), disused)
		}
		if err != nil && ctx.Err() == nil && err.Error() != said {
			fails(err)
		}
		if said = ""; err != nil {
			said = err.Error()
		}
		if more && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-each.C:
		}
	}
}

func (h *Pages) Round(ctx context.Context, of Works, rests bool) (more bool, err error) {
	if !h.described.Load() {
		if err := of.KeepForm(ctx, h.form(), layout()); err != nil {
			return false, err
		}
		h.described.Store(true)
	}
	all, err := of.Behind(ctx, h.form(), h.site.Version)
	if err != nil {
		return false, err
	}
	for _, b := range all {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		late, fault := h.works(ctx, of, b, rests)
		more, err = more || late, cmp.Or(err, fault)
	}
	unfilled, fault := of.Unfilled(ctx)
	err = cmp.Or(err, fault)
	for _, u := range unfilled {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		late, fault := h.livens(ctx, of, u, rests)
		more, err = more || late, cmp.Or(err, fault)
	}
	return more, err
}

func (h *Pages) works(ctx context.Context, of Works, b store.Behind, rests bool) (more bool, err error) {
	pace := &pace{ctx: ctx, from: time.Now(), awake: !rests}
	defer pace.rest()
	if b.Sequence >= b.Head && (!b.Made || b.Ready || b.Counted && b.Digest == h.digest(b.Now) && time.Now().Before(b.Until)) {
		return false, nil
	}
	o, err := of.StateOf(ctx, b.Factory, h.form())
	if err != nil {
		return false, err
	}
	o.Close()
	n, _, err := h.forward(o, 0, pace, batch)
	return n == batch, err
}

func (k *kept) counts(now time.Time) numbers {
	n := numbers{Last: k.last, Needs: k.status.Needs()}
	needs := k.demands().entries
	n.Waits = k.persons(needs)
	for _, e := range needs {
		if t := e.trouble; t != nil && t.Kind == engine.KindLimit && !t.Asked() && k.turn(e) == engine.Operator {
			n.Clear = append(n.Clear, t.since)
		}
	}
	n.Rows = k.measures(n.Waits)
	n.Ends, n.Word = k.ended(now)
	return n
}

func (n numbers) of(cleared []uint64) numbers {
	for _, since := range n.Clear {
		if slices.Contains(cleared, since) {
			n.Waits--
		}
	}
	n.Rows = slices.Clone(n.Rows)
	for i := range n.Rows {
		if n.Rows[i].Label == needsPerson {
			n.Rows[i] = needing(n.Rows[i].Href, n.Waits)
		}
	}
	return n
}

func (h *Pages) numbers(ctx context.Context) (map[string]counted, error) {
	stamps, all, err := h.stamps(ctx)
	if err != nil {
		return nil, err
	}
	of := h.counted(ctx, all)
	for _, s := range stamps {
		if s.Ready && h.source.Access(ctx, s.Factory).May(engine.RightSee) {
			of[s.Factory] = h.countsNow(ctx, s)
		}
	}
	return of, ctx.Err()
}

func (h *Pages) stamps(ctx context.Context) (stamps []store.Stamp, all []store.Numbers, err error) {
	if stamps, err = h.source.Stamps(ctx); err != nil {
		return nil, nil, err
	}
	if slices.ContainsFunc(stamps, func(s store.Stamp) bool { return !s.Ready }) {
		all, err = h.source.Numbers(ctx, h.form())
	}
	return stamps, all, err
}

func (h *Pages) countsNow(ctx context.Context, s store.Stamp) counted {
	k, c := h.begin(ctx, Factory{ID: s.Factory, Name: s.Factory}), counted{Serving: s.Serving}
	defer k.closes()
	ready, err := h.lives(ctx, k, false)
	if c.Made = ready || err != nil; err != nil || !ready {
		c.Fault = err != nil
		return c
	}
	cleared, now := k.cleared, time.Now()
	k.cleared = nil
	n := k.counts(now)
	c.Turn, c.Fault, c.numbers = k.turns(n, now), k.broke != nil, n.of(cleared)
	if k.live.Behind() {
		c.Behind = k.live.Sequence + 1
	}
	return c
}

func (h *Pages) counted(ctx context.Context, all []store.Numbers) map[string]counted {
	of := map[string]counted{}
	for _, n := range all {
		c := counted{Made: n.Made && len(n.Numbers) != 0, Serving: n.Serving}
		if c.Made && n.Layout.Read(n.Numbers, &c.numbers) != nil {
			c.Fault = true
		}
		if c.Made && n.Layout != nil && n.Counted < n.Head {
			c.Behind = n.Counted + 1
		}
		c.numbers = c.numbers.of(h.source.Access(ctx, n.Factory).Cleared)
		of[n.Factory] = c
	}
	return of
}

type counted struct {
	numbers
	Made, Fault bool
	Serving     int
	Behind      uint64
	Turn        time.Time
}

func (c counted) mark() string {
	data, _ := json.Marshal([]any{c.Made, c.Fault, c.Serving, c.Last, c.Rows, c.Waits, c.Word, len(c.Ends), c.Behind})
	return digest(data)
}
