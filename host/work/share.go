package work

import (
	"fmt"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) Held() map[string]map[string][]engine.Action {
	held := map[string]map[string][]engine.Action{}
	for _, a := range f.Book.Begun(func(a engine.Action) bool { return a.Worker != "" }) {
		who := a.Worker
		if who == factory.Worker {
			who = f.Me()
		}
		if held[who] == nil {
			held[who] = map[string][]engine.Action{}
		}
		held[who][a.Item] = append(held[who][a.Item], a)
	}
	return held
}

func PlaceFor(a engine.Action, open []engine.Action) string {
	if a.Apart && slices.ContainsFunc(open, func(o engine.Action) bool {
		return o.Apart && (a.Event() == 0 || o.Event() < a.Event())
	}) {
		return fmt.Sprintf("%s %s %d", a.Item, a.Gate, a.Part)
	}
	return a.Item
}

func PlacesIn(items map[string][]engine.Action) map[string]bool {
	places := map[string]bool{}
	for id, open := range items {
		places[id] = true
		for _, a := range open {
			places[PlaceFor(a, open)] = true
		}
	}
	return places
}

func (f *Factory) OfferOf(h cloud.Host) (factory.Offer, bool) {
	if h.This {
		return f.OwnOffer(), true
	}
	return factory.Offered(h)
}

func Waits(hosts []cloud.Host) (o factory.Offer, prime bool) {
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.Prime })
	if i < 0 {
		return o, false
	}
	o, _ = factory.Offered(hosts[i])
	return o, true
}

func PieceOf(a engine.Action) factory.Piece {
	return factory.Piece{Item: a.Item, Gate: a.Gate, Part: a.Part}
}

func NowOf(a engine.Action) factory.PieceNow {
	return factory.PieceNow{Visit: a.Visit, Attempt: a.Attempt, Kind: a.Kind, Revision: a.Revision.ID}
}

func (f *Factory) Applies(a engine.Action) (is bool) {
	f.Book.View(func(applied engine.Applied, _ engine.State) { is = query.Applies(applied, a) })
	return is
}
