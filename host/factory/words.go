package factory

import "github.com/orbelle/satelle/v2/cloud/query"

func (o Offer) Words() []string { return query.WordsIn(o.Has) }
