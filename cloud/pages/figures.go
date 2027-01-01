package pages

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	usual  = 7
	newest = 10
	noneOf = "none"
)

var periods = []int{1, usual, 28}

type span struct{ From, To time.Time }

func (s span) holds(at time.Time) bool { return at.After(s.From) && !at.After(s.To) }

type slot struct {
	span
	Bar      string
	Says     string
	finished int
	raised   int
}

type tally struct {
	finished, raised, landed, complied, past, unaided int
	leads, restores                                   []time.Duration
	checked, met, unmet, untold                       int
}

func (t tally) judged() int { return t.finished + t.past }

type record struct {
	now, was tally
	before   span
	slots    []slot
	strays   []store.StateFigure
	past     []engine.Stray
	aided    []store.StateFigure
	unmet    []unmet
}

type unmet struct {
	story *engine.Item
	engine.Criterion
}

func newRecord(until time.Time, days int) *record {
	long, n := time.Duration(days)*day, days
	if days == 1 {
		n = 24
	}
	from, each := until.Add(-long), long/time.Duration(n)
	r := &record{before: span{from.Add(-long), from}}
	for i := range n {
		at := from.Add(time.Duration(i) * each)
		r.slots = append(r.slots, slot{span: span{at, at.Add(each)}})
	}
	return r
}

func (r *record) of(at time.Time) *tally {
	switch {
	case r.slot(at) != nil:
		return &r.now
	case r.before.holds(at):
		return &r.was
	}
	return &tally{}
}

func (r *record) slot(at time.Time) *slot {
	if i := slices.IndexFunc(r.slots, func(s slot) bool { return s.holds(at) }); i >= 0 {
		return &r.slots[i]
	}
	return nil
}

func (k *kept) homesOf(repository string, carries []engine.Carried) (homes []string) {
	if repository != "" {
		return []string{repository}
	}
	for _, c := range carries {
		if story := k.small(c.Item); story != nil && !slices.Contains(homes, story.Repository) {
			homes = append(homes, story.Repository)
		}
	}
	return homes
}

func (k *kept) belongs(it *engine.Item, repository string) bool {
	return slices.Contains(k.homesFor(it), k.home(repository))
}

func (k *kept) homesFor(it *engine.Item) (all []string) {
	homes := k.homesOf(it.Repository, it.Carries)
	if len(homes) == 0 {
		homes = []string{""}
	}
	for _, name := range homes {
		if name = k.home(name); !slices.Contains(all, name) {
			all = append(all, name)
		}
	}
	return all
}

func (k *kept) rules() *engine.Set {
	return cmp.Or(k.applied.Sets[k.applied.Current], &engine.Set{})
}

func (k *kept) ours() []string {
	names := k.rules().Own
	if a := k.rules().Applies; a != nil && a.Repository != "" && !slices.Contains(names, a.Repository) {
		return append(slices.Clone(names), a.Repository)
	}
	return names
}

func (k *kept) own() string {
	ours := k.ours()
	if len(ours) != 0 && !slices.Contains(ours, k.name) && slices.Contains(k.rules().Repositories, k.name) {
		return ours[0]
	}
	return k.name
}

func (k *kept) home(repository string) string {
	if repository == "" || slices.Contains(k.ours(), repository) {
		return k.own()
	}
	return repository
}

func (k *kept) homes() []string {
	own := k.own()
	return append(slices.DeleteFunc(slices.Clone(k.rules().Repositories), func(name string) bool { return k.home(name) == own }), own)
}

func (k *kept) finished(it *engine.Item) bool { return k.ends(it.Ended, it.Step) }

func (k *kept) ends(ended bool, step string) bool {
	return ended && slices.Contains(k.rules().Depends.MetBy, step)
}

func (k *kept) fault(category string) bool {
	return slices.Contains(k.rules().Rules.Faults, category)
}

