package query_test

import (
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

func TestAnOpenItemStandsInOneGroup(t *testing.T) {
	t.Parallel()
	const runs, waits, person, orchestrator, hold, queue = query.StandsRunning, query.StandsWaiting, query.StandsPerson, query.StandsOrchestrator, query.StandsOnHold, query.StandsInQueue
	attempt := func(kind engine.Kind, worker string) func(*engine.Item) {
		return func(it *engine.Item) {
			it.Open = map[string]engine.Attempt{"": {Action: engine.Action{Item: it.ID, Kind: kind, Attempt: 1, Worker: worker}, Started: noon}}
		}
	}
	call := func(c engine.OpenCall) func(*engine.Item) {
		return func(it *engine.Item) { c.ID, c.At, it.Call = 30, noon, &c }
	}
	paused := func(it *engine.Item) { it.Paused = &engine.Pause{At: noon} }
	tried := func(it *engine.Item) { it.Trial = &engine.Trial{Commit: "beef"} }
	process := func(it *engine.Item) { it.Process = true }
	wait := engine.Action{Kind: engine.KindWait}
	for name, c := range map[string]struct {
		step   string
		with   []func(*engine.Item)
		due    engine.Action
		stands []string
		rests  string
	}{
		"an agent works on it":                                 {step: "open", with: []func(*engine.Item){attempt(engine.KindAgent, "nut")}, due: wait, stands: []string{runs}},
		"something outside answers":                            {step: "open", with: []func(*engine.Item){attempt(engine.KindAsk, "")}, due: wait, stands: []string{waits}, rests: waits},
		"a step asks a person":                                 {step: "open", with: []func(*engine.Item){attempt(engine.KindPerson, "")}, due: wait, stands: []string{person}},
		"a step of a trial asks a person":                      {step: "open", with: []func(*engine.Item){attempt(engine.KindPerson, ""), tried}, due: wait, stands: []string{orchestrator}},
		"an action is for a person":                            {step: "open", with: []func(*engine.Item){call(engine.OpenCall{For: engine.ForPerson})}, due: wait, stands: []string{person}, rests: person},
		"an action of a trial is for a person":                 {step: "open", with: []func(*engine.Item){call(engine.OpenCall{For: engine.ForPerson}), tried}, due: wait, stands: []string{orchestrator}, rests: orchestrator},
		"an action is for the orchestrator":                    {step: "open", with: []func(*engine.Item){call(engine.OpenCall{For: engine.ForOrchestrator})}, due: wait, stands: []string{orchestrator}, rests: orchestrator},
		"an action is reviewed":                                {step: "open", with: []func(*engine.Item){call(engine.OpenCall{For: engine.ForReview})}, due: wait, rests: waits},
		"an action of a story about the process":               {step: "open", with: []func(*engine.Item){call(engine.OpenCall{For: engine.ForPerson}), process}, due: wait, stands: []string{person}, rests: person},
		"it is on hold":                                        {step: "open", with: []func(*engine.Item){paused}, due: wait, rests: hold},
		"it is on hold and asks":                               {step: "open", with: []func(*engine.Item){call(engine.OpenCall{For: engine.ForPerson}), paused}, due: wait, stands: []string{person}, rests: person},
		"a story about the process is on hold and asks":        {step: "open", with: []func(*engine.Item){call(engine.OpenCall{For: engine.ForPerson}), process, paused}, due: wait, stands: []string{person}, rests: person},
		"it is on hold and what it asks waits for room":        {step: "open", with: []func(*engine.Item){call(engine.OpenCall{For: engine.ForPerson, Waits: 31}), paused}, due: wait, stands: []string{hold}, rests: hold},
		"it is on hold and is a trial that asks":               {step: "open", with: []func(*engine.Item){call(engine.OpenCall{For: engine.ForPerson}), tried, paused}, due: wait, stands: []string{hold}, rests: hold},
		"it is parked":                                         {step: "shut", due: wait, rests: person},
		"its work is due":                                      {step: "open", due: engine.Action{Kind: engine.KindAgent, Attempt: 1}, rests: waits},
		"an answer from outside is looked for":                 {step: "open", with: []func(*engine.Item){attempt(engine.KindAsk, "")}, due: engine.Action{Kind: engine.KindCheck, Attempt: 1}, stands: []string{waits}},
		"a queue offers a person to start":                     {due: engine.Action{Kind: engine.KindOffer, Person: engine.ForPerson}, rests: person},
		"a queue offers the orchestrator to start":             {due: engine.Action{Kind: engine.KindOffer, Person: engine.ForOrchestrator}, rests: orchestrator},
		"a queue can be started early or waits for more in it": {due: engine.Action{Kind: engine.KindEarly}, rests: queue},
	} {
		f := facts()
		if c.step != "" {
			it := story("sto_a", c.step, time.Hour)
			for _, change := range c.with {
				change(it)
			}
			f, c.due.Item = facts(it), it.ID
		}
		got := f.Standing([]engine.Action{c.due})
		var stands []string
		for _, s := range got.Items["sto_a"] {
			stands = append(stands, s.Group)
		}
		if !slices.Equal(stands, c.stands) || got.Due[0].Group != c.rests {
			t.Errorf("%s: it stands in %q and what is due in %q, and not in %q and %q", name, stands, got.Due[0].Group, c.stands, c.rests)
		}
	}
}

func TestStatusListsAStoryOnHoldThatAsksAlsoOnHoldUnlessItIsAboutTheProcess(t *testing.T) {
	t.Parallel()
	for process, onHold := range map[bool]int{false: 1, true: 0} {
		it := story("sto_a", "open", time.Hour)
		it.Process, it.Paused, it.Call = process, &engine.Pause{At: noon}, &engine.OpenCall{ID: 30, At: noon, For: engine.ForPerson}
		f := facts(it)
		o := query.StatusOf{At: f.At, Crew: query.Crew{Applied: f.Applied, State: f.State}, Due: []engine.Action{{Kind: engine.KindWait, Item: it.ID, Step: it.Step}}}
		s := o.Begin()
		s.Turns(o, make([]query.Turn, 1), query.Asides{})
		if len(s.Actions) != 1 || len(s.OnHold) != onHold || len(s.Waits)+len(s.Person) != 0 {
			t.Errorf("about the process %v: its actions are %+v, and it is listed on hold %+v, as waiting %+v and for a person %+v", process, s.Actions, s.OnHold, s.Waits, s.Person)
		}
	}
}
