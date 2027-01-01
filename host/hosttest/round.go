package hosttest

import "github.com/orbelle/satelle/v2/engine"

func (w *Trial) Applies(commit string) error {
	var set engine.Set
	w.Book.View(func(applied engine.Applied, _ engine.State) { set = *applied.Sets[applied.Current] })
	set.Source = commit
	_, err := w.Book.Apply(&set, Ann)
	return err
}
