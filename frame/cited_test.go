package frame_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

func sum(s string) string { return factory.BlobDigest([]byte(s)) }

func evidence(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func digests(cs []frame.Citation) []string {
	out := []string{}
	for _, c := range cs {
		out = append(out, c.Digest)
	}
	return out
}

func TestCitedOnlyByNamedFieldsOfKnownOperationsAC2(t *testing.T) {
	result := factory.CheckResult{Gate: "review", Output: sum("out"), Command: sum("command is not a blob field"),
		Reviews:  []factory.ReviewAttempt{{Prompt: sum("p"), Context: sum("c"), Output: sum("o"), Session: sum("session")}},
		Findings: []factory.Finding{{ID: "F1", Text: sum("finding text")}}}
	step := factory.TrainStep{Step: factory.StepLanded, Evidence: sum("land"), Output: sum("conflict"), Why: sum("why"),
		Results: []factory.CheckResult{{Gate: "it", Output: sum("it out"), Reviews: []factory.ReviewAttempt{{Prompt: sum("ip"), Context: sum("ic"), Output: sum("io")}}}}}
	cases := []struct {
		name string
		e    factory.Event
		want []string
	}{
		{"gate.result", factory.Event{Operation: factory.OpGateResult, Evidence: evidence(t, result)},
			[]string{sum("out"), sum("p"), sum("c"), sum("o")}},
		{"train.step", factory.Event{Operation: factory.OpTrainStep, Evidence: evidence(t, step)},
			[]string{sum("land"), sum("conflict"), sum("it out"), sum("ip"), sum("ic"), sum("io")}},
		{"policy.apply", factory.Event{Operation: "policy.apply", Evidence: evidence(t, map[string]string{"tree": sum("tree"), "digest": sum("digest")})},
			[]string{sum("tree")}},
		{"story.import", factory.Event{Operation: "story.import", Evidence: evidence(t, map[string]any{"history": sum("history"),
			"attachments": []any{sum("a1"), map[string]string{"name": "plan.md", "sha256": sum("a2")}}, "body": sum("body")})},
			[]string{sum("history"), sum("a1"), sum("a2")}},
		{"a field holding more than a digest", factory.Event{Operation: factory.OpGateResult,
			Evidence: evidence(t, factory.CheckResult{Output: "see " + sum("x")})}, []string{}},
		{"a digest of upper-case hex", factory.Event{Operation: "policy.apply",
			Evidence: `{"tree":"sha256:` + "ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789" + `"}`}, []string{}},
		{"park reason", factory.Event{Operation: factory.OpPark, Evidence: evidence(t, map[string]string{"why": sum("x")})}, []string{}},
		{"story.cancel why", factory.Event{Operation: factory.OpStoryCancel, Evidence: evidence(t, map[string]string{"why": sum("x")})}, []string{}},
		{"request question", factory.Event{Operation: "request.new", Evidence: evidence(t, map[string]string{"question": sum("x")})}, []string{}},
		{"request answer", factory.Event{Operation: "request.answer", Evidence: evidence(t, map[string]string{"answer": sum("x")})}, []string{}},
		{"an unknown operation with a known field name", factory.Event{Operation: "item.note", Evidence: evidence(t, map[string]string{"output": sum("x"), "tree": sum("x")})}, []string{}},
		{"not JSON", factory.Event{Operation: factory.OpGateResult, Evidence: sum("x")}, []string{}},
	}
	for _, c := range cases {
		if got := digests(frame.Cited(c.e)); !slices.Equal(got, c.want) {
			t.Errorf("AC2: %s cites %v, want %v", c.name, got, c.want)
		}
	}
	gates := frame.Cited(cases[0].e)
	if gates[0].Gate != "review" || gates[0].Field != "output" || gates[1].Field != "reviews.prompt" {
		t.Errorf("AC2: a gate.result citation is not labelled by its gate and field: %+v", gates)
	}
	all := frame.CitedBy([]factory.Event{cases[0].e, cases[6].e})
	if len(all) != 4 || all[sum("x")] {
		t.Errorf("AC2: CitedBy %v", all)
	}
}

func TestSessionDirAC3AStoredSessionLogIsCitedAsTheItemsEvidence(t *testing.T) {
	l := factory.SessionLog{Session: "sto_a-2", Epoch: 2, Log: sum("log"), Bytes: 3}
	got := frame.Cited(factory.Event{Operation: factory.OpSessionLogStored, Evidence: evidence(t, l)})
	if len(got) != 1 || got[0].Digest != sum("log") || got[0].Field != "log" {
		t.Fatalf("AC3: a stored session log cites %+v", got)
	}
	if !frame.CitedBy([]factory.Event{{Operation: factory.OpSessionLogStored, Evidence: evidence(t, l)}})[sum("log")] {
		t.Fatal("AC3: CitedBy omits the stored session log")
	}
}
