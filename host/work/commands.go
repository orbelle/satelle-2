package work

import (
	"errors"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

type Carried struct {
	cloud.Command
	Hosts []cloud.Host
	Head  cloud.Head
}

type NotYet struct{ Why error }

func (n NotYet) Error() string { return n.Why.Error() }

func (f *Factory) CallerOf(c Carried) (factory.Caller, error) {
	by := factory.Caller{Actor: engine.Actor{Name: factory.Veil(c.By), Kind: c.Kind, SignedIn: c.Account, Act: c.ID}}
	if by.Name == "" || by.Name != c.By || by.SignedIn == "" || by.Kind != ledger.KindPerson && by.Kind != ledger.KindAgent {
		return by, engine.Refusal("only a person or their agent session gives a command from another machine")
	}
	var err error
	if by.Maker, err = f.makerOf(c); err != nil {
		return by, err
	}
	if by.Kind == ledger.KindAgent {
		by.Roles, by.Session = []string{engine.Orchestrator}, factory.SessionNamed(c.Session)
		return by, nil
	}
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		person, _ := applied.PersonOf(by.SignedIn, by.Maker)
		by.Roles = person.Roles
	})
	return by, nil
}

func (f *Factory) makerOf(c Carried) (string, error) {
	i := slices.IndexFunc(c.Hosts, func(h cloud.Host) bool { return h.ID == c.Host })
	if i < 0 || !c.Hosts[i].Manages {
		return "", nil
	}
	applied, err := f.Book.Applied()
	if err != nil {
		return "", err
	}
	set := applied.Sets[applied.Current]
	if set == nil || len(set.Roles) == 0 || applied.Out[c.Account] || slices.Contains(applied.StaffOf(set).Names(), c.Account) {
		return "", nil
	}
	events, err := f.Store.About(applied.Current)
	if err != nil {
		return "", err
	}
	for _, e := range slices.Backward(events) {
		if e.Operation == engine.OpApplied && e.Sequence > c.Head.Sequence {
			return "", NotYet{errors.New("the server does not know yet what was applied")}
		}
	}
	return c.Account, nil
}
