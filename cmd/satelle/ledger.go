package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
)

const ledgerUsage = "usage: " + factory.MigrateCommand

func ledgerCommand(args []string, g globals) error {
	if len(args) != 3 || args[0] != "migrate" || args[1] != "--to" && args[1] != "-to" || args[2] != "sqlite" {
		return errors.New(ledgerUsage)
	}
	if item := os.Getenv("SATELLE_ITEM"); item != "" {
		return refused(fmt.Errorf("%s changes a factory's ledger store for a person; SATELLE_ITEM=%s says this runs under an item's lease", factory.MigrateCommand, item))
	}
	dir, project, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	if project == "" {
		return errors.New("ledger migrate needs a factory runtime (.satelle/runtime beside satelle.toml)")
	}
	claim, err := driver.ClaimServe(dir)
	if err != nil {
		var serving *driver.ServingError
		if errors.As(err, &serving) {
			return refused(fmt.Errorf("%w; stop it (satelle serve --drain) before moving the ledger", err))
		}
		return err
	}
	defer claim.Release()
	head, err := factory.MigrateToSQLite(dir)
	if err != nil {
		return err
	}
	fmt.Printf("ledger: sqlite store %s at head %d %s\n", dir, head.Seq, head.Hash)
	return nil
}
