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
	Stood  time.Time
	Reason string
	Text   string
	Came   []attached
}

func exchangeOf(it *engine.Item) []spoken {
	if it.Origin.Source != cloud.Mail && len(it.Messages) == 0 {
		return nil
	}
	way := it.Origin.Source
	if it.Alerts != nil {
		way = engine.WayService
	}
	all := []spoken{{Who: cmp.Or(it.Origin.Name, it.Raised.For, it.Raised.By), Way: way, At: it.Raised.At, Text: it.Text}}
	for _, m := range it.Messages {
		all = append(all, spoken{m.Direction == engine.MessageOut, m.From, m.Way, m.At, m.State, m.Stood, m.Reason, cmp.Or(m.Sent, m.Text), nil})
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

func (p page) Writes(it *engine.Item) []form {
	if !it.Answerable() || !p.may(engine.RightChange) {
		return nil
	}
	return []form{p.form(cloud.Act{What: cloud.ActMessage, About: it.ID})}
}
