package hosttest

import (
	"slices"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (w *Trial) Begin(id, worker string) engine.Action {
	w.T.Helper()
	due, err := w.Book.Due()
	Must(w.T, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
	if i < 0 {
		w.T.Fatalf("nothing of %s is due: %+v", id, due)
	}
	Must(w.T, w.Book.Do(due[i], factory.Satelle, worker))
	return due[i]
}

const OldRemotes = `[remotes.far]
check = "hire"
start = "hire"
stop = "hire"
limit = 1
after = "1s"
idle = "4s"
life = "1h"
silent = "1h"
every = "1s"
script_time = "30s"
tries = 1
labels = ["heavy"]
`
