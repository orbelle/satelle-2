package host

import (
	"errors"
	"maps"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

type notDone struct {
	What   string
	About  string
	To     string `json:",omitempty"`
	At     string `json:",omitempty"`
	Answer string `json:",omitempty"`
	Asked  string `json:",omitempty"`
	Reason string
}

func (f *Factory) obey(acts []cloud.Act) (faults error) {
	for _, a := range acts {
		if err := f.obeyOne(a); !errors.Is(err, engine.ErrDone) {
			faults = errors.Join(faults, err)
		}
	}
	return faults
}

func (f *Factory) obeyOne(a cloud.Act) error {
	var by engine.Actor
	var named bool
	f.Book.View(func(applied engine.Applied, _ engine.State) { by, named = applied.Person(a.By) })
	by.Place, by.Act = cloud.Web, a.ID
	op, err := cloud.OpTakenBack, error(engine.Refusal(a.By+" took it back"))
	switch {
	case a.Back:
	case !named:
		op, err = cloud.OpRefused, engine.Refusal(a.By+" is not one of the people of this factory")
	default:
		op, err = cloud.OpRefused, f.act(a, by)
	}
	var refused engine.Refusal
	if !errors.As(err, &refused) {
		return err
	}
	about := a.About
	if _, err := f.item(about); err != nil {
		about = ""
	}
	return f.Book.Note(op, about, notDone{a.What, veil(a.About), veil(a.To), veil(a.At), veil(a.Answer), veil(a.Reason), veil(refused.Error())}, by)
}

func (f *Factory) act(a cloud.Act, by engine.Actor) error {
	switch a.What {
	case cloud.ActMove:
		return f.Book.MoveSince(a.About, a.For, a.To, a.At, veil(a.Reason), by)
	case cloud.ActAnswer:
		var asked []engine.Attempt
		var left error = engine.Refusal("there is no item " + a.About)
		f.Book.View(func(_ engine.Applied, state engine.State) {
			if it := state.Items[a.About]; it != nil {
				asked, left = slices.Collect(maps.Values(it.Open)), it.Left()
			}
		})
		i := slices.IndexFunc(asked, func(open engine.Attempt) bool { return open.Event() == a.For })
		if i < 0 {
			return left
		}
		return f.Book.Finish(asked[i].Answer(verdict(a.Answer == cloud.Yes), veil(a.Reason)), by)
	case cloud.ActStart:
		_, err := f.Start(a.About, by)
		return err
	}
	return engine.Refusal("this version does not know the act " + a.What)
}
