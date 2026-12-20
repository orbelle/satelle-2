package server

import (
	"context"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/server/ledgerpg"
	"github.com/orbelle/satelle/v2/server/metrics"
)

var (
	PublishHosted = publishHosted
	Roles         = roles
)

func Diagnose(ledger *ledgerpg.DB, timeout time.Duration, head func() (factory.Head, error)) func(context.Context) Diagnostics {
	return (&health{ledger: ledger, timeout: timeout, head: head, metrics: metrics.New(nil, false, 0, 0), started: time.Now()}).Diagnostics
}
