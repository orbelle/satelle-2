package engine

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func needed(set *Set, it Item, brings bool, queues ...string) string {
	it.ID, it.Version = "sto_1", "now"
	state := State{Items: map[string]*Item{it.ID: &it}, Order: []string{it.ID}}
	return strings.Join(Needs(Applied{Current: "now", Sets: map[string]*Set{"now": set}}, state, it.ID, brings, func(name string) bool { return slices.Contains(queues, name) }), " ")
}

func TestAC2AnItemNeedsOnlyWhatItCanStillReach(t *testing.T) {
	t.Parallel()
	set := loaded(t, factoryDir)
	set.Gates["security"] = Gate{Review: "security-review", Agents: []string{"guard"}, When: When{Tag: "risk:high"}}
	began := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		it   Item
		want string
	}{
		{Item{Workflow: "delivery", Step: "backlog"}, "coder planner reviewer"},
		{Item{Workflow: "delivery", Step: "code"}, "coder reviewer"},
		{Item{Workflow: "delivery", Step: "approval", Began: began}, "coder reviewer"},
		{Item{Workflow: "delivery", Step: "approval", Tags: []string{"risk:high"}}, "coder guard reviewer"},
		{Item{Workflow: "article", Step: "draft"}, "reviewer writer"},
		{Item{Workflow: "article", Step: "publish"}, ""},
	} {
		if got := needed(set, c.it, false, "release"); got != c.want {
			t.Errorf("AC2: %s at %s with %v needs %q and not %q", c.it.Workflow, c.it.Step, c.it.Tags, got, c.want)
		}
	}
}

func TestAC2EachWayOnFromAStepCounts(t *testing.T) {
	t.Parallel()
	bug := When{Category: "bug"}
	set := &Set{
		Workflows: map[string]Workflow{
			"one": {Start: "left", Stuck: "stuck", Steps: map[string]Step{
				"left":    {Agent: "left", Pass: "a"},
				"a":       {Agent: "step", Gates: [][]string{{"g", "other"}}, Needs: []string{"n"}, Queue: "q", Pass: "skipped", Fail: "failed", Hold: &Hold{To: "held"}},
				"skipped": {Agent: "skipped", When: bug, Fail: "unseen", Pass: "touched"},
				"touched": {Agent: "touched", When: When{Paths: []string{"docs/**"}}, Stuck: "own", Pass: "done"},
				"failed":  {Agent: "failed"},
				"held":    {Agent: "held"},
				"stuck":   {Agent: "stuck"},
				"own":     {Agent: "own"},
				"routed":  {Agent: "routed"},
				"unseen":  {Agent: "unseen"},
				"park":    {Park: true, Pass: "unseen"},
				"done":    {End: true},
			}, Routes: []Route{
				{From: []string{Any}, To: "routed", Gates: [][]string{{"r"}}},
				{From: []string{"a"}, To: "unseen", When: bug, Gates: [][]string{{"other"}}},
				{From: []string{"a"}, To: "park"},
				{From: []string{"left", "park"}, To: "unseen"},
			}},
			"two": {Start: "b", Steps: map[string]Step{"b": {Agent: "queue", Queue: "far", Pass: "b"}, "alone": {Agent: "unseen"}}},
			"far": {Start: "c", Steps: map[string]Step{"c": {Agent: "far", Queue: "q"}}},
		},
		Gates: map[string]Gate{"g": {Agents: []string{"gate", "step"}}, "r": {Agents: []string{"route"}}, "n": {Agents: []string{"needed"}},
			"other": {Agents: []string{"unseen"}, When: bug}},
		Queues: map[string]Queue{"q": {Workflow: "two"}, "far": {Workflow: "far"}},
	}
	const own = "failed gate held needed own route routed step stuck touched"
	for want, queues := range map[string][]string{
		own: {"q", "far"},
		"failed gate held needed own queue route routed step stuck touched":     {"far"},
		"failed far gate held needed own queue route routed step stuck touched": nil,
	} {
		names := strings.Fields(want)
		slices.Sort(names)
		if got := needed(set, Item{Workflow: "one", Step: "a"}, false, queues...); got != strings.Join(names, " ") {
			t.Errorf("AC2: with the queues %v it needs %q and not %q", queues, got, names)
		}
	}
	if got := needed(set, Item{Workflow: "one", Step: "skipped"}, false); strings.Contains(got, "skipped") {
		t.Errorf("AC2: a step that will be skipped counts: %q", got)
	}
	if got := needed(set, Item{Workflow: "one", Step: "skipped", Began: time.Unix(1, 0)}, false); !strings.Contains(got, "skipped") || !strings.Contains(got, "unseen") {
		t.Errorf("AC2: a step that has begun does not count: %q", got)
	}
}

func TestAC3WhatBringsTheChangeNeedsOnlyWhatComesAfter(t *testing.T) {
	t.Parallel()
	set := loaded(t, factoryDir)
	revision := Revision{ID: "r1", Paths: []string{".satelle/agents.toml"}}
	passed := Outcome{Verdict: Passed, Version: "now", Revision: revision}
	it := Item{Workflow: "substrate", Step: "apply", Revision: revision, Results: map[string]Outcome{"review#0": passed}}
	want := func(what string, it Item, brings bool, want string) {
		t.Helper()
		if got := needed(set, it, brings); got != want {
			t.Errorf("AC3: %s needs %q and not %q", what, got, want)
		}
	}
	want("the story that brings the change", it, true, "")
	want("another story at the same step", it, false, "coder reviewer")

	flow := set.Workflows["substrate"]
	apply := flow.Steps["apply"]
	apply.Pass = "tell"
	flow.Steps["apply"] = apply
	flow.Steps["tell"] = Step{Agent: "writer", Needs: []string{"review"}, Gates: [][]string{{"facts", "elsewhere"}}, Pass: "done", Fail: "propose"}
	set.Gates["facts"] = Gate{Review: "fact-check", Agents: []string{"checker"}}
	set.Gates["elsewhere"] = Gate{Review: "fact-check", Agents: []string{"stranger"}, When: When{Paths: []string{"docs/**"}}}
	want("with a later step that uses an agent, it", it, true, "checker writer")
	it.Results = nil
	want("without a review that stands, it", it, true, "checker reviewer writer")

	waits := Item{Workflow: "delivery", Step: "approved", Revision: revision}
	set.Workflows["release"].Steps["merge"] = Step{Agent: "merger"}
	want("a story that waits in its queue", waits, true, "merger")
	waits.Task = "tsk_1"
	want("a story that its task carries", waits, true, "")
}
