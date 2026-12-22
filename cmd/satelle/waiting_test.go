package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host"
)

const one = "[waiting]\nmin = 1\nmax = 1\nlast = \"2d\"\nwindow = \"1d\"\ntags = [\"urgent\"]\n\n[depends]"

func TestWaitingStoryAboveTheLimitIsRefusedAndNotRecordedAC3(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", "[depends]", one)
	w.story("Part one", "a text")
	before := w.ok("log")
	w.refused("waiting at the first step: 1, limit: 1, finished in the last 24h0m0s: 0; try again when 1 of them have gone on",
		"story", "new", filepath.Join(w.stage, "story.toml"))
	if after := w.ok("log"); after != before || len(w.items()) != 1 {
		t.Fatalf("the refused story is recorded:\n%s", after)
	}
}

func TestWaitingStoryLetInAboveTheLimitIsInTheLogAC4(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", "[depends]", one)
	w.story("Part one", "a text")
	id := w.story("Part two", "a text", `repository = "child"`, `tags = ["urgent"]`)
	if log := w.ok("log", id); !strings.Contains(log, "let in above the limit, tag = urgent; waiting at the first step: 1, limit: 1") {
		t.Fatal(log)
	}
}

func TestWaitingLimitIsShownByStatusAC6(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", "[depends]", one)
	w.story("Part one", "a text")
	s, line := w.status(), "waiting at the first step: 1, limit: 1, finished in the last 24h0m0s: 0"
	if out := w.ok("status"); !strings.Contains(out, "\n"+line+"\n") {
		t.Fatal(out)
	}
	if rows := frame(s, nil, 80, 24); !slices.Contains(rows, line) {
		t.Fatal(strings.Join(rows, "\n"))
	}
	if slices.ContainsFunc(s.Waits, func(l host.Line) bool { return l.Item == "" }) {
		t.Fatalf("%+v", s.Waits)
	}
	if i := s.Intake; i == nil || i.Waiting != 1 || i.Limit != 1 || i.Finished != 0 || i.Window.String() != "24h0m0s" {
		t.Fatalf("%+v", i)
	}

	free := newWorld(t)
	free.story("Part one", "a text")
	if out := free.ok("status") + free.ok("status", "--json"); strings.Contains(out, "limit") || strings.Contains(out, "Intake") {
		t.Fatal(out)
	}
}
