package main

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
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

func TestStatusSaysThatTheBacklogIsFullAndWhy(t *testing.T) {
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
	if want := `(?s)\nfield is full, says gate space: 2 wait, and that is enough\nwaits for room, the first in line first: ` + outside + ", " + other + `\n.*\n  ` + root + ` +field +\S+ +Root +\d+s\n(    [^\n]*\n)*    holds 1 back\n`; !regexp.MustCompile(want).MatchString(out) || strings.Contains(out, "finish next") {
		t.Error(out)
	}

	bug := w.story("Bug", "a text", `repository = "child"`, `category = "bug"`)
	w.at("field", bug)
	if above := w.status().Next.Above; len(above) != 1 || above[0].ID != bug || above[0].Reason != "the site is down" {
		t.Errorf("%+v", above)
	}
	if out := w.ok("status"); !regexp.MustCompile(`(?s), let in above the limit: 1\n.*\n  ` + bug + ` +field +\S+ +Bug +\d+s\n(    [^\n]*\n)*    let in above the limit \d+s ago: the site is down\n`).MatchString(out) {
		t.Error(out)
	}

	if out := w.ok("order", other, outside); !strings.Contains(out, "the order is "+other+", "+outside) {
		t.Error(out)
	}
	w.until("the order is shown", func() bool {
		n := w.status().Next
		return n.Full != nil && slices.Equal(n.Full.Waits, []string{other, outside})
	})
	shows := func(id string, lines ...string) {
		t.Helper()
		out := w.ok("status")
		for _, line := range lines {
			if !regexp.MustCompile(`\n  ` + id + ` [^\n]*\n(    [^\n]*\n)*    [^\n]*` + line).MatchString(out) {
				t.Errorf("under %s there is no %q:\n%s", id, line, out)
			}
		}
	}
	shows(other, "place 1 in the order: it goes first\n", "room at field")
	shows(outside, "place 2 in the order\n", "room at field")
	w.ok("move", bug, "dropped", "no")
	w.ok("move", leaf, "dropped", "no")
	w.at("field", other)
	w.at("door", outside)
	shows(other, "place 1 in the order: it goes first\n", "nobody")
	w.ok("move", other, "dropped", "no")
	shows(outside, "place 1 in the order: it goes first\n")
	w.stop()
}

func TestTheOrderIsSetFromTheCommandLine(t *testing.T) {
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
	if err := factory.MayAct(factory.Caller{Inside: "script"}, "order"); err == nil {
		t.Error("a script of the factory may set the order")
	}
}

func TestWaitingStoriesAreShownInTwoNumbers(t *testing.T) {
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
}
