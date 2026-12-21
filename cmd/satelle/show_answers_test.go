package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

func TestShowAnswersAC3ShowListsEachAnswerWithTheHoldItAnswered(t *testing.T) {
	f, ids := showLedger(t)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	id := ids["Queued"]
	resume := func(seq uint64, at, by, why string) factory.Event {
		data, _ := json.Marshal(map[string]any{"hold": "infra-charter", "cause": factory.ResumeRounds, "station": "code", "to": "code",
			"person": by, "why": why})
		return factory.Event{Sequence: seq, At: at, Actor: by, Operation: factory.OpResume, Subject: id, Station: "code", Evidence: string(data)}
	}
	s.Events = append(s.Events,
		factory.Event{Sequence: 90, At: "2026-12-21T00:10:00Z", Operation: factory.OpHold, Subject: id, Station: "code"},
		resume(91, "2026-12-21T00:20:00Z", "orchestrator", "the change adds the Postgres database"),
		factory.Event{Sequence: 92, At: "2026-12-21T00:30:00Z", Operation: factory.OpHold, Subject: id, Station: "code"},
		resume(93, "2026-12-21T00:40:00Z", "bob", "the owner ruled the size increase on sto_1"))
	v, err := buildShow(s, id, time.Now(), noBlobs)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	writeShow(&b, v)
	out := b.String()
	want := "answers:\n" +
		"  #91 2026-12-21T00:20:00Z by orchestrator\n" +
		"    hold:   infra-charter at code (rounds), held #90 2026-12-21T00:10:00Z\n" +
		"    answer: the change adds the Postgres database\n" +
		"  #93 2026-12-21T00:40:00Z by bob\n" +
		"    hold:   infra-charter at code (rounds), held #92 2026-12-21T00:30:00Z\n" +
		"    answer: the owner ruled the size increase on sto_1\n"
	if !strings.Contains(out, want) {
		t.Fatalf("AC3: show lacks the answers with their holds:\n%s", out)
	}
	if len(v.Answers) != 2 || v.Answers[1].HoldSequence != 92 {
		t.Fatalf("AC3: show --json answers %+v", v.Answers)
	}
	other, err := buildShow(s, ids["Parked"], time.Now(), noBlobs)
	if err != nil {
		t.Fatal(err)
	}
	b.Reset()
	writeShow(&b, other)
	if strings.Contains(b.String(), "answers:") {
		t.Fatalf("AC3: a story with no answers lists answers:\n%s", b.String())
	}
}
