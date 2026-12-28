package engine

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestTheSecretsOfAStepOrGateGoWithEachOfItsCommands(t *testing.T) {
	names := []string{"ONE"}
	set := &Set{
		Workflows: map[string]Workflow{"w": {Name: "w", Start: "a", Steps: map[string]Step{
			"a": {Command: "do", Secrets: names, Gates: [][]string{{"g"}}, Pass: "z"}, "z": {End: true}}}},
		Gates: map[string]Gate{"g": {Ask: "ask", Answer: "answer", Secrets: names}},
	}
	it := &Item{ID: "i", Workflow: "w", Version: "v", Step: "a", Revision: Revision{ID: "r"}, Open: map[string]Attempt{}}
	applied := Applied{Current: "v", Sets: map[string]*Set{"v": set}}
	next := func(command string) {
		t.Helper()
		due := Decide(applied, State{Items: map[string]*Item{"i": it}, Order: []string{"i"}, Live: []string{"i"}}, time.Now())
		if len(due) != 1 || due[0].Command != command || !slices.Equal(due[0].Secrets, names) {
			t.Fatalf("%+v is due and not %s with its secrets", due, command)
		}
	}
	next("do")
	it.Work = &Outcome{Verdict: Passed}
	next("ask")
	it.Open["g#0"] = Attempt{Asked: true}
	next("answer")
}

func TestASetWithNoSecretsIsWrittenAsBefore(t *testing.T) {
	data, err := json.Marshal(loaded(t, factoryDir))
	if err != nil || strings.Contains(string(data), "Secrets") || strings.Contains(string(data), "From\":{") || strings.Contains(string(data), "Offers") {
		t.Fatalf("%v: %s", err, data)
	}
}
