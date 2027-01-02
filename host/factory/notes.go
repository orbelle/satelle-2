package factory

import (
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/engine"
)

const GivensUnread = "that a note was given here is not told: "

type GivenNote = offers.GivenNote

func (f *Factory) Givens() ([]GivenNote, error) {
	return unnoted(f, "given", func(g GivenNote) bool {
		if g.Message == 0 {
			return false
		}
		e, err := f.Store.One(g.Message - 1)
		return err != nil || e.Subject == g.Item && engine.IsNote(e)
	})
}
