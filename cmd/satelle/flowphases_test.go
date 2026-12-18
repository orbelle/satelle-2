package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC1AC2AC3SatelleFlowPrintsTimePerStationAndTheSameFiguresAsJSON(t *testing.T) {
	f, repo, project := flowRepo(t, 5)
	for _, name := range []string{"a", "b"} {
		p, _ := writeStory(t, repo, "stories/"+name+".md", name)
		if err := storyNew(context.Background(), f.Dir, project, "coder", p, ""); err != nil {
			t.Fatal(err)
		}
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	stories := s.Stories()
	for _, it := range stories {
		if _, err := f.ConfirmStory("bob", it.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.CancelStory("bob", stories[0].ID, "not needed", ""); err != nil {
		t.Fatal(err)
	}
	g := globals{dir: filepath.Join(project, "runtime")}
	out, err := stdout(t, func() error { return flowCommand([]string{"--json"}, g) })
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Phases *factory.Phases `json:"phases"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Phases == nil {
		t.Fatalf("AC3: flow --json has no phases (%v):\n%s", err, out)
	}
	if r.Phases.Window != "7d" {
		t.Fatalf("AC1: the default window is %q", r.Phases.Window)
	}
	from, _ := time.Parse(time.RFC3339, r.Phases.From)
	to, _ := time.Parse(time.RFC3339, r.Phases.To)
	if to.Sub(from) != 7*24*time.Hour {
		t.Fatalf("AC1: the default window runs %s to %s", r.Phases.From, r.Phases.To)
	}
	if s, err = f.Snapshot(); err != nil {
		t.Fatal(err)
	}
	want := s.PhasesOf(from.Add(time.Second), to.Add(time.Second), "7d")
	if !reflect.DeepEqual(r.Phases.Stations, want.Stations) || !reflect.DeepEqual(r.Phases.Slowest, want.Slowest) ||
		!reflect.DeepEqual(r.Phases.Returns, want.Returns) || r.Phases.Lead != want.Lead {
		t.Fatalf("AC3: flow --json %+v, the fold %+v", r.Phases, want)
	}
	if len(want.Stations) != 1 || want.Stations[0].Station != "backlog" || want.Stations[0].Visits != 1 {
		t.Fatalf("AC1: the cancelled story's visit: %+v", want.Stations)
	}
	text, err := stdout(t, func() error { return flowCommand([]string{"--window", "12h"}, g) })
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"time per station over the last 12h (",
		"  delivery/backlog (wait, 1 visits): waiting median 0 p90 0 total 0 min",
		"slowest stories (lead time, rounds, minutes per phase):",
		"returns to rework by gate and finding:",
	} {
		if !strings.Contains(text, line) {
			t.Fatalf("AC1, AC2: flow lacks %q:\n%s", line, text)
		}
	}
	for _, bad := range []string{"0d", "7", "soon"} {
		if _, err := stdout(t, func() error { return flowCommand([]string{"--window", bad}, g) }); err == nil {
			t.Fatalf("AC1: --window %s was accepted", bad)
		}
	}
}
