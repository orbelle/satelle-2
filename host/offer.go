package host

import (
	"slices"

	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/cloud/query"
)

type (
	offer = offers.Offer

	Doing     = offers.Doing
	Unbrought = offers.Unbrought

	ofAside       = offers.Aside
	cut           = offers.Cut
	scriptAt      = offers.ScriptAt
	ask           = offers.Ask
	lately        = offers.Lately
	ranCommand    = offers.RanCommand
	refusedAct    = offers.RefusedAct
	givenNote     = offers.GivenNote
	keptActor     = offers.KeptActor
	keptOpening   = offers.KeptOpening
	keptEnd       = offers.KeptEnd
	keptException = offers.KeptException
	poolAsk       = offers.PoolAsk
	poolSaid      = offers.PoolSaid
	poolOffer     = offers.Pool
	stillSaid     = offers.Still
	besides       = offers.Others
)

func hasNot(o offer, needs []string) (why string, surely bool) {
	return query.HasNot(o.Has, o.Lacks, needs)
}

func missingIn(o offer, needs []string) []string {
	return slices.DeleteFunc(slices.Clone(needs), func(need string) bool { return o.Lacks[need] == "" })
}

func heardOf(o offer, name string) lately {
	i := slices.IndexFunc(o.Heard, func(n lately) bool { return n.Name == name })
	if i < 0 {
		return lately{}
	}
	return o.Heard[i]
}

func wordsOf(o offer) []string { return query.WordsIn(o.Has) }
