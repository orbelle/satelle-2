package main

import (
	"context"
	"fmt"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/machine"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
)

var (
	Version = "dev"
	Commit  = ""
)

const usage = `usage: satelle-hub serve [--addr HOST:PORT] [--behind-proxy] [--metrics-addr HOST:PORT] [--drain DURATION] | satelle-hub version

The hub is for machines: it takes the ledgers of the factories that have joined.
It listens on a loopback address, or with --behind-proxy on a private one behind a TLS proxy.
HOST may be the word private: each private address of this machine.
satelle-server sets up the database. Until it has, the hub says in /healthz that its database is not ready, and works as soon as it is.

  SATELLE_HUB_BASE_URL      the address that machines use
  SATELLE_HUB_DATABASE_URL  the Postgres database, as the login of the hub or as that of the server`

const databaseSetting = "SATELLE_HUB_DATABASE_URL"

func main() {
	service.Program{Name: cloud.HubName, Version: Version, Commit: Commit, Usage: usage, Address: "127.0.0.1:27653", Open: open}.Main()
}

func open(ctx context.Context, s *service.Service) (service.Work, error) {
	var none service.Work
	base, err := service.Origin("SATELLE_HUB_BASE_URL")
	if err != nil {
		return none, err
	}
	database, err := service.Setting(databaseSetting)
	if err != nil {
		return none, err
	}
	held, err := store.OpenHub(s.Report.Under(ctx, service.KindMachine, "notices"), database, s.Report)
	if err != nil {
		return none, fmt.Errorf("%s: %w", databaseSetting, err)
	}
	s.Log.Printf("machines find this hub at %s", base)
	return service.Work{Handler: machine.New(s, held, nil), Known: held.Known, Tell: held.Tell, Close: held.Close}, nil
}
