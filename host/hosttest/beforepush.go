package hosttest

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	Guarded  = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"make\"\nbefore_push = [\"clean\"]\npass = \"last\"\nfail = \"mend\"\n[steps.mend]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n"
	Cleanly  = "[[workflows.rule]]\nworkflow = \"small\"\n[gates.clean]\ncommand = \"clean\"\n"
	SameMade = "#!/bin/sh\nset -e\necho made > made\ngit add made\nGIT_AUTHOR_DATE=2026-01-02T03:04:05Z GIT_COMMITTER_DATE=2026-01-02T03:04:05Z git commit --quiet -m made\n"
)

func ResultsIn(t *testing.T, events []ledger.Event, id string) (found []engine.Result) {
	t.Helper()
	for _, e := range events {
		if e.Subject == id && e.Operation == engine.OpFinished {
			var r engine.Result
			Must(t, json.Unmarshal([]byte(e.Evidence), &r))
			found = append(found, r)
		}
	}
	return found
}

func (w *Trial) Prejudged(id string) (verdicts []string) {
	w.T.Helper()
	events, err := w.Store.Read(0)
	Must(w.T, err)
	for _, r := range ResultsIn(w.T, events, id) {
		for _, p := range r.BeforePush {
			verdicts = append(verdicts, p.String())
		}
	}
	return verdicts
}

func Has(t *testing.T, repository, commit string) bool {
	t.Helper()
	return factory.Tree{Dir: repository}.Commit(t.Context(), commit) != ""
}

func (w *Trial) RefsOf(kind string) string {
	w.T.Helper()
	return Git(w.T, w.Child, "for-each-ref", "--format=%(refname)", "refs/satelle/"+kind+"/")
}

func (w *Trial) Works(ctx context.Context, id string, do work.Runner) engine.Report {
	w.T.Helper()
	w.Recorded(id)
	a := w.Begin(id, w.Me())
	for !a.Works() {
		a = w.Begin(id, w.Me())
	}
	r := w.Runner(do).Run(ctx, a)
	if ctx.Err() != nil {
		Must(w.T, w.Book.Lapse(id, w.Me(), "stopped", factory.Satelle))
		return r
	}
	now, err := w.After(w.T.Context(), a, r)
	Must(w.T, err)
	Must(w.T, w.Book.Finish(engine.Result{Item: id, Visit: a.Visit, Gate: a.Gate, Part: a.Part, Attempt: a.Attempt, Revision: a.Revision.ID, After: &now, Report: r}, factory.Satelle))
	return r
}

func (w *Trial) Interrupted(id string, do work.Runner) (made string) {
	w.T.Helper()
	ctx, stop := context.WithCancel(w.T.Context())
	w.Works(ctx, id, func(ctx context.Context, a engine.Action) (engine.Report, error) {
		r, err := do(ctx, a)
		made = Git(w.T, w.WorkDir(id), "rev-parse", "HEAD")
		stop()
		return r, err
	})
	return made
}

func (w *Trial) ItemNow(id string) engine.Item {
	w.T.Helper()
	it, err := w.Item(id)
	Must(w.T, err)
	return it
}
