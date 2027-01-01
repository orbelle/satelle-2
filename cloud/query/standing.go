package query

import (
	"slices"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	StandsRunning      = "runs"
	StandsWaiting      = "waits"
	StandsPerson       = engine.ForPerson
	StandsOrchestrator = engine.ForOrchestrator
	StandsOnHold       = engine.ForHold
	StandsInQueue      = "queued"
)

type Stand struct {
	Group   string
	Attempt *engine.Attempt
	Call    *engine.OpenCall
	Aside   engine.Aside
	OnHold  bool
	Held    bool
}

type Standing struct {
	Items map[string][]Stand
	Due   []Stand
	Held  []engine.Held
}

func groupFor(who string) string {
	if who == engine.ForOrchestrator || who == engine.ForHold {
		return who
	}
	return StandsPerson
}

func asked(it *engine.Item) string {
	if it.Trial != nil {
		return StandsOrchestrator
	}
	return StandsPerson
}

func callOf(it *engine.Item) (stand Stand, open bool) {
	c := it.Call
	if c == nil || c.For == engine.ForReview {
		return stand, false
	}
	stand = Stand{Group: StandsOrchestrator, Call: c, OnHold: it.Paused != nil}
	switch {
	case stand.OnHold && !it.AsksOnHold():
		stand.Group = StandsOnHold
	case c.For == engine.ForPerson:
		stand.Group = asked(it)
	}
	return stand, true
}

func (f *Facts) standsOf(it *engine.Item) (all []Stand) {
	if call, open := callOf(it); open {
		all = append(all, call)
	}
	for _, r := range f.Runs(it) {
		if r.Kind != engine.KindPerson {
			all = append(all, Stand{Group: StandsRunning, Attempt: &r.Attempt})
		}
	}
	for _, open := range attempts(it) {
		switch {
		case open.Kind == engine.KindPerson:
			all = append(all, Stand{Group: asked(it), Attempt: &open})
		case open.Worker == "":
			all = append(all, Stand{Group: StandsWaiting, Attempt: &open})
		}
	}
	return all
}

func (f *Facts) Standing(due []engine.Action) Standing {
	s := Standing{Items: map[string][]Stand{}, Held: engine.Holding(f.Applied, f.State, f.At)}
	held := map[string]bool{}
	for _, h := range s.Held {
		held[h.ID] = true
	}
	for _, id := range f.State.Order {
		if all := f.standsOf(f.State.Items[id]); len(all) != 0 {
			s.Items[id] = all
		}
	}
	for _, a := range due {
		s.Due = append(s.Due, f.dueOf(a, s.Items[a.Item], held[a.Item]))
	}
	return s
}

func (f *Facts) dueOf(a engine.Action, others []Stand, held bool) Stand {
	stand := Stand{Group: StandsWaiting}
	switch {
	case a.Item == "" && a.Kind == engine.KindOffer:
		stand.Group = groupFor(a.Person)
		return stand
	case a.Item == "":
		stand.Group = StandsInQueue
		return stand
	case a.Kind == engine.KindCheck:
		stand.Group = ""
		return stand
	case a.Kind != engine.KindWait:
		return stand
	case held:
		stand.Group, stand.Held = "", true
		return stand
	}
	aside, set := engine.SetAside(f.Applied, f.State, a.Item)
	if call, open := callOf(f.State.Items[a.Item]); open {
		call.Aside = aside
		return call
	}
	elsewhere := slices.ContainsFunc(others, func(o Stand) bool { return o.Group != StandsWaiting })
	switch {
	case set:
		stand.Group, stand.Aside, stand.OnHold = groupFor(aside.For), aside, aside.OnHold
	case a.Attempt != 0 || elsewhere:
		stand.Group = ""
	}
	return stand
}
