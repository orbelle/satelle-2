package hosttest

import (
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host/work"
)

func (w *Trial) Round(began time.Time) {
	w.T.Helper()
	look := &work.Watch{F: w.Factory.Factory.Factory.Factory, Began: began, Tell: func(what string) { w.T.Error(what) }, Asking: map[string]bool{}}
	Must(w.T, look.Look(w.T.Context()))
	look.All.Wait()
}

func (w *Trial) KeptOf(name string) cloud.Agent {
	w.T.Helper()
	kept, err := w.Checked()
	Must(w.T, err)
	return kept[name]
}
