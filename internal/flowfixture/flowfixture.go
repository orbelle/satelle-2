package flowfixture

import (
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

const Revision = "abcdef1234567890"

type builder struct {
	s   *factory.State
	now time.Time
}

func (b *builder) Day(d, h int) time.Time {
	return b.now.Add(time.Duration(d-20)*24*time.Hour + time.Duration(h)*time.Hour)
}

func (b *builder) event(at time.Time, op, subject, station, evidence string) {
	b.s.Events = append(b.s.Events, factory.Event{Sequence: uint64(len(b.s.Events) + 1), At: at.UTC().Format(time.RFC3339Nano),
		Actor: "satelle", Operation: op, Subject: subject, Station: station, Evidence: evidence})
}

type move struct {
	day, hour   int
	op, station string
}

func (b *builder) story(id string, d, h int, moves ...move) {
	it := &factory.Item{ID: id, Kind: "story", Member: "self", Workflow: "delivery", Fields: map[string]string{"title": id}}
	b.s.Items[id] = it
	b.event(b.Day(d, h), "story.new", id, "", "{}")
	b.event(b.Day(d, h), "item.place", id, "backlog", "{}")
	it.Station = "backlog"
	for _, m := range moves {
		evidence := `{"revision":"r"}`
		if m.op == factory.OpReturn {
			evidence = `{"from":"unit","to":"code","gate":"unit","findings":[{"id":"unit-broken","text":"t"}]}`
		}
		b.event(b.Day(m.day, m.hour), m.op, id, m.station, evidence)
		it.Station = m.station
	}
	it.Done = it.Station == "done"
}

func Flow() kernel.Flow {
	return kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]kernel.Station{
		"backlog": {Next: "code"}, "code": {Next: "unit"}, "unit": {Gates: []string{"unit"}, Failure: "code", Next: "done"},
		"done": {Terminal: true}}}
}

func Day(now time.Time, d, h int) time.Time { return (&builder{now: now}).Day(d, h) }

func Ledger(now time.Time, window, stale string, limit int) *factory.State {
	b := &builder{s: &factory.State{Blank: true, Items: map[string]*factory.Item{}}, now: now}
	b.s.Config.Name = "app"
	b.s.Policy = &factory.AppliedPolicy{Revision: Revision, Name: "app", Mode: "observe",
		Workflows: map[string]kernel.Flow{"delivery": Flow()}, Members: map[string]string{"self": "delivery"},
		OpenLimit: limit, FlowWindow: window, StaleAge: stale}
	adv, ret := factory.OpAdvance, factory.OpReturn
	b.story("sto_c", 1, 0, move{2, 0, adv, "code"}, move{3, 0, adv, "unit"}, move{11, 0, adv, "done"})
	b.story("sto_f", 5, 0, move{6, 0, adv, "code"})
	b.story("sto_a", 10, 6, move{11, 0, adv, "code"}, move{12, 0, adv, "unit"}, move{12, 12, ret, "code"},
		move{13, 0, adv, "unit"}, move{14, 0, adv, "done"})
	b.story("sto_b", 12, 0, move{13, 0, adv, "code"}, move{15, 0, adv, "unit"}, move{16, 0, adv, "done"})
	b.story("sto_d", 14, 0)
	b.story("sto_e", 18, 0, move{18, 12, adv, "code"})
	b.event(b.Day(15, 0), "policy.apply", Revision, "", "{}")
	b.s.Sequence = uint64(len(b.s.Events))
	return b.s
}
