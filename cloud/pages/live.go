package pages

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type endedStories interface {
	CountStories(f store.Stories) (all, fits int, err error)
	StoryAt(f store.Stories, id string) (int, error)
}

func (k *kept) endedOnes() endedStories {
	if k.live != nil {
		return k.live
	}
	return k.stock
}

func (k *kept) lives(ctx context.Context) *kept {
	if !k.looked {
		k.looked = true
		var err error
		k.rows, err = k.opensLive(ctx)
		k.fails(err)
	}
	return k.rows
}

func (k *kept) opensLive(ctx context.Context) (l *kept, err error) {
	if !k.origin.Filled {
		return nil, nil
	}
	o, err := k.origin.Live()
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			l = nil
		}
	}()
	l = newKept(k.id, k.name)
	l.live, l.source, l.reader, l.hosts, l.gone, l.waits, l.led, l.head = o, k.source, k.reader, k.hosts, k.gone, k.waits, k.led, o.Sequence
	l.stock, l.said = &stock{sides: map[string]*side{}}, map[uint64]ledger.Event{}
	for _, it := range o.Broken {
		l.broken = append(l.broken, it.ID)
	}
	if l.book, err = engine.OpenLive(l, o.LiveHead, o, time.Now); err != nil {
		return l, err
	}
	l.sees()
	l.peopled(k.source.Access(ctx, k.id))
	var about []uint64
	for _, id := range l.state.Order {
		it := l.state.Items[id]
		about = append(about, l.questions(it)...)
		if n := len(it.Given); n != 0 && !it.Ended {
			about = append(about, it.Given[n-1].Event)
			if call := it.Given[n-1].Asked(); call != nil {
				about = append(about, call.ID)
			}
		}
	}
	if err := l.reads(about); err != nil {
		return l, err
	}
	if err := l.decides(); err != nil {
		return l, err
	}
	acts, _, err := k.hears(ctx, l.asks...)
	if err == nil {
		l.heed(acts)
	}
	return l, err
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

func (k *kept) reads(events []uint64) error {
	events = slices.DeleteFunc(events, func(at uint64) bool { _, there := k.said[at]; return at == 0 || there })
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
	k.fails(k.reads([]uint64{at}))
	e, there := k.said[at]
	return e, there
}

func (k *kept) exchanged(about string, question uint64) *exchange {
	if k.live == nil {
		return k.side(about).facts.questions[question]
	}
	it := k.item(about)
	if it == nil {
		return nil
	}
	for _, g := range it.Given {
		if g.Asked() != nil && g.Asked().ID == question {
			return &exchange{asked: question, at: g.Event}
		}
	}
	if slices.Contains(k.questions(it), question) {
		return &exchange{asked: question}
	}
	return nil
}

func (p page) lives() page {
	l, ok := p.Content.(*list)
	if !ok || l.live == nil {
		return p
	}
	k := l.live
	p.kept, p.applied, p.state, p.settled, p.acts, p.Status, p.views = k, k.applied, k.state, k.acts, k.heard, k.status, k.views
	if p.Account != nil {
		p.who, p.named = p.applied.Person(p.Account.Name)
	}
	return p
}

func (p page) waitsForLive() bool {
	l, ok := p.Content.(*list)
	return ok && (l.live == nil || l.live.lagsLive() != "")
}

func (l *list) lags() string {
	if l.live == nil {
		return ""
	}
	return l.live.lagsLive()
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

func (k *kept) lagsLive() string {
	switch o := k.live; {
	case o.Behind() && o.Stopped == o.Sequence+1:
		return fmt.Sprintf("This list is behind: event %d cannot be worked in, and nothing after it is shown. %s", o.Stopped, o.Fault)
	case o.Behind():
		return fmt.Sprintf("This list is behind: the events from %d on are still being read.", o.Sequence+1)
	case len(o.Broken) != 0 || o.Stopped != 0:
		first, about, why := o.Stopped, "", o.Fault
		for _, it := range o.Broken {
			if first == 0 || it.Stopped < first {
				first, about, why = it.Stopped, fmt.Sprintf(" %q is shown as it was before.", cmp.Or(it.Title, it.ID)), it.Fault
			}
		}
		more := ""
		if n := len(o.Broken); n > 1 {
			more = fmt.Sprintf(" %d stories are behind.", n)
		}
		return fmt.Sprintf("This list is behind since event %d, which cannot be worked in.%s%s %s", first, about, more, why)
	}
	return ""
}
