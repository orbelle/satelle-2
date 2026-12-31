package pages

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	flat "github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	listTags = "tags"

	byEvents = "events"
	byOther  = "other"
	byPage   = "page"

	cleared = "cleared"
)

var lanes = []string{"actions", "running", "coming"}

var ofShown = sync.OnceValue(func() string { return formsOf(menu{}, shownRow{}, labels{}, shownLine{}) })

type Around interface {
	Called() (id, name string)
	Stamp() string
	Hosts() ([]cloud.Host, error)
	Crew() (store.Access, error)
	Sent(about ...string) ([]cloud.Act, error)
}

type menu struct {
	Persons      int
	Lanes        []lane
	Limits       []limited
	Inbox        string
	New          int
	Process      int
	Takes        bool
	Open         int
	Aims         int
	Aimed        bool
	Repositories []label
	Workflows    int
	Tasks        int
	Machines     int
	Agents       int

	away []int
}

type lane struct {
	Label, Empty, At string
	Size             int
}

type limited struct {
	Since  uint64
	At     int
	Person bool
}

type shownRow struct {
	Row  row
	Acts []actOn
}

type actOn struct {
	ID, By      string
	Back, Asked bool
}

type shownLine struct {
	Sent  sent
	Title string
}

type eventsOf struct{ *store.State }

func (d eventsOf) Picked(_ context.Context, _ string, sequences []uint64) ([]ledger.Event, error) {
	return d.State.Picked(sequences)
}

func (h *Pages) digest(now string) string { return now + " " + h.site.Version + " " + ofShown() }

func (h *Pages) fits(o *store.State) bool {
	return o.Counted == o.Sequence && o.Digest == h.digest(h.source.Around(o).Stamp()) && time.Now().Before(o.Until)
}

func (h *Pages) worksOut(o *store.State, k *kept, named []string) (s store.Shown, err error) {
	of := h.source.Around(o)
	if k == nil {
		k = newKept(of.Called())
		err = k.opens(o, o.Held)
	} else {
		k.troubling()
	}
	if err != nil {
		return s, err
	}
	k.reader = &reads{ctx: context.Background(), source: eventsOf{o}, held: map[uint64]ledger.Event{}}
	crew, err := of.Crew()
	if err != nil {
		return s, err
	}
	k.peopled(Access{Members: crew.Members, Out: crew.Out})
	if err := k.decides(); err != nil {
		return s, err
	}
	hosts, err := of.Hosts()
	if err != nil {
		return s, err
	}
	k.meet(hosts)
	open, err := o.OpenLines()
	if err != nil {
		return s, err
	}
	about := slices.Clone(k.asks)
	named = slices.Compact(slices.Sorted(slices.Values(slices.Concat(named, open))))
	for _, id := range named {
		about = append(about, withBack(id)...)
	}
	acts, err := of.Sent(about...)
	if err != nil {
		return s, err
	}
	k.heed(only(acts, k.asks, about))
	now := time.Now()
	counts := k.counts(now)
	if s, err = k.shown(acts, named); err != nil {
		return s, err
	}
	s.Digest, s.Until = h.digest(of.Stamp()), now.Add(day)
	if turn := k.turns(counts, now); !turn.IsZero() && turn.Before(s.Until) {
		s.Until = turn
	}
	s.Numbers, err = flat.Write(counts)
	return s, cmp.Or(err, k.broke, k.reader.err)
}

func (k *kept) turns(counts numbers, now time.Time) time.Time {
	turn := engine.NextTurn(k.applied, k.state, now)
	if len(counts.Ends) != 0 {
		if first := counts.Ends[0].Add(day); turn.IsZero() || first.Before(turn) {
			return first
		}
	}
	return turn
}

func (k *kept) shown(acts []cloud.Act, named []string) (s store.Shown, err error) {
	write := func(v any) []byte {
		data, fault := flat.Write(v)
		err = cmp.Or(err, fault)
		return data
	}
	s = store.Shown{Menu: write(k.bar()), Rows: map[string][]store.ShownRow{}}
	for list, rows := range k.lanes(acts) {
		for _, r := range rows {
			s.Rows[list] = append(s.Rows[list], store.ShownRow{Key: r.Row.Value, Body: write(r)})
		}
	}
	tags := k.tagged()
	for _, home := range slices.Sorted(maps.Keys(tags)) {
		s.Rows[listTags] = append(s.Rows[listTags], store.ShownRow{Key: home, Body: write(tags[home])})
	}
	p := k.sheet()
	for _, id := range named {
		if a, found := actOf(k.heard, id); found {
			l := shownLine{p.sent(a), p.Title(a.About)}
			s.Lines = append(s.Lines, store.ShownLine{Act: id, About: a.About, Open: p.moves(l.Sent), Body: write(l)})
		}
	}
	return s, cmp.Or(err, k.broke, k.reader.err)
}

