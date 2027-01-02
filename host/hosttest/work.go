package hosttest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func (w *Trial) FileOf(id, path string) engine.FileChange {
	w.T.Helper()
	r := w.RevisionOf(id)
	i := slices.Index(r.Paths, path)
	if i < 0 || len(r.Files) != len(r.Paths) {
		w.T.Fatalf("it is not known how %s of %s is changed: %+v", path, id, r)
	}
	return r.Files[i]
}

func Read(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	Must(t, err)
	return string(data)
}

func (w *Trial) CommitChild(files map[string]string) {
	w.T.Helper()
	for name, text := range files {
		Write(w.T, filepath.Join(w.Child, name), text)
	}
	Git(w.T, w.Child, "add", "--all")
	Git(w.T, w.Child, "commit", "--quiet", "-m", "Another story")
}

func (w *Trial) JudgedAt(at engine.Revision) engine.Report {
	w.T.Helper()
	r, err := w.Perform(w.T.Context(), engine.Action{Item: "sto_1", Kind: engine.KindAgent, Agent: "coder", Family: "claude", Skill: "coder", Step: "code", Visit: 1,
		Attempt: 1, Revision: at, Writes: []string{"parts"}, Source: Git(w.T, w.Root, "rev-parse", "HEAD")})
	Must(w.T, err)
	return r
}

func (w *Trial) StepBegun(files map[string]string) (factory.Place, engine.Revision) {
	w.T.Helper()
	w.ApplyNow()
	w.CommitChild(map[string]string{"shared": "first\n2\n3\n4\n5\nlast\n", "alone": "x\n", "dropped": "x\n", "parts/both": "x\n"})
	p := w.Story("sto_1", "child")
	if len(files) != 0 {
		for name, text := range files {
			Write(w.T, filepath.Join(p.Dir, name), text)
		}
		Git(w.T, p.Dir, "add", "--all")
		Git(w.T, p.Dir, "commit", "--quiet", "-m", "An earlier step")
	}
	at := w.RevisionOf("sto_1")
	Must(w.T, p.Begin(w.T.Context(), p.Start(1), at.ID))
	return p, at
}

const ManySteps = `name = "small"
start = "first"
[steps.first]
command = "small"
pass = "plan"
[steps.plan]
command = "small"
gates = ["review"]
pass = "code"
fail = "triage"
[steps.triage]
gates = ["review"]
pass = "code"
[steps.code]
command = "small"
pass = "last"
fail = "plan"
[steps.last]
end = true
[[route]]
from = ["*"]
to = "first"
[[route]]
from = ["*"]
to = "plan"
[[route]]
from = ["*"]
to = "triage"
`

func NewStepped(t *testing.T, flow string, more ...string) *Trial {
	t.Helper()
	w := NewSmall(t)
	files := map[string]string{"workflows/small.toml": flow, "workflows/rules.toml": strings.Replace(Seen, "gates.seen]\ncommand = \"look\"", "gates.review]\ncommand = \"small\"", 1)}
	for i := 0; i < len(more); i += 2 {
		files[more[i]] = more[i+1]
	}
	w.Put(files)
	return w
}

func (w *Trial) StartsAt(what, id, commit string, given engine.Action) {
	w.T.Helper()
	r := w.RevisionOf(id)
	if given.Revision.ID != commit || r.ID != commit || r.Base != commit || len(r.Paths) != 0 {
		w.T.Errorf("%s: %s works from %s, and is at %s with base %s, and not at %s", what, given.Step, given.Revision.ID, r.ID, r.Base, commit)
	}
}

func StartsNone(t *testing.T, started func() []string, look func()) {
	t.Helper()
	var asks []string
	testutil.Until(t, factory.FileTick, "a look at which nothing changed starts no git", func() bool {
		started()
		look()
		asks = started()
		return len(asks) == 0
	}, func() string { return fmt.Sprintf("it starts %q", asks) })
}

func WithCreated(t *testing.T, events []ledger.Event, id string, c engine.Created) []ledger.Event {
	t.Helper()
	applied, _, err := engine.Fold(events)
	Must(t, err)
	c.Version = applied.Current
	text, err := json.Marshal(c)
	Must(t, err)
	last := events[len(events)-1]
	return ledger.Append(events, ledger.Event{At: last.At, Host: last.Host, Actor: factory.Satelle.Name, ActorKind: factory.Satelle.Kind, Subject: id,
		Station: applied.Sets[c.Version].Workflows[c.Workflow].Start, Operation: engine.OpCreated, Evidence: string(text)})
}
