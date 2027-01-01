package share

import (
	"sync"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/work"
)

type Factory struct {
	*work.Factory

	Runners  map[engine.Kind]engine.Runner
	GaveBack sync.Map
	gone     sync.Map
}
