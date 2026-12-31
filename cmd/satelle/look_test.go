package main

import (
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func TestStatusShowsTheAgeAndTheLastLookOfEachWaitingStory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part one", "a text", `repository = "child"`, `tags = ["after:sto_none"]`)
	gone := w.story("An article", "a text", `category = "article"`)
	w.ok("move", gone, "dropped", "not wanted")
	shows := func(looked string) {
		t.Helper()
		want := `(?m)^backlog 1\n  ` + id + `  backlog  backlog  Part one  \d+[sm]\n(    .*\n)*    raised \d+[sm] ago, ` + looked + `$`
		if out := w.ok("status"); !regexp.MustCompile(want).MatchString(out) || regexp.MustCompile(gone).MatchString(out) {
			t.Fatalf("status is\n%s", out)
		}
	}
	shows("never looked at")
	if s := w.status().Waiting; len(s) != 1 || s[0].ID != id || s[0].Raised.IsZero() || s[0].Looked != nil {
		t.Fatalf("%+v", s)
	}

	w.edit("workflows/delivery.toml", "[steps.backlog]", "[look]\ngate = \"still-wanted\"\nafter = \"2s\"\nto = { keep = \"backlog\" }\n\n[steps.backlog]")
	w.edit("workflows/factory.toml", "[gates.story-shape]", "[gates.still-wanted]\ncommand = \"still-wanted\"\n\n[gates.story-shape]")
	script := w.path("scripts/still-wanted")
	w.write(script, "#!/bin/sh\necho keep > \"$SATELLE_ANSWER\"\n")
	w.must(os.Chmod(script, 0o755))
	w.commit(w.factory, "Look at what waits")
	w.ok("apply")
	id = w.story("Part one", "a text", `repository = "child"`, `tags = ["after:sto_none"]`)
	w.serve()
	of := func() engine.Waited {
		s := w.status().Waiting
		if i := slices.IndexFunc(s, func(s engine.Waited) bool { return s.ID == id }); i >= 0 {
			return s[i]
		}
		return engine.Waited{}
	}
	w.until("it is looked at", func() bool { return of().Looked != nil })
	if s := of(); s.Answer != "keep" || s.Verdict != engine.Passed {
		t.Fatalf("%+v", s)
	}
	want := `(?m)^  ` + id + `  backlog  backlog  Part one  \d+[sm]\n(    .*\n)*    raised \d+[sm] ago, looked at \d+[sm] ago: keep$`
	w.until("status shows when it was looked at", func() bool { return regexp.MustCompile(want).MatchString(w.ok("status")) })

	w.ok("hold", id, "no", "money")
	since := w.status().OnHold[0].Since
	w.until("it is looked at on hold", func() bool { return of().Looked != nil && of().Looked.After(*since) })
	want = `(?m)^On hold 1\n  ` + id + ` .*\n    on hold until it is taken off: no money\n(    .*\n)*    raised \d+[sm] ago, looked at \d+[sm] ago: keep$`
	w.until("status shows it on hold with its last look", func() bool { return regexp.MustCompile(want).MatchString(w.ok("status")) })
}
