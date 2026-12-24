package host

import (
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func (f *Factory) Reader() (func(item string) error, error) {
	applied, err := f.Book.Applied()
	if err != nil {
		return nil, err
	}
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
		born, found, err := f.Book.Born(item)
		if err != nil {
			return err
		}
		if r := born.Raised; found && by.Kind == ledger.KindPerson && (r.For == by.Name || r.By == by.Name && r.Kind == ledger.KindPerson) {
			return applied.May(by.Actor, engine.RightFollow)
		}
		return applied.May(by.Actor, engine.RightSee)
	}, nil
}

func (f *Factory) MayDo(by Caller, right string) (err error) {
	f.Book.View(func(applied engine.Applied, _ engine.State) { err = applied.May(by.Actor, right) })
	return err
}
