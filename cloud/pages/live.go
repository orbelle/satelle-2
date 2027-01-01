package pages

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func (h *Pages) opens(ctx context.Context, f Factory, dated bool, shown string, named ...string) (*kept, error) {
	o, err := h.source.Live(ctx, f.ID, dated, shown)
	if err != nil {
		return nil, unfilled(err)
	}
	k := newKept(f.ID, f.Name)
	k.source, k.shown = h.source, shown
	if err := k.starts(ctx, o, shown, named...); err != nil {
		o.Close()
		return nil, err
	}
	return k, nil
}

type underway struct{ Read, All uint64 }

func (underway) Error() string { return errReading.Error() }

func (underway) Unwrap() error { return errReading }

func unfilled(err error) error {
	if far := (store.Unread{}); errors.As(err, &far) {
		return underway(far)
	}
	return err
}

func (k *kept) starts(ctx context.Context, o *store.Live, shown string, named ...string) error {
	if err := k.reads(ctx, o); err != nil {
		return err
	}
	hosts, err := k.source.HostsIn(o)
	if err != nil {
		return err
	}
	k.met(hosts)
	if err := k.decides(); err != nil {
		return err
	}
	about := slices.Clone(k.asks)
	if it := k.state.Items[shown]; it != nil {
		about = append(about, told{Item: it, answer: k.answer(it)}.about()...)
	}
	for _, id := range named {
		about = append(about, withBack(id)...)
	}
	if k.sent, err = k.source.Sent(o, about...); err != nil {
		return err
	}
	k.told = about
	k.heed(only(k.sent, about, about))
	return k.broke
}

func (h *Pages) renews(ctx context.Context, k *kept) error {
	k.closes()
	now, err := h.opens(ctx, Factory{ID: k.id, Name: k.name}, true, k.shown)
	if err == nil {
		*k = *now
	}
	return err
}

func only(acts []cloud.Act, items, ids []string) []cloud.Act {
	return slices.DeleteFunc(slices.Clone(acts), func(a cloud.Act) bool { return !slices.Contains(items, a.About) && !slices.Contains(ids, a.ID) })
}

func (k *kept) reads(ctx context.Context, o *store.Live) (err error) {
	k.live, k.head, k.last = o, o.Sequence, o.Heard
	for _, it := range o.Broken {
		k.broken = append(k.broken, it.ID)
	}
	var about []uint64
	k.book, err = engine.OpenLive(k, o.LiveHead, o, time.Now, func(applied engine.Applied, state engine.State) []uint64 {
		k.applied, k.state = applied, state
		about, k.asksOf = k.exchanges(), map[*engine.Item][]query.Action{}
		return about
	})
	if err != nil {
		return err
	}
	k.sees()
	k.troubling()
	k.peopled(k.source.Access(ctx, k.id))
	return k.asksFor(about)
}

func (k *kept) hearsOf(acts []cloud.Act) error {
	var about []string
	for _, a := range acts {
		if it := k.state.Items[a.About]; (it == nil || it.Ended) && !slices.Contains(about, a.About) {
			about = append(about, a.About)
		}
	}
	return k.live.Hears(settling(acts), about)
}

func (k *kept) exchanges() (about []uint64) {
	for _, it := range k.state.Items {
		about = append(about, k.questions(it)...)
		if n := len(it.Given); n != 0 && (!it.Ended || it.ID == k.shown) {
			about = append(about, it.Given[n-1].Event)
			if call := it.Given[n-1].Asked(); call != nil {
				about = append(about, call.ID)
			}
		}
	}
	return about
}

func (k *kept) hears(ctx context.Context, about ...string) (acts []cloud.Act, changed bool, err error) {
	names := slices.DeleteFunc(slices.Concat(k.asks, about), func(id string) bool { return slices.Contains(k.told, id) })
	if len(names) == 0 {
		return k.heard, false, nil
	}
	names = slices.Concat(k.told, names)
	if acts, err = k.source.Acts(ctx, k.id, names...); err != nil {
		return nil, false, err
	}
	k.told = names
	return acts, k.heed(acts), nil
}

func (k *kept) asksFor(events []uint64) error {
	events = slices.DeleteFunc(slices.Clone(events), func(at uint64) bool { _, there := k.said[at]; return at == 0 || there })
	if len(events) == 0 {
		return nil
	}
	all, err := k.live.Events(events)
	for _, e := range all {
		k.said[e.Sequence] = e
	}
	return err
}

func (k *kept) hasSaid(at uint64) (ledger.Event, bool) {
	k.fails(k.asksFor([]uint64{at}))
	e, there := k.said[at]
	return e, there
}

