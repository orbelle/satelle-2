package host

import (
	"time"

	"github.com/orbelle/satelle/v2/host/lead"
)

type Factory struct {
	*lead.Factory

	Abroad otherAsks

	Compared time.Time
}