func (p page) moves(s sent) bool {
	it := p.kept.item(s.About)
	return s.State == stateWaits || s.Waiting() && !s.Back || s.What == cloud.ActReply && s.Begun == "" && it != nil && !it.Ended
}

func (k *kept) outline(hosts []cloud.Host) menu {
	m := menu{Aimed: k.aim() != nil, Inbox: k.inbox().Label(), Takes: k.applied.TakesProcess(),
		Workflows: len(k.flows(false)), Tasks: len(k.flows(true)), Machines: len(hosts), Agents: len(query.Agents(hosts, time.Now()))}
	for _, name := range k.homes() {
		m.Repositories = append(m.Repositories, label{Name: name, Count: k.opened[name]})
	}
	return m
}

func (k *kept) uncleared() func() {
	cleared := k.cleared
	k.cleared = nil
	return func() { k.cleared = cleared }
}

func (k *kept) bar() menu {
	defer k.uncleared()()
	needs := k.demands()
	m := k.outline(k.hosts)
	m.Persons, m.Open, m.Aims = k.persons(needs.entries), k.open, k.aims()
	for _, f := range []folder{needs, *k.view(engine.InRunning), k.next} {
		m.Lanes = append(m.Lanes, lane{f.Label, f.Empty, f.at, f.number()})
	}
	for _, t := range k.stops {
		at := slices.IndexFunc(needs.entries, func(e placed) bool { return e.trouble != nil && e.trouble.ID == t.ID })
		if at >= 0 && t.Kind == engine.KindLimit && !t.Asked() {
			e := needs.entries[at]
			m.Limits = append(m.Limits, limited{e.trouble.since, at, k.turn(e) == engine.Operator})
		}
	}
	if asked := engine.NewRequests(k.applied, k.state); asked != nil {
		m.New = len(asked.Entries)
	}
	m.Process = len(engine.AboutProcess(k.state))
	return m
}

func (k *kept) lanes(acts []cloud.Act) map[string][]shownRow {
	waits := map[string][]actOn{}
	k.knows(acts)
	for _, a := range acts {
		if _, settled := k.acts[a.ID]; !settled && homeward(a.What) && !replies(a) && !a.Waiting() && (a.Handed || !a.Back) {
			waits[a.About] = append(waits[a.About], actOn{a.ID, a.By, a.Back, slices.Contains(k.asks, a.About)})
		}
	}
	defer k.uncleared()()
	p, all := k.sheet(), map[string][]shownRow{}
	for i, f := range []folder{k.demands(), *k.view(engine.InRunning), k.next} {
		for j, r := range p.entries(table{}, f.entries).Rows {
			if i == 0 {
				r.calms()
			}
			r.ages(func(time.Time) string { return "" })
			of := shownRow{Row: r}
			if e := f.entries[j]; e.trouble == nil && e.silent == nil {
				if _, answered := p.replying(e); !answered {
					of.Acts = waits[e.about()]
				}
			}
			all[lanes[i]] = append(all[lanes[i]], of)
		}
	}
	return all
}

func (r row) calms() {
	for i, c := range r.Stands[0].Chips {
		r.Stands[0].Chips[i].Class = strings.TrimSuffix(c.Class, " "+toneBad)
	}
}

func (r *row) ages(of func(at time.Time) string) {
	if !r.Updated.Ago.IsZero() {
		r.Updated.Age = of(r.Updated.Ago)
	}
	for i, c := range r.Under {
		if !c.Ago.IsZero() {
			r.Under[i].Age = of(c.Ago)
		}
	}
}

func (m menu) of(cleared []uint64) menu {
	m.Lanes = slices.Clone(m.Lanes)
	for _, l := range m.Limits {
		if slices.Contains(cleared, l.Since) {
			m.away = append(m.away, l.At)
			m.Lanes[0].Size--
			if l.Person {
				m.Persons--
			}
		}
	}
	return m
}