func (k *kept) exchanged(about string, question uint64) *engine.Exchange {
	it := k.item(about)
	if it == nil {
		return nil
	}
	if t := k.tales[about]; t != nil {
		return t.Questions[question]
	}
	for _, g := range slices.Backward(it.Given) {
		if g.BackBy == "" && g.Asked() != nil && g.Asked().ID == question {
			return &engine.Exchange{Asked: question, At: g.Event}
		}
	}
	if slices.Contains(k.questions(it), question) {
		return &engine.Exchange{Asked: question}
	}
	return k.tale(about).Questions[question]
}

func (l *list) entries(p page, views []folder) (open []store.LiveEntry, failed map[string]bool) {
	k := p.kept
	p.Content, failed = l, map[string]bool{}
	for v, f := range views {
		for n, e := range f.entries {
			if e.it != nil && e.it.Ended {
				if l.query.Has(ofKind.name()) {
					continue
				}
				failed[e.it.ID] = true
			}
			of := store.LiveEntry{View: v, At: n, Key: e.key()}
			if e.it != nil {
				of.ID, of.Homes = e.it.ID, k.homesOf(e.it.Repository, e.it.Carries)
				of.Agents, of.Machines, of.Next = assignees(k, e.it), workers(k, e.it), k.where(e.it).next
				if len(of.Homes) == 0 {
					of.Homes = []string{""}
				}
			}
			if l.Words != "" {
				text, _, asked := l.reads(k, e)
				said := []string{p.headline(e)}
				for _, f := range append(p.heads(e), p.parts(e)...) {
					said = append(said, f.Text)
				}
				if e.it == nil {
					said = append(said, text)
				}
				for _, agent := range of.Agents {
					said = append(said, ofAssignee.chip(agent).label())
				}
				for _, machine := range of.Machines {
					said = append(said, ofMachine.chip(machine).label())
				}
				of.Words, of.Asked = "\n"+strings.ToLower(strings.Join(said, "\n")), asked
			}
			open = append(open, of)
		}
	}
	return open, failed
}

func (l *list) shown(k *kept, views []folder, hits []store.LiveHit) (all []hit) {
	var ended []string
	for _, h := range hits {
		if h.View < 0 {
			ended = append(ended, h.ID)
		}
	}
	k.items(ended...)
	for _, h := range hits {
		if h.View >= 0 {
			e := views[h.View].entries[h.At]
			e.last = h.Last
			all = append(all, hit{e, h.View})
		} else if it := k.state.Items[h.ID]; it != nil {
			all = append(all, hit{placed{it: it, last: h.Last}, len(views)})
		}
	}
	return all
}

func (k *kept) troubling() {
	for _, t := range k.state.Troubles {
		k.troubles[t.ID] = &trouble{Trouble: t, since: max(t.ID, k.live.Turns.Of[t.ID])}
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
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return k.state.Items[id] != nil })
	if len(ids) != 0 {
		k.fails(k.book.Meets(false, ids...))
		k.sees()
	}
}

func (k *kept) items(ids ...string) (all []*engine.Item) {
	some := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == "" || k.sides[id] != nil })
	if len(some) != 0 {
		k.fails(k.book.Meets(true, some...))
		k.fails(k.book.Refers(some...))
		k.sees()
	}
	for _, id := range ids {
		if it := k.state.Items[id]; it != nil {
			all = append(all, it)
		}
	}
	return all
}

func (k *kept) worded(ids ...string) {
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return k.spoken[id] })
	if len(ids) == 0 {
		return
	}
	k.items(ids...)
	events, err := k.live.Events(k.book.Untold(ids))
	k.fails(err)
	k.book.Tells(ids, events)
	if talks := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !k.book.Talkative(id) }); len(talks) != 0 && !k.unread {
		all, err := k.live.Histories(talks)
		k.misses(err)
		for id, events := range all {
			k.fails(k.book.Restores(id, events))
		}
	}
	for _, id := range ids {
		k.spoken[id] = true
	}
	k.sees()
}

func (k *kept) follows(it *engine.Item, q url.Values) {
	if k.sides[it.ID] != nil || k.unread {
		return
	}
	t := store.Told{ID: it.ID, Texts: k.book.Untold([]string{it.ID}), Whole: len(it.Stories) == 0 && k.book.Talkative(it.ID), Rows: rows}
	t.Page, _ = strconv.Atoi(q.Get("page"))
	t.Open, _ = strconv.ParseUint(q.Get("event"), 10, 64)
	if !it.Ended {
		t.Offers = offered
	}
	k.misses(k.live.Tells(t))
}

func (k *kept) item(id string) *engine.Item {
	if all := k.items(id); len(all) != 0 {
		return all[0]
	}
	return nil
}

func (k *kept) inFull(id string) *engine.Item {
	k.worded(id)
	return k.item(id)
}

func (k *kept) small(id string) *engine.Item {
	k.meets(id)
	return k.state.Items[id]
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
	settled, err := k.live.Settled(more)
	k.fails(err)
	maps.Copy(k.acts, settled)
}

func (k *kept) settled(act string) ledger.Event {
	k.knows(nil, act)
	return k.acts[act]
}
