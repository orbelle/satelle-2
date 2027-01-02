package factory

import (
	"slices"

	"github.com/orbelle/satelle/v2/cloud/query"
)

func HasNot(o Offer, needs []string) (why string, surely bool) {
	return query.HasNot(o.Has, o.Lacks, needs)
}

func MissingIn(o Offer, needs []string) []string {
	return slices.DeleteFunc(slices.Clone(needs), func(need string) bool { return o.Lacks[need] == "" })
}

func HeardOf(o Offer, name string) Lately {
	i := slices.IndexFunc(o.Heard, func(n Lately) bool { return n.Name == name })
	if i < 0 {
		return Lately{}
	}
	return o.Heard[i]
}

func WordsOf(o Offer) []string { return query.WordsIn(o.Has) }