func (m menu) active() []count {
	needs := count{Label: "for the operator", Size: m.Persons}
	if needs.Size != 0 {
		needs.Tone = toneSome
	}
	return []count{needs, {Label: "running", Size: m.Lanes[1].Size}, {Label: "next", Size: m.Lanes[2].Size}}
}

type loose struct{ store.Shown }

func (l loose) Rows(lists []string, at []int, acts []string) (all []store.ShownRow, err error) {
	for i, list := range lists {
		if rows := l.Shown.Rows[list]; at[i] < len(rows) {
			all = append(all, store.ShownRow{List: list, At: at[i], Key: rows[at[i]].Key, Body: rows[at[i]].Body})
		}
	}
	for _, line := range l.Lines {
		if slices.Contains(acts, line.Act) {
			all = append(all, store.ShownRow{Key: line.Act, Body: line.Body})
		}
	}
	return all, nil
}

func (l loose) RowsOf(key string) (all []store.ShownRow, err error) {
	for list, rows := range l.Shown.Rows {
		for at, r := range rows {
			if r.Key == key {
				all = append(all, store.ShownRow{List: list, At: at, Key: key, Body: r.Body})
			}
		}
	}
	return all, nil
}

type shelf interface {
	Rows(lists []string, at []int, acts []string) ([]store.ShownRow, error)
	RowsOf(key string) ([]store.ShownRow, error)
}

func (h *Pages) shelf(k *kept, named []string) (from shelf, m menu, err error) {
	if k.live != nil {
		s, err := k.shown(k.sent, named)
		if err != nil {
			return nil, m, err
		}
		return loose{s}, m, flat.Read(s.Menu, &m)
	}
	o := k.origin
	from, data := o, o.Menu
	if !h.fits(o) {
		s, err := h.worksOut(o, nil, named)
		if err != nil {
			return nil, m, err
		}
		h.site.shown(byPage)
		from, data = loose{s}, s.Menu
	}
	return from, m, flat.Read(data, &m)
}

type group struct {
	Label, Href, Turn string
	Size, Cleared     int
	Shown             bool
	List              table
	at                []int
}

type current struct {
	base   string
	Groups []group
}

func (c current) here() string { return c.base }

func active(k *kept, _ *http.Request) (string, any, bool) {
	return "Active", current{base: k.to("")}, true
}

func (p page) groups(from shelf, q url.Values) (all []group, err error) {
	var pointed []store.ShownRow
	if q.Has(atItem) {
		if pointed, err = from.RowsOf(q.Get(atItem)); err != nil {
			return nil, err
		}
	}
	for i, l := range p.menu.Lanes {
		g, turn := group{Label: l.Label, Size: l.Size, Shown: q.Get("cleared") != ""}, url.Values(maps.Clone(q))
		if l.At != "" {
			g.Href = p.Base + l.At
		}
		turn.Del(atItem)
		if turn.Del("cleared"); !g.Shown {
			turn.Set("cleared", "1")
		}
		g.Turn = "?" + turn.Encode()
		var away []int
		if i == 0 {
			away, g.Cleared = p.menu.away, len(p.menu.away)
		}
		at := make([]int, 0, l.Size)
		for n := range l.Size + len(away) {
			if !slices.Contains(away, n) {
				at = append(at, n)
			}
		}
		if g.Shown {
			at = append(at, away...)
		}
		paged := url.Values(maps.Clone(q))
		for _, r := range pointed {
			if n := slices.Index(at, r.At); r.List == lanes[i] && n >= 0 {
				paged.Set(lanes[i], fmt.Sprint(n/some+1))
			}
		}
		g.List = p.table(lanes[i], l.Empty)
		g.at, g.List.part = cut(at, some, paged, lanes[i])
		g.List.Name, g.List.part.query = l.Label, g.List.query
		all = append(all, g)
	}
	return all, nil
}

func (p page) shows(s shownRow, named []string, away bool) row {
	r := s.Row
	if r.Title.Href = p.link(r.path); r.ID.Href != "" {
		r.ID.Href = r.Title.Href
	}
	r.ages(func(at time.Time) string { return age(p.now.Sub(at)) })
	if away {
		r.Quiet = true
		r.cues(cleared)
	}
	i := slices.IndexFunc(s.Acts, func(a actOn) bool { return a.Asked || slices.Contains(named, a.ID) })
	if i >= 0 && p.Account != nil && s.Acts[i].By == p.Account.Name {
		cue := "sent"
		if s.Acts[i].Back {
			cue = "taking back"
		}
		r.cues(cue)
	}
	return r
}

