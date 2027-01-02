package engine

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	bySessionField = "BySession"
	leadingKept    = 30 * 24 * time.Hour
)

type Leading struct {
	ID string
	At time.Time
}

type taking struct {
	ID    string
	Took  []string `json:",omitempty"`
	Left  []string `json:",omitempty"`
	Leads bool     `json:",omitempty"`
}

type Remaining struct {
	Keys []string
	Item string
	Step string
	Says string
}

func (by Actor) onlyAsks(op string) bool {
	return by.Wish == 0 && (isRaise(op) || strings.HasPrefix(op, "question.") ||
		slices.Contains([]string{OpTried, OpAsked, OpTroubleAsked, OpWishTold, OpMessageToMachines}, op))
}

func (it *Item) takenBy(session string) bool {
	return it != nil && session != "" && slices.Contains(it.Took, session)
}

func (s State) leads(session string) bool {
	return slices.ContainsFunc(s.Leading, func(l Leading) bool { return l.ID == session })
}

func TakenIn(state State, session string) (all []string) {
	for _, id := range state.Live {
		if state.Items[id].takenBy(session) {
			all = append(all, id)
		}
	}
	return all
}

func (d decider) taking(by Actor, all []entry) []*taking {
	if !by.session() || by.Session == "" {
		return nil
	}
	takes, waits := make([]*taking, len(all)), d.matters(Presence{There: true})
	for i, n := range all {
		if by.onlyAsks(n.op) || strings.HasPrefix(n.op, "host.") && n.op != OpLed {
			continue
		}
		t := &taking{ID: by.Session}
		if left, leaves := n.payload.(leaving); leaves {
			t.Left = []string{n.item}
			for _, c := range d.state.Orchestrating {
				if by.mine(c) && c.Item != "" && slices.Contains(left.Left, c.What) {
					t.Left = include(t.Left, c.Item)
				}
			}
			t.Left = slices.DeleteFunc(t.Left, func(id string) bool { return !d.mayTake(id) })
		} else {
			on, other := d.touches(by, n, waits, func(Matter) bool { return false })
			for _, m := range on {
				other = append(other, Begun{What: m.What, Item: m.Item})
			}
			for _, o := range other {
				if d.mayTake(o.Item) {
					t.Took = include(t.Took, o.Item)
				}
			}
			t.Leads = len(on) != 0 || d.onFactory(n)
		}
		if len(t.Took)+len(t.Left) != 0 || t.Leads {
			takes[i] = t
		}
	}
	return takes
}

func (d decider) mayTake(id string) bool {
	it := d.state.Items[id]
	return it != nil && it.Trial == nil
}

func (d decider) onFactory(n entry) bool {
	if v, raised := n.payload.(Created); raised {
		return v.Queue != "" || v.Schedule != ""
	}
	return d.state.Items[n.item] == nil
}

func (f *folder) taken(e ledger.Event) error {
	if e.ActorKind != ledger.KindAgent || !strings.Contains(e.Evidence, `"`+bySessionField+`"`) {
		return nil
	}
	var t *taking
	if err := with(e, func(v struct{ BySession *taking }) { t = v.BySession }); err != nil || t == nil || t.ID == "" {
		return err
	}
	for _, id := range t.Took {
		if it := f.item(id); it != nil && !it.Ended {
			it.Took = include(slices.Clone(it.Took), t.ID)
		}
	}
	for _, id := range t.Left {
		if it := f.item(id); it != nil {
			it.Took = slices.DeleteFunc(slices.Clone(it.Took), func(session string) bool { return session == t.ID })
		}
	}
	if !t.Leads {
		return nil
	}
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	f.state.Leading = append(slices.DeleteFunc(slices.Clone(f.state.Leading), func(l Leading) bool {
		return l.ID == t.ID || at.Sub(l.At) > leadingKept
	}), Leading{t.ID, at})
	return nil
}

func (d decider) counts(by Actor, m Matter) bool {
	if !by.session() || by.Session == "" {
		return true
	}
	if d.mayTake(m.Item) && !d.state.Items[m.Item].Ended {
		return d.state.Items[m.Item].takenBy(by.Session)
	}
	return d.state.leads(by.Session)
}

func (b *Book) Remains(by Actor, p Presence) ([]Remaining, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.sync(); err != nil || by.Session == "" {
		return nil, err
	}
	return b.deciding().remains(by.Session, p), nil
}

func (d decider) ofOthers(id, session string) bool {
	it := d.state.Items[id]
	return it != nil && len(it.Took) != 0 && !it.takenBy(session)
}

func (d decider) halts(p Progress, id, session string, from ...string) bool {
	s := p.Of(id)
	if s == nil || slices.Contains(from, id) {
		return len(from) != 0
	}
	return s.By == "" || s.By == ByAgent || slices.ContainsFunc(s.Items, func(on string) bool {
		return !d.ofOthers(on, session) && d.halts(p, on, session, append(slices.Clone(from), id)...)
	})
}

func (d decider) withAgent(what, item string) bool {
	return slices.ContainsFunc(d.state.Orchestrating, func(c Begun) bool {
		return c.about(what, item) && d.stands(c.Task, c.Session)
	})
}

func (d decider) remains(session string, p Presence) (all []Remaining) {
	progress, leads := ProgressOf(d.applied, d.state, d.now), d.state.leads(session)
	for _, id := range TakenIn(d.state, session) {
		if d.halts(progress, id, session) && !d.withAgent(id, id) {
			it := d.state.Items[id]
			all = append(all, Remaining{[]string{it.since()}, id, it.Step, progress.Of(id).Says})
		}
	}
	for _, m := range d.matters(p) {
		it := d.state.Items[m.Item]
		if !it.takenBy(session) && (!leads || d.ofOthers(m.Item, session)) || d.withAgent(m.What, m.Item) {
			continue
		}
		r := Remaining{Keys: []string{m.What}, Says: m.says()}
		if it != nil && !it.Ended {
			r.Item, r.Step = it.ID, it.Step
			if m.What == it.ID {
				r.Keys = []string{it.since()}
			}
			if !m.message && d.halts(progress, it.ID, session) {
				r.Says = progress.Of(it.ID).Says
			}
		}
		if what, since := m.kept(); (m.queue != "" || m.schedule != "") && since.Before(d.now) {
			r.Keys = []string{what + " " + since.UTC().Format(time.RFC3339Nano)}
		}
		i := slices.IndexFunc(all, func(o Remaining) bool { return r.Item != "" && o.Item == r.Item })
		if i < 0 {
			all = append(all, r)
			continue
		}
		if all[i].Keys = include(all[i].Keys, r.Keys[0]); !strings.Contains(all[i].Says, r.Says) {
			all[i].Says += "; " + r.Says
		}
	}
	return all
}

func (it *Item) since() string { return it.ID + " " + strconv.FormatUint(it.EnteredBy, 10) }

func (m Matter) says() string {
	_, unnumbered := strconv.ParseUint(m.What, 10, 64)
	what, _ := m.kept()
	switch {
	case m.schedule != "":
	case m.queue != "":
		what = "queue " + what
	case m.message:
		what = "message " + what
	case unnumbered == nil:
		what = "action " + what
	}
	return what + " waits for the " + Orchestrator + ": " + m.Title
}
