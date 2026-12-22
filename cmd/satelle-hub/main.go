package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/machine"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
)

var (
	Version = "dev"
	Commit  = ""
)

const usage = `usage: satelle-hub serve [--addr HOST:PORT] [--behind-proxy] [--metrics-addr HOST:PORT] [--drain DURATION] | satelle-hub migrate --server-role ROLE --hub-role ROLE | satelle-hub schema | satelle-hub version

The hub is for machines: it takes the ledgers of the factories that have joined.
It listens on a loopback address, or with --behind-proxy on a private one behind a TLS proxy.
HOST may be the word private: each private address of this machine.
migrate makes or updates the schema cloud, and gives the two roles, which must exist, what each service needs.
schema prints the version of that schema which this program needs.

  SATELLE_HUB_BASE_URL      the address that machines use
  SATELLE_HUB_DATABASE_URL  the Postgres database: for serve as the role of the hub, for migrate as the owner of the database`

const databaseSetting = "SATELLE_HUB_DATABASE_URL"

func main() {
	service.Program{Name: cloud.HubName, Version: Version, Commit: Commit, Usage: usage, Address: "127.0.0.1:27653", Open: open,
		Commands: map[string]func(context.Context, []string, io.Writer) error{"migrate": migrate, "schema": schema}}.Main()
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
	opening, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	held, err := store.OpenHub(opening, database, s.Report)
	if err != nil {
		return none, fmt.Errorf("%s: %w", databaseSetting, err)
	}
	s.Log.Printf("machines find this hub at %s", base)
	return service.Work{Handler: machine.New(s, held), Known: held.Known, Close: held.Close}, nil
}

func schema(_ context.Context, args []string, out io.Writer) error {
	if len(args) != 0 {
		return errors.New(usage)
	}
	_, err := fmt.Fprintln(out, len(store.Schema))
	return err
}

func migrate(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("migrate", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	server := flags.String("server-role", "", "")
	hub := flags.String("hub-role", "", "")
	if flags.Parse(args) != nil || flags.NArg() != 0 || *server == "" || *hub == "" {
		return errors.New(usage)
	}
	database, err := service.Setting(databaseSetting)
	if err != nil {
		return err
	}
	at, err := store.Schema.Migrate(ctx, database, *server, *hub)
	if err != nil {
		return fmt.Errorf("%s: %w", databaseSetting, err)
	}
	_, err = fmt.Fprintf(out, "the schema cloud is at version %d, for the roles %s and %s\n", at, *server, *hub)
	return err
}
