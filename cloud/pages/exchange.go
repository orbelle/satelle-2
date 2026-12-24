package pages

import (
	"cmp"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

type spoken struct {
	Out    bool
	Who    string
	Way    string
	At     time.Time
	State  string
	Reason string
	Text   string
}

func exchangeOf(it *engine.Item) []spoken {
	if it.Origin.Source != cloud.Mail && len(it.Messages) == 0 {
		return nil
	}
	all := []spoken{{Who: cmp.Or(it.Origin.Name, it.Raised.For, it.Raised.By), Way: it.Origin.Source, At: it.Raised.At, Text: it.Text}}
	for _, m := range it.Messages {
		all = append(all, spoken{m.Direction == engine.MessageOut, m.From, m.Way, m.At, m.State, m.Reason, m.Text})
	}
	return all
}

func ownExchange(it *engine.Item) []spoken {
	all := exchangeOf(it)
	for i := range all {
		if all[i].Out {
			all[i].Who, all[i].Reason = "the factory", ""
		}
	}
	return all
}