func actsOf(ids []string) (named []string) {
	for _, id := range ids {
		named = append(named, strings.TrimPrefix(id, unseen))
	}
	return named
}

func (h *Pages) now(k *kept, f Factory, factories []Factory, w http.ResponseWriter, r *http.Request, mark func(all, less, late bool, now time.Time) string) (body []byte, tag string, err error) {
	p, ids := h.framed(k, f, factories, r), sentBy(r)
	named := actsOf(ids)
	here := addressed("", p.query)
	p.from = &here
	var groups []group
	lines := map[string]shownLine{}
	var missing []string
	for asked := false; ; asked = true {
		if k.live == nil {
			if err := h.reach(r.Context(), k, missing...); err != nil {
				return nil, "", err
			}
		}
		p.now = time.Now()
		from, m, err := h.shelf(k, named)
		if err != nil {
			return nil, "", err
		}
		p.menu = m.of(p.access.Cleared)
		if groups, err = p.groups(from, p.query); err != nil {
			return nil, "", err
		}
		lists, at := []string{listTags}, []int{0}
		for i, g := range groups {
			for _, n := range g.at {
				lists, at = append(lists, lanes[i]), append(at, n)
			}
		}
		rows, err := from.Rows(lists, at, named)
		if err != nil {
			return nil, "", err
		}
		found := map[string]map[int]row{}
		missing = nil
		for _, one := range rows {
			if one.List == "" && one.Body == nil {
				missing = append(missing, one.Key)
				continue
			}
			var s shownRow
			var l shownLine
			switch one.List {
			case listTags:
				err = flat.Read(one.Body, &p.tags)
			case "":
				err = flat.Read(one.Body, &l)
				l.Title = cmp.Or(one.Title, l.Title)
				lines[one.Key] = l
			default:
				if err = flat.Read(one.Body, &s); err == nil {
					if found[one.List] == nil {
						found[one.List] = map[int]row{}
					}
					found[one.List][one.At] = p.shows(s, named, one.List == lanes[0] && slices.Contains(p.menu.away, one.At))
				}
			}
			if err != nil {
				return nil, "", err
			}
		}
		for i := range groups {
			for _, n := range groups[i].at {
				groups[i].List.Rows = append(groups[i].List.Rows, found[lanes[i]][n])
			}
		}
		if asked || len(missing) == 0 {
			break
		}
	}
	var left []string
	p.Layout.Title, p.Layout.Keep = "Active · "+f.Name, keptAs(w, r, "now")
	p.Content = current{base: p.Base, Groups: groups}
	refresh := r.Header.Get(Refreshes) != ""
	if p.Lines, left = p.lines(ids, lines, refresh); refresh {
		left = ids
	}
	p.marks(mark, false, true)
	if body, err = render("now", p); err != nil {
		return nil, "", err
	}
	if !slices.Equal(ids, left) {
		h.remember(w, f.ID, left)
	}
	return body, untimed(body, p.Mark), nil
}

func (h *Pages) menus(ctx context.Context, p *page) error {
	k, home := p.kept, ""
	var repository url.Values
	if l, ok := p.Content.(*list); ok && l.repository() != "" {
		home, repository = k.home(l.repository()), url.Values{ofRepository.name(): {l.repository()}}
	}
	m, tags := menu{}, labels{}
	l := k.rows
	if l == nil && k.origin.Ready {
		l = k.lives(ctx)
	}
	if err := k.faults(); err != nil {
		return err
	}
	if l != nil && l.live.Ready {
		m, tags = l.bar(), l.tagged()[home]
	} else if h.fits(k.origin) {
		rows, err := k.origin.RowsOf(home)
		err = cmp.Or(err, flat.Read(k.origin.Menu, &m))
		for _, r := range rows {
			if r.List == listTags {
				err = cmp.Or(err, flat.Read(r.Body, &tags))
			}
		}
		if err != nil {
			return err
		}
	} else {
		m, tags = k.bar(), k.tagged()[home]
	}
	if repository != nil {
		tags.all = slices.Clone(tags.all)
		for i := range tags.all {
			tags.all[i].Href += "&" + repository.Encode()
		}
	}
	p.menu, p.tags = m.of(p.access.Cleared), tags
	return nil
}
