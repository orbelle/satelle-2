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

func (k *kept) opensLive(ctx context.Context) (*kept, error) {
	if !k.origin.Filled {
		return nil, nil
	}
	o, err := k.origin.Live()
	if err != nil {
		return nil, err
	}
	l := newKept(k.id, k.name)
	l.source, l.reader = k.source, k.reader
	if err := l.reads(ctx, o); err != nil {
		return nil, err
	}
	l.met(k.hosts)
	if err := l.decides(); err != nil {
		return nil, err
	}
	acts, _, err := k.hears(ctx, l.asks...)
	if err != nil {
		return nil, err
	}
	l.heed(acts)
	return l, l.broke
}

func (h *Pages) lives(ctx context.Context, k *kept, named ...string) (ready bool, err error) {
	o, err := h.source.Live(ctx, k.id)
	if err != nil || o == nil {
		return false, err
	}
	k.rows, k.looked = k, true
	if err := k.reads(ctx, o); err != nil {
		return true, err
	}
	hosts, err := h.source.HostsIn(o)
	if err != nil {
		return true, err
	}
	k.met(hosts)
	if err := k.decides(); err != nil {
		return true, err
	}
	about := slices.Clone(k.asks)
	for _, id := range named {
		about = append(about, withBack(id)...)
	}
	if k.sent, err = h.source.Sent(o, about...); err != nil {
		return true, err
	}
	k.told = about
	k.heed(only(k.sent, k.asks, about))
	return true, k.broke
}

func only(acts []cloud.Act, items, ids []string) []cloud.Act {
	return slices.DeleteFunc(slices.Clone(acts), func(a cloud.Act) bool { return !slices.Contains(items, a.About) && !slices.Contains(ids, a.ID) })
}

func (k *kept) reads(ctx context.Context, o *store.Live) (err error) {
	k.live, k.head, k.last, k.stock, k.said = o, o.Sequence, o.Heard, &stock{sides: map[string]*side{}}, map[uint64]ledger.Event{}
	for _, it := range o.Broken {
		k.broken = append(k.broken, it.ID)
	}
	var about []uint64
	k.book, err = engine.OpenLive(k, o.LiveHead, o, time.Now, func(applied engine.Applied, state engine.State) []uint64 {
		k.applied, k.state = applied, state
		about, k.passing = k.exchanges(), map[uint64]*engine.OpenCall{}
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
		if n := len(it.Given); n != 0 && !it.Ended {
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
	k.fails(k.asksFor([]uint64{at}))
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
	if !ok || l.live == nil || l.live == p.kept {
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
	return ok && (l.live == nil || l.live.lagsLive("") != "")
}

func (l *list) lags() string {
	if l.live == nil {
		return ""
	}
	return l.live.lagsLive("This list")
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
			all = append(all, hit{views[h.View].entries[h.At], h.View})
		} else if it := k.state.Items[h.ID]; it != nil {
			all = append(all, hit{placed{it: it}, len(views)})
		}
	}
	return all
}

func (k *kept) lagsLive(what string) string {
	switch o := k.live; {
	case o.Behind() && o.Stopped == o.Sequence+1:
		return fmt.Sprintf("%s is behind: event %d cannot be worked in, and nothing after it is shown. %s", what, o.Stopped, o.Fault)
	case o.Behind():
		return fmt.Sprintf("%s is behind: the events from %d on are still being read.", what, o.Sequence+1)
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
		return fmt.Sprintf("%s is behind since event %d, which cannot be worked in.%s%s %s", what, first, about, more, why)
	}
	return ""
}