func aStory(it *engine.Item) bool { return it != nil && !it.IsTask() && it.Trial == nil }

func (k *kept) records(days int) map[string]*record {
	if made := k.figures[days]; made != nil {
		return made
	}
	metBy, since := k.rules().Depends.MetBy, k.last.Add(-2*time.Duration(days)*day)
	queued := map[string]bool{}
	found, err := k.live.Figures(since, metBy, k.rules().Rules.Faults, k.check() != nil)
	k.fails(err)
	k.since = found.Since
	for _, it := range found.Stories {
		k.until(it.Raised, it.Entered)
	}
	for _, run := range found.Landed {
		k.until(run.Entered)
	}
	all := map[string]*record{}
	for _, name := range k.homes() {
		all[name] = newRecord(k.last, days)
	}
	for _, repository := range found.Queued {
		queued[k.home(repository)] = true
	}
	for _, it := range found.Stories {
		home := k.home(it.Repository)
		if r := all[home]; r != nil {
			k.count(r, it, queued[home])
		}
	}
	for _, run := range found.Landed {
		counted := map[string]bool{}
		for _, repository := range run.Homes {
			home := k.home(repository)
			if r := all[home]; r != nil && !counted[home] {
				counted[home] = true
				r.of(run.Entered).landed++
			}
		}
	}
	for _, s := range found.Strays {
		r := all[k.home(s.Repository)]
		if r == nil {
			continue
		}
		if s.Explained == "" {
			r.of(s.Reached).past++
		}
		if r.slot(s.Reached) != nil {
			r.past = append(r.past, s)
		}
	}
	k.checked(all, found.Checks, since)
	k.figures[days] = all
	return all
}

func (k *kept) until(all ...time.Time) {
	for _, at := range all {
		if at.After(k.last) {
			k.last = at
		}
	}
}

type check struct {
	engine.Checked
	item, of string
}

func foundIn(e ledger.Event) []engine.Criterion {
	var r engine.Result
	json.Unmarshal([]byte(e.Evidence), &r)
	return r.Criteria
}

func (k *kept) check() *engine.Independent {
	if c := k.rules().Criteria; c != nil {
		return c.Check
	}
	return nil
}

func (k *kept) checked(all map[string]*record, rows []store.ItemTale, since time.Time) {
	by := k.check()
	if by == nil {
		return
	}
	type once struct {
		of *tally
		id string
	}
	seen := map[once]bool{}
	var proven []check
	var ids []string
	var named []uint64
	for _, r := range rows {
		for _, c := range r.Checks {
			if by.Judges(c.Step, c.Gate) && c.At.After(since) {
				proven, named = append(proven, check{Checked: c, item: r.ID}), append(named, c.Event, c.Worded)
			}
		}
	}
	k.fails(k.asksFor(named))
	for i, c := range proven {
		of, _ := by.Names(engine.TextOf(k.said[c.Worded]))
		proven[i].of = of
		ids = append(ids, of, c.item)
	}
	slices.SortFunc(proven, func(a, b check) int { return cmp.Compare(b.Event, a.Event) })
	k.meets(ids...)
	for _, c := range proven {
		if k.small(c.item).Trial != nil {
			continue
		}
		id := cmp.Or(c.of, c.item)
		it := k.small(id)
		if !aStory(it) || !k.finished(it) {
			continue
		}
		r := all[k.home(it.Repository)]
		if r == nil {
			continue
		}
		t := r.of(c.At)
		if seen[once{t, id}] {
			continue
		}
		seen[once{t, id}] = true
		t.checked++
		for _, one := range foundIn(k.said[c.Event]) {
			switch one.Verdict {
			case engine.Met:
				t.met++
			case engine.NotMet:
				if t.unmet++; t == &r.now {
					r.unmet = append(r.unmet, unmet{it, one})
				}
			default:
				t.untold++
			}
		}
	}
}

