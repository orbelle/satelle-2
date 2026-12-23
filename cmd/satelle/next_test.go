package main

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
)

const (
	spaceScript = "#!/bin/sh\nset -- $SATELLE_READY $SATELLE_DEPENDENT\nif [ \"$SATELLE_CATEGORY\" = bug ]; then echo above > \"$SATELLE_ANSWER\"; echo \"the site is down\"; exit 0; fi\n[ $# -lt 2 ] || { echo \"$# wait, and that is enough\"; exit 1; }\n"
	yardFlow    = `name = "yard"
start = "door"
waits = "field"

[steps.door]
gates = ["space"]
pass = "field"

[steps.field]
person = "nobody"
pass = "finished"

[steps.finished]
end = true

[steps.dropped]
end = true

[[route]]
from = ["*"]
to = "dropped"

[gates.space]
command = "space"
room = "7d"
`
)

func newYard(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.write(w.path("workflows/yard.toml"), yardFlow)
	w.write(w.path("scripts/space"), spaceScript)
	w.must(os.Chmod(w.path("scripts/space"), 0o755))
	w.edit("workflows/factory.toml", `default = "delivery"`, `default = "yard"`)
	w.commit(w.factory, "A yard")
	w.ok("apply")
	return w
}

func TestAC4StatusSaysThatTheBacklogIsFullAndWhy(t *testing.T) {
	t.Parallel()
	w := newYard(t)
	w.serve()
	root := w.story("Root", "a text")
	w.at("field", root)
	leaf := w.story("Leaf", "a text", `repository = "child"`, fmt.Sprintf("tags = [\"after:%s\"]", root))
	w.at("field", leaf)
	outside, other := w.story("Outside", "a text"), w.story("Other", "a text")
	w.until("both wait for room", func() bool { n := w.status().Next; return n.Full != nil && len(n.Full.Waits) == 2 })
	if full := w.status().Next.Full; full.Step != "field" || full.Gate != "space" || full.Reason != "2 wait, and that is enough" || !slices.Equal(full.Waits, []string{outside, other}) {
		t.Errorf("%+v", full)
	}
	out := w.ok("status")
	if want := `(?s)\nfinish next\n  field +is full\n    gate space says: 2 wait, and that is enough\n    waits for room, the first in line first: ` + outside + ", " + other + `\n  ` + root + ` .*holds 1 back.*for \d`; !regexp.MustCompile(want).MatchString(out) {
		t.Error(out)
	}

	bug := w.story("Bug", "a text", `repository = "child"`, `category = "bug"`)
	w.at("field", bug)
	if above := w.status().Next.Above; len(above) != 1 || above[0].ID != bug || above[0].Reason != "the site is down" {
		t.Errorf("%+v", above)
	}
	if out := w.ok("status"); !regexp.MustCompile(`(?s), let in above the limit: 1\n.*\nlet in above the limit\n  ` + bug + ` .*Bug +field +the site is down +for \d`).MatchString(out) {
		t.Error(out)
	}

	if out := w.ok("order", other, outside); !strings.Contains(out, "the order is "+other+", "+outside) {
		t.Error(out)
	}
	w.until("the order is shown", func() bool {
		n := w.status().Next
		return n.Full != nil && slices.Equal(n.Full.Waits, []string{other, outside})
	})
	w.ok("move", bug, "dropped", "no")
	w.ok("move", leaf, "dropped", "no")
	w.at("field", other)
	w.at("door", outside)
	w.stop()
}

func TestAC6TheOrderIsSetFromTheCommandLine(t *testing.T) {
	t.Parallel()
	w := newYard(t)
	one, two := w.story("One", "a text"), w.story("Two", "a text")
	if out, err := w.run("order"); err == nil || !strings.Contains(out, "satelle COMMAND") {
		t.Errorf("%v %s", err, out)
	}
	w.refused("is named twice", "order", one, one)
	w.refused("there is no item sto_none", "order", "sto_none")
	w.ok("order", two, one)
	if log := w.ok("log"); !strings.Contains(log, "line.ordered") {
		t.Error(log)
	}
	if err := host.MayAct(host.Caller{Inside: "script"}, "order"); err == nil {
		t.Error("a script of the factory may set the order")
	}
}

