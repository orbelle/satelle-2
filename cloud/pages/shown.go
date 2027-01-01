package pages

import (
	"cmp"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	cleared = "cleared"
)

var lanes = []string{"actions", "running", "coming"}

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

func (k *kept) turns(counts numbers, now time.Time) time.Time {
	turn := engine.NextTurn(k.applied, k.state, now)
	if len(counts.Ends) != 0 {
		if first := counts.Ends[0].Add(day); turn.IsZero() || first.Before(turn) {
			return first
		}
	}
	return turn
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

type group struct {
	Label, Href, Turn string
	Size, Cleared     int
	Shown             bool
	List              table
}

type current struct {
	base   string
	Groups []group
}

func (c current) here() string { return c.base }

func active(k *kept, _ *http.Request) (string, any, bool) {
	return "Active", current{base: k.to("")}, true
}

func (p page) groups(rows map[string][]shownRow, q url.Values) (all []group) {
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
		if to := slices.IndexFunc(rows[lanes[i]], func(r shownRow) bool { return q.Has(atItem) && r.Row.Value == q.Get(atItem) }); to >= 0 {
			if n := slices.Index(at, to); n >= 0 {
				paged.Set(lanes[i], fmt.Sprint(n/some+1))
			}
		}
		g.List = p.table(lanes[i], l.Empty)
		at, g.List.part = cut(at, some, paged, lanes[i])
		g.List.Name, g.List.part.query = l.Label, g.List.query
		for _, n := range at {
			g.List.Rows = append(g.List.Rows, p.shows(rows[lanes[i]][n], slices.Contains(away, n)))
		}
		all = append(all, g)
	}
	return all
}

func (p page) shows(s shownRow, away bool) row {
	r := s.Row
	if r.Title.Href = p.link(r.path); r.ID.Href != "" {
		r.ID.Href = r.Title.Href
	}
	r.ages(func(at time.Time) string { return age(p.now.Sub(at)) })
	if away {
		r.Quiet = true
		r.cues(cleared)
	}
	i := slices.IndexFunc(s.Acts, func(a actOn) bool { return a.Asked || slices.Contains(p.sending, a.ID) })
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
	here := addressed("", p.query)
	p.from, p.now, p.sending = &here, time.Now(), actsOf(ids)
	p.menu, p.tags = k.bar().of(p.access.Cleared), k.tagged()[""]
	groups := p.groups(k.lanes(k.sent), p.query)
	lines, sheet := map[string]shownLine{}, k.sheet()
	for _, id := range p.sending {
		if a, found := actOf(k.heard, id); found {
			lines[id] = shownLine{sheet.sent(a), sheet.Title(a.About)}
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
	p.versioned("now", r)
	if body, err = render("now", &p); cmp.Or(err, k.broke) != nil {
		return nil, "", cmp.Or(err, k.broke)
	}
	if !slices.Equal(ids, left) {
		h.remember(w, f.ID, left)
	}
	return body, p.untimed(r, body), nil
}

func (p *page) menus() {
	home := ""
	var repository url.Values
	if l, ok := p.Content.(*list); ok && l.repository() != "" {
		home, repository = p.kept.home(l.repository()), url.Values{ofRepository.name(): {l.repository()}}
	}
	p.menu, p.tags = p.kept.bar().of(p.access.Cleared), p.kept.tagged()[home]
	if repository != nil {
		p.tags.all = slices.Clone(p.tags.all)
		for i := range p.tags.all {
			p.tags.all[i].Href += "&" + repository.Encode()
		}
	}
}