func (t tally) sample() string {
	return fmt.Sprintf("Stories checked: %d, finished: %d. Criteria checked: %d, could not be told: %d.", t.checked, t.finished, t.met+t.unmet+t.untold, t.untold)
}

func (k *kept) count(r *record, it store.StateFigure, queued bool) {
	fault, finished := k.fault(it.Category), k.ends(it.Ended, it.Stands)
	if fault && (!it.Ended || finished) {
		r.of(it.Raised).raised++
		if s := r.slot(it.Raised); s != nil {
			s.raised++
		}
	}
	if !finished {
		return
	}
	t := r.of(it.Entered)
	t.finished++
	s := r.slot(it.Entered)
	if s != nil {
		s.finished++
	}
	if s != nil || r.before.holds(it.Entered) {
		if !it.Breached {
			t.complied++
		} else if s != nil {
			r.strays = append(r.strays, it)
		}
		if !slices.ContainsFunc(it.Visited, func(step string) bool { return slices.Contains(k.rules().Rules.Help, step) }) {
			t.unaided++
		} else if s != nil {
			r.aided = append(r.aided, it)
		}
	}
	if !queued {
		t.landed++
	}
	if !it.First.IsZero() {
		t.leads = append(t.leads, it.Entered.Sub(it.First))
	}
	if fault {
		t.restores = append(t.restores, it.Entered.Sub(it.Raised))
	}
}

func (k *kept) helped(it *engine.Item) (all []string) {
	way := k.tale(it.ID).Ways
	for i, v := range way {
		if v.Skipped || !slices.Contains(k.rules().Rules.Help, v.Step) || i > 0 && way[i-1].Step == v.Step {
			continue
		}
		text := "began at " + v.Step
		if i > 0 {
			by := "Satelle"
			if v.Hand {
				by = "hand"
			}
			text = fmt.Sprintf("%s to %s, moved by %s", way[i-1].Step, v.Step, by)
		}
		if !slices.Contains(all, text) {
			all = append(all, text)
		}
	}
	return all
}

func middle(all []time.Duration) (float64, bool) {
	n := len(all)
	if n == 0 {
		return 0, false
	}
	slices.Sort(all)
	return float64(all[(n-1)/2]+all[n/2]) / 2, true
}

func long(v float64) string {
	switch d := time.Duration(v); {
	case d < time.Minute:
		return fmt.Sprintf("%.0fs", d.Seconds())
	case d < time.Hour:
		return fmt.Sprintf("%.0fm", d.Minutes())
	case d < 2*day:
		return fmt.Sprintf("%.1fh", d.Hours())
	}
	return fmt.Sprintf("%.1fd", v/float64(day))
}

func whole(v float64) string { return fmt.Sprintf("%.0f", v) }

func percent(v float64) string { return whole(v) + "%" }

func share(v float64) string { return percent(math.Floor(v)) }

type over struct {
	Name string
	Wide int
}

type column struct {
	Name   string
	How    string
	less   bool
	faults bool
	help   bool
	all    bool
	plain  bool
	says   func(float64) string
	of     func(tally) (float64, bool)
	open   func(standing) int
}

type standing struct{ works, waits, faults int }

