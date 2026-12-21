package judge

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func answered(t *testing.T, seq uint64, at, by, why string) factory.Event {
	t.Helper()
	data, err := json.Marshal(map[string]any{"hold": "charter", "cause": factory.ResumeRounds, "station": "charter", "to": "charter",
		"person": by, "why": why})
	if err != nil {
		t.Fatal(err)
	}
	return factory.Event{Sequence: seq, At: at, Actor: by, Operation: factory.OpResume, Subject: "story", Station: "charter", Evidence: string(data)}
}

func TestAnswersAC2AJudgesPromptCarriesEveryAnswerOnTheStoryNewestLast(t *testing.T) {
	x := suite{p: &policy.Policy{}, state: &factory.State{}, f: &factory.Factory{Dir: t.TempDir()},
		item: &factory.Item{ID: "story", Member: "self", Station: "charter", Fields: map[string]string{"title": "Rotate the bucket key"}}}
	other := answered(t, 7, "2026-12-21T00:25:00Z", "ignored", "not this story")
	other.Subject = "other"
	x.state.Events = []factory.Event{
		{Sequence: 4, At: "2026-12-21T00:10:00Z", Operation: factory.OpHold, Subject: "story", Station: "charter"},
		answered(t, 5, "2026-12-21T00:20:00Z", "orchestrator", "OLDER: the key is a secret of the bucket"),
		{Sequence: 6, Operation: factory.OpHold, Subject: "other", Station: "charter"},
		other,
		{Sequence: 8, At: "2026-12-21T00:30:00Z", Operation: factory.OpHold, Subject: "story", Station: "charter"},
		answered(t, 9, "2026-12-21T00:40:00Z", "owner", "NEWER: the owner ruled it on sto_1"),
	}
	r := review{def: kernel.Gate{Kind: "judge"}, result: factory.CheckResult{Gate: "infra-charter", Kind: "judge", Round: 1}}
	input, err := x.inputs(t.Context(), "", &r, factory.CheckResult{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	older, newer := strings.Index(input, "OLDER: the key is a secret of the bucket"), strings.Index(input, "NEWER: the owner ruled it on sto_1")
	if older < 0 || newer < 0 || older > newer {
		t.Fatalf("AC2: the prompt does not carry both answers newest last:\n%s", input)
	}
	for _, want := range []string{"Answers recorded on the story", "#5 2026-12-21T00:20:00Z by orchestrator to hold charter at charter (rounds), held #4",
		"#9 2026-12-21T00:40:00Z by owner to hold charter at charter (rounds), held #8"} {
		if !strings.Contains(input, want) {
			t.Fatalf("AC2: the prompt lacks %q:\n%s", want, input)
		}
	}
	if strings.Contains(input, "not this story") {
		t.Fatalf("AC2: another story's answer is in the prompt:\n%s", input)
	}
	if story := strings.Index(input, "Story sections:"); story < 0 || story > older {
		t.Fatalf("AC2: the answers come before the story:\n%s", input)
	}
}
