package host

import (
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func (f *Factory) Reader() (func(item string) error, error) {
	var applied engine.Applied
	raised := map[string]engine.Raised{}
	f.Book.View(func(a engine.Applied, state engine.State) {
		applied = a
		for id, it := range state.Items {
			raised[id] = it.Raised
		}
	})
	all := func(string) error { return nil }
	if set := applied.Sets[applied.Current]; set == nil || len(set.Roles) == 0 {
		return all, nil
	}
	by, err := f.caller()
	if err != nil {
		return nil, err
	}
	if by.Inside != "" {
		return all, nil
	}
	return func(item string) error {
		if r, ok := raised[item]; ok && by.Kind == ledger.KindPerson && (r.For == by.Name || r.By == by.Name && r.Kind == ledger.KindPerson) {
			return applied.May(by.Actor, engine.RightFollow)
		}
		return applied.May(by.Actor, engine.RightSee)
	}, nil
}

func (f *Factory) MayDo(by Caller, right string) (err error) {
	f.Book.View(func(applied engine.Applied, _ engine.State) { err = applied.May(by.Actor, right) })
	return err
}
