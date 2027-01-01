package lead

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func cutOn(h cloud.Host, a engine.Action) string {
	o, _ := factory.Offered(h)
	if i := slices.IndexFunc(o.Cut, func(c factory.Cut) bool { return a.Worker == h.Worker() && c.Of(a) }); i >= 0 {
		return o.Cut[i].Reason
	}
	return ""
}

func (f *Factory) dropCuts(j *factory.Membership) error {
	list := f.Cuts()
	if len(list) == 0 {
		return nil
	}
	open := f.Book.Begun(func(engine.Action) bool { return true })
	if last, err := f.Store.Last(); err != nil || last != j.Sent {
		return err
	}
	for _, c := range list {
		if !slices.ContainsFunc(open, c.Of) {
			os.Remove(f.Runtime(factory.CutFolder, fmt.Sprint(c.Event)+factory.OfNote))
		}
	}
	return nil
}

func (f *Factory) endsCut() error {
	for _, c := range f.Cuts() {
		for _, a := range f.Book.Begun(c.Of) {
			if _, away := f.Away(a.Worker); away {
				continue
			}
			var refused engine.Refusal
			if err := f.Book.LapseBut(a.Item, a.Worker, c.Reason, factory.Satelle, func(o engine.Action) bool { return !c.Of(o) }); err != nil && !errors.As(err, &refused) {
				return err
			}
		}
	}
	return nil
}

func (f *Factory) DropMarks(running []string) {
	files, _ := filepath.Glob(f.Runtime(factory.CutFolder, "*"))
	for _, file := range files {
		if filepath.Ext(file) != factory.OfNote && !slices.ContainsFunc(running, func(run string) bool { return f.MarkOf(run) == file }) {
			os.Remove(file)
		}
	}
}
