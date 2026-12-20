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

// LoadedFactories is the factories this process has loaded, the default
// first (sto_5a4b199a); nil for a ledger on the volume.
func (s *Server) LoadedFactories() []string {
	if s.factories == nil {
		return nil
	}
	return s.factories.Loaded()
}

func Diagnose(ledger *ledgerpg.DB, timeout time.Duration, head func() (factory.Head, error)) func(context.Context) Diagnostics {
	return (&health{ledger: ledger, timeout: timeout, head: head, metrics: metrics.New(nil, false, 0, 0), started: time.Now()}).Diagnostics
}
