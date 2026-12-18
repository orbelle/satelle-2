package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/hostfs"
)

func main() {
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(dir string) error {
	s, err := factory.OpenSQLite(dir)
	if err != nil {
		return err
	}
	if err := s.Close(); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", factory.SQLiteDSN(filepath.Join(dir, factory.LedgerDB), true))
	if err != nil {
		return err
	}
	defer db.Close()
	var mode int
	if err := db.QueryRow("PRAGMA synchronous").Scan(&mode); err != nil {
		return err
	}
	fmt.Println(mode, hostfs.Throwaway())
	return nil
}