func TestAC5WaitingStoriesAreShownInTwoNumbers(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	if out := w.ok("status"); strings.Contains(out, "ready to start") {
		t.Error(out)
	}
	one := w.story("One", "a text")
	w.story("Two", "a text", `repository = "child"`, fmt.Sprintf("tags = [\"after:%s\"]", one))
	w.story("Three", "a text", `repository = "child"`, fmt.Sprintf("tags = [\"after:%s\"]", one))
	s := w.status()
	if s.Next.Ready != 1 || s.Next.Dependent != 2 || s.Intake != nil {
		t.Errorf("%+v", s.Next)
	}
	const line = "ready to start: 1, waiting for another story: 2"
	if out := w.ok("status"); !strings.Contains(out, "\n"+line+"\n") {
		t.Error(out)
	}
	if rows := frame(s, nil, 80, 24); !slices.Contains(rows, line) {
		t.Error(strings.Join(rows, "\n"))
	}
}

func TestAC3StatusAndTheScreenShowWhatToFinishNext(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	busy, halted := w.story("Busy", "a text"), w.story("Halted", "a text")
	for _, id := range []string{busy, busy, halted} {
		w.story("Later", "a text", `repository = "child"`, fmt.Sprintf("tags = [\"after:%s\"]", id))
	}
	w.ok("move", halted, "blocked", "which", "one")
	want := `(?s)\nfinish next\n  ` + halted + ` +Halted +blocked +holds 1 back, is stopped or needs a person +for \d[^\n]*\n  ` + busy + ` +Busy +backlog +holds 2 back +for \d`
	if out := w.ok("status"); !regexp.MustCompile(want).MatchString(out) {
		t.Error(out)
	}

	s := busyWith(3)
	rows := frame(s, nil, 80, 24)
	text := strings.Join(rows, "\n")
	if len(rows) != 24 || slices.ContainsFunc(rows, func(row string) bool { return cells(row) > 80 }) {
		t.Errorf("it does not fit:\n%s", text)
	}
	if !regexp.MustCompile(`(?s)\nfinish next 4[^\n]*\n  field .*is full[^\n]*\n    gate space says: 9 wait`).MatchString(text) || strings.Index(text, "finish next") > strings.Index(text, "\nruns ") {
		t.Errorf("the screen is\n%s", text)
	}
}

func busyWith(n int) host.Status {
	s := busy(1)
	s.Next = &engine.Next{Ready: 1, Dependent: 8, Full: &engine.Full{Step: "field", Gate: "space", Reason: "9 wait " + strings.Repeat("and more ", 20), Waits: []string{"sto_x"}}}
	for i := range n {
		s.Next.Stories = append(s.Next.Stories, engine.Blocker{ID: fmt.Sprintf("sto_%d", i), Title: strings.Repeat("long ", 30), Step: "code", Holds: 3, Since: time.Now()})
	}
	return s
}

func TestAC9StatusShowsHowManyWereLetInAndWhy(t *testing.T) {
	t.Parallel()
	s := busy(0)
	s.Next = &engine.Next{Ready: 3, Above: []engine.Above{{ID: "sto_a", Title: "Bug", Step: "code", At: time.Now().Add(-time.Hour), Reason: "the site is down"}, {ID: "sto_b", Step: "code", Reason: "it is small"}}}
	text := strings.Join(frame(s, nil, 80, 24), "\n")
	for _, want := range []string{"\nready to start: 3, waiting for another story: 0, let in above the limit: 2\n", "\nlet in above the limit 2\n", "the site is down", "it is small"} {
		if !strings.Contains(text, want) {
			t.Errorf("the screen does not say %q:\n%s", want, text)
		}
	}
}