var columns = []column{
	{Name: "Lead time", How: "middle time from first work to finished", less: true, says: long, of: func(t tally) (float64, bool) { return middle(t.leads) }},
	{Name: "Deploys", How: "finished runs of a queue; with no queue, finished stories", says: whole, of: func(t tally) (float64, bool) { return float64(t.landed), true }},
	{Name: "Change failure", How: "faults raised for each hundred finished stories", less: true, faults: true, says: percent, of: func(t tally) (float64, bool) {
		return 100 * float64(t.raised) / float64(max(t.finished, 1)), t.finished != 0
	}},
	{Name: "Time to restore", How: "middle time from raising a fault to finished", less: true, faults: true, says: long, of: func(t tally) (float64, bool) { return middle(t.restores) }},
	{Name: "Throughput", How: "finished stories", says: whole, of: func(t tally) (float64, bool) { return float64(t.finished), true }},
	{Name: "In work", How: "open stories that do not wait to start", open: func(s standing) int { return s.works }},
	{Name: "Waiting", How: "open stories that wait to start", open: func(s standing) int { return s.waits }},
	{Name: "Open faults", How: "open stories of a fault category", faults: true, open: func(s standing) int { return s.faults }},
	{Name: "Compliance", How: "finished stories that passed every step and check of their workflow; stops, holds and ways back do not count against it, and a commit that reached the branch without a story counts as one that did not comply until a person explains it", all: true, says: share, of: func(t tally) (float64, bool) {
		return 100 * float64(t.complied) / float64(max(t.judged(), 1)), t.judged() != 0
	}},
	{Name: "Unaided", How: "finished stories that never were at a step at which a story waits for help; asking for help is not a fault", help: true, plain: true, says: share, of: func(t tally) (float64, bool) {
		return 100 * float64(t.unaided) / float64(max(t.finished, 1)), t.finished != 0
	}},
	{Name: "Criteria", How: "criteria that an independent check found met, of those it could tell, in finished stories checked in the period", says: share, of: func(t tally) (float64, bool) {
		return 100 * float64(t.met) / float64(max(t.met+t.unmet, 1)), t.met+t.unmet != 0
	}},
}

type before struct{ Sign, Tone, Word, Text string }

func (c column) figure(t tally) (string, float64, bool) {
	v, ok := c.of(t)
	if !ok {
		return noneOf, 0, false
	}
	return c.says(v), v, true
}

func (c column) compared(r *record) *before {
	now, v, ok := c.figure(r.now)
	was, old, had := c.figure(r.was)
	b := &before{Text: was}
	switch better := (v < old) == c.less; {
	case !ok && !had:
		return nil
	case !ok || !had:
		return b
	case now == was:
		b.Sign, b.Word = "=", "the same"
		return b
	case c.plain && v < old:
		b.Word = "lower"
	case c.plain:
		b.Word = "higher"
	case better:
		b.Tone, b.Word = toneGood, "better"
	default:
		b.Tone, b.Word = toneBad, "worse"
	}
	b.Sign = "↑"
	if v < old {
		b.Sign = "↓"
	}
	return b
}

func (k *kept) standings() map[string]standing {
	all := map[string]standing{}
	for _, e := range k.placed {
		if !aStory(e.it) {
			continue
		}
		s := all[k.home(e.it.Repository)]
		if e.kind == engine.InStart {
			s.waits++
		} else {
			s.works++
		}
		if k.fault(e.it.Category) {
			s.faults++
		}
		all[k.home(e.it.Repository)] = s
	}
	return all
}

type board struct {
	at      string
	days    int
	Until   time.Time
	Periods []place
	Ends    bool
	Faults  bool
	Help    bool
	Checked bool
	Short   bool
}

func (b board) here() string { return b.at }

func performance(k *kept, r *http.Request) (string, any, bool) {
	b := board{at: k.to(atPerformance), days: usual, Ends: len(k.rules().Depends.MetBy) != 0, Faults: len(k.rules().Rules.Faults) != 0, Help: len(k.rules().Rules.Help) != 0, Checked: k.check() != nil}
	for _, days := range periods {
		if r.URL.Query().Get("days") == fmt.Sprint(days) {
			b.days = days
		}
	}
	for _, days := range periods {
		b.Periods = append(b.Periods, place{Label: many(days, "day"), Href: fmt.Sprintf("%s?days=%d", b.at, days), Active: days == b.days})
	}
	k.records(b.days)
	b.Until = k.last
	b.Short = k.since.After(k.last.Add(-2 * time.Duration(b.days) * day))
	return "Performance", b, true
}

