package factory

import (
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type Rights struct {
	F  *Factory
	by *Caller
}

func (r *Rights) all(applied engine.Applied) (bool, error) {
	if set := applied.Sets[applied.Current]; set == nil || len(set.Roles) == 0 {
		return true, nil
	}
	if r.by == nil {
		by, err := r.F.whoReads()
		if err != nil {
			return false, err
		}
		r.by = &by
	}
	return r.by.Inside != "", nil
}

func (r *Rights) may(applied engine.Applied, raised engine.Raised, found bool) error {
	by := r.by
	if found && by.Kind == ledger.KindPerson && (raised.For == by.Name || raised.By == by.Name && raised.Kind == ledger.KindPerson) {
		return applied.May(by.Actor, engine.RightFollow)
	}
	return applied.May(by.Actor, engine.RightSee)
}

func (f *Factory) Reader() (func(item string) error, error) {
	applied, err := f.Book.Applied()
	if err != nil {
		return nil, err
	}
	r := &Rights{F: f}
	all, err := r.all(applied)
	if err != nil {
		return nil, err
	}
	return func(item string) error {
		if all {
			return nil
		}
		born, found, err := f.Book.Born(item)
		if err != nil {
			return err
		}
		return r.may(applied, born.Raised, found)
	}, nil
}

func (f *Factory) MayDo(by Caller, right string) (err error) {
	f.Book.View(func(applied engine.Applied, _ engine.State) { err = applied.May(by.Actor, right) })
	return err
}
