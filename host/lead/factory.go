package lead

import (
	"context"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
)

type Factory struct {
	*share.Factory

	Version string
	Carry   func(context.Context, work.Carried) (cloud.Answer, error)
	Tenure  tenure

	Troubles troubles

	EntryWait time.Duration

	Took bool
}