func many(n int, name string) string {
	if n == 1 {
		return "1 " + name
	}
	return fmt.Sprintf("%d %ss", n, name)
}

func (p page) Performance() table {
	b := p.Content.(board)
	t := p.table(atPerformance, "")
	t.Name, t.Over, t.Tells = "Performance", []over{{"Delivery", 4}, {"Flow", 4}, {"Process", 2}, {"Quality", 1}}, slices.Clone(columns)
	records, standings := p.kept.records(b.days), p.kept.standings()
	if b.Ends && b.Checked {
		var sum tally
		for _, r := range records {
			sum.checked, sum.finished = sum.checked+r.now.checked, sum.finished+r.now.finished
			sum.met, sum.unmet, sum.untold = sum.met+r.now.met, sum.unmet+r.now.unmet, sum.untold+r.now.untold
		}
		t.Tells[len(columns)-1].How += ". " + sum.sample()
	}
	for _, name := range p.kept.homes() {
		key, of := kindRepository+"-"+name, records[name]
		r := p.row(cell{}, key, viewAt(atPerformance, key)+"?days="+fmt.Sprint(b.days), name)
		for _, c := range columns {
			made := cell{Class: "figure", Label: c.Name, Text: noneOf}
			switch {
			case c.faults && !b.Faults, c.help && !b.Help:
			case c.open != nil:
				made.Text = fmt.Sprint(c.open(standings[name]))
			case b.Ends:
				text, v, ok := c.figure(of.now)
				if made.Text = text; c.all && ok && v < 100 {
					made.Alert = toneBad
				}
				if !b.Short && p.Partly() == "" {
					made.Was = c.compared(of)
				}
			}
			r.Cells = append(r.Cells, made)
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) showRepository(r *item, name string) {
	_, content, _ := performance(p.kept, &http.Request{URL: &url.URL{RawQuery: p.query.Encode()}})
	b, q := content.(board), p.keptIn()
	of := p.kept.records(b.days)[name]
	q.Set("days", fmt.Sprint(b.days))
	for _, name := range []string{"strays", "past", "unmet"} {
		if p.query.Has(name) {
			q.Set(name, p.query.Get(name))
		}
	}
	r.Fields = []field{{Label: "Period", Text: "the last " + many(b.days, "day")}}
	if !b.Ends {
		r.Fields = append(r.Fields, past(of, q))
		return
	}
	r.Says = p.Partly()
	top := 0
	for _, s := range of.slots {
		top = max(top, s.finished)
	}
	for _, s := range of.slots {
		blocks := s.finished
		if top > lights {
			blocks = (s.finished*lights + top - 1) / top
		}
		s.Bar, s.Says = strings.Repeat(light, blocks), fmt.Sprintf("%d finished", s.finished)
		if b.Faults {
			s.Says += ", " + many(s.raised, "fault") + " raised"
		}
		r.Slots = append(r.Slots, s)
	}
	raised := noneOf
	if b.Faults {
		raised = fmt.Sprint(of.now.raised)
	}
	r.Fields = append(r.Fields, field{Label: "Finished", Text: fmt.Sprint(of.now.finished)}, field{Label: "Faults raised", Text: raised},
		field{Label: "Complied", Text: fmt.Sprintf("%d of %d", of.now.complied, of.now.judged())})
	if len(of.strays) != 0 {
		r.Fields = append(r.Fields, p.strays(of, q))
	}
	r.Fields = append(r.Fields, past(of, q))
	if !b.Help {
		r.Fields = append(r.Fields, field{Label: "Unaided", Text: noneOf})
	} else {
		r.Fields = append(r.Fields, field{Label: "Unaided", Text: fmt.Sprintf("%d of %d", of.now.unaided, of.now.finished)})
		if len(of.aided) != 0 {
			r.Fields = append(r.Fields, p.aided(of.aided))
		}
	}
	if b.Checked {
		r.Fields = append(r.Fields, field{Label: "Checked", Text: of.now.sample()})
	}
	if len(of.unmet) != 0 {
		r.Fields = append(r.Fields, p.unmet(of, q))
	}
}

func (p page) unmet(of *record, q url.Values) field {
	list := field{Label: "Not met"}
	var shown []unmet
	shown, list.part = cut(of.unmet, some, q, "unmet")
	list.at = "#unmet"
	bugs := map[string][]chip{}
	if tag := p.kept.check().Bug; tag != "" {
		var tags []string
		for _, u := range shown {
			tags = append(tags, tag+":"+u.story.ID+"/"+u.Name)
		}
		ids, err := p.kept.live.Tagged(tags)
		p.kept.fails(err)
		p.kept.meets(ids...)
		for _, id := range ids {
			it := p.kept.small(id)
			for _, name := range it.Tags {
				if of, ok := strings.CutPrefix(name, tag+":"); ok {
					bugs[of] = append(bugs[of], chip{Href: p.Story(id), Text: cmp.Or(it.Title, id)})
				}
			}
		}
	}
	for _, u := range shown {
		list.List = append(list.List, point{Href: p.Story(u.story.ID), Text: u.Name + ": " + cmp.Or(u.story.Title, u.story.ID), Note: u.Shown, Chips: bugs[u.story.ID+"/"+u.Name]})
	}
	return list
}

func lastFirst(all []store.StateFigure) {
	slices.SortFunc(all, func(a, b store.StateFigure) int {
		return cmp.Or(b.Entered.Compare(a.Entered), cmp.Compare(a.ID, b.ID))
	})
}

func (p page) listed(it *engine.Item, notes []string) point {
	return point{Href: p.Story(it.ID), Text: cmp.Or(it.Title, it.ID), Note: strings.Join(notes, "; ")}
}

func (k *kept) figured(all []store.StateFigure) []*engine.Item {
	var ids []string
	for _, one := range all {
		ids = append(ids, one.ID)
	}
	k.talesOf(ids...)
	return k.items(ids...)
}

func (p page) strays(of *record, q url.Values) field {
	lastFirst(of.strays)
	strays := field{Label: "Did not comply"}
	var shown []store.StateFigure
	shown, strays.part = cut(of.strays, some, q, "strays")
	strays.at = "#strays"
	for _, it := range p.kept.figured(shown) {
		strays.List = append(strays.List, p.listed(it, missing(p.kept.breaches(it))))
	}
	return strays
}

func past(of *record, q url.Values) field {
	f := field{Label: "Without a story"}
	if len(of.past) == 0 {
		f.Text = "nothing reached the branch without a story"
		return f
	}
	slices.SortFunc(of.past, func(a, b engine.Stray) int {
		return cmp.Or(b.Reached.Compare(a.Reached), cmp.Compare(b.Event, a.Event))
	})
	var shown []engine.Stray
	shown, f.part = cut(of.past, some, q, "past")
	f.at = "#past"
	for _, s := range shown {
		note := fmt.Sprintf("commit %.12s by %s at %s", s.Commit, s.Author, utc(s.At))
		if s.Explained != "" {
			note += "; " + s.Explained
		}
		f.List = append(f.List, point{Text: cmp.Or(s.Subject, s.Commit), Note: note})
	}
	return f
}

func (p page) aided(all []store.StateFigure) field {
	lastFirst(all)
	aided := field{Label: "Had help"}
	for _, it := range p.kept.figured(all[:min(newest, len(all))]) {
		aided.List = append(aided.List, p.listed(it, p.kept.helped(it)))
	}
	if rest := len(all) - newest; rest > 0 {
		aided.List = append(aided.List, point{Text: fmt.Sprintf("and %d more", rest)})
	}
	return aided
}

func missing(breaches []engine.Breach) (all []string) {
	for _, b := range breaches {
		all = append(all, b.Step+": "+b.Missing)
	}
	return all
}
