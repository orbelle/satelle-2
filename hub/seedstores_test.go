package hub_test

import (
	"testing"

	"github.com/orbelle/satelle/v2/factory/storetest"
)

func TestAC5SeedRendersThroughEveryStore(t *testing.T) {
	for _, h := range []storetest.Harness{storetest.File, storetest.Mem} {
		t.Run(h.Name, func(t *testing.T) { storetest.Seed(t, h) })
	}
}
