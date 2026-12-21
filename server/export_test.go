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

// LedgerPoolMax is the ledger pool's size; 0 for a ledger on the volume.
func (s *Server) LedgerPoolMax() int32 {
	if s.factories == nil {
		return 0
	}
	return s.factories.db.PoolUse().Max
}

// PersonFactories is the sign-in's list of account's factories.
func (s *Server) PersonFactories(account string) ([]string, error) {
	return s.SignIn.Factories(account)
}

// FactoryLogf is a factory's hub log, each line naming the factory.
var FactoryLogf = factoryLogf

// LedgerPoolSize is the ledger pool for n factories over pgx's base.
var LedgerPoolSize = ledgerPoolSize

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
