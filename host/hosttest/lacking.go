package hosttest

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

type StoodIn func(context.Context, engine.Action) engine.Report

func (o StoodIn) Run(ctx context.Context, a engine.Action) engine.Report { return o(ctx, a) }

func (w *Trial) TriesOnce(id, who string, do StoodIn) {
	w.T.Helper()
	tried := false
	loop := engine.Loop{Book: w.Book, By: factory.Satelle, Worker: who, Revisions: w.Factory, Every: 5 * time.Millisecond, Tell: func(s string) { w.T.Log(s) },
		NewID: func() (string, error) { return w.NewID("tsk") }, Names: w.NameOf,
		Take: func(a engine.Action) (string, []string) {
			if a.Item != id || tried {
				return "", nil
			}
			tried = true
			return who, nil
		},
		Runners: map[engine.Kind]engine.Runner{engine.KindCommand: do}}
	Must(w.T, loop.Settle(w.T.Context()))
	if it := w.ItemNow(id); !tried || len(it.Open) != 0 {
		w.T.Fatalf("%s was tried: %t, and is %+v", id, tried, it)
	}
}

func RefusesPushes(t *testing.T, bare, why string) {
	t.Helper()
	hook := filepath.Join(bare, "hooks", "pre-receive")
	Write(t, hook, "#!/bin/sh\necho '"+why+"' >&2\nexit 1\n")
	Must(t, os.Chmod(hook, 0o755))
}

func (w *Trial) GoesTo(id string) (who, why string) {
	w.T.Helper()
	who, why, _ = w.Assign(w.T.Context(), engine.Action{Item: id, Step: "first", Kind: engine.KindCommand, Command: "small"})
	return who, why
}
