package share

import (
	"slices"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) isCut(a engine.Action) bool {
	return slices.ContainsFunc(f.Cuts(), func(c factory.Cut) bool { return c.Of(a) })
}
