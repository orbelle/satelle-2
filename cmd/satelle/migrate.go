package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/orbelle/satelle/v2/migrate"
)

const migrateUsage = `usage: satelle migrate host [--plan] [--json] [--v1-bin PATH]
       satelle migrate repo [--plan] [--json] [--v1-bin PATH] [--accept-loss KINDS] [DIR]`

func migrateCommand(args []string, _ globals) error {
	if len(args) == 0 || args[0] != "host" && args[0] != "repo" {
		return errors.New(migrateUsage)
	}
	flags := flag.NewFlagSet("migrate "+args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	plan := flags.Bool("plan", false, "print what would change and change nothing")
	asJSON := flags.Bool("json", false, "print the plan, or for migrate host the record of what it did, as one JSON object")
	v1 := flags.String("v1-bin", "", "the Satelle 1.x binary to read 1.x state with")
	accept := flags.String("accept-loss", "", "the kinds of the factory's own 1.x process the person accepts losing")
	if flags.Parse(args[1:]) != nil {
		return errors.New(migrateUsage)
	}
	accepted, err := migrate.ParseLossKinds(*accept)
	if err != nil {
		return fmt.Errorf("%w\n%s", err, migrateUsage)
	}
	if *asJSON && !*plan && args[0] != "host" {
		return errors.New("--json is only for --plan")
	}
	if !*plan {
		if item := os.Getenv("SATELLE_ITEM"); item != "" {
			return refused(fmt.Errorf("satelle migrate %s changes a host for a person; SATELLE_ITEM=%s says this runs under an item's lease (--plan only reads)", args[0], item))
		}
	}
	if args[0] == "host" {
		if flags.NArg() != 0 || *accept != "" {
			return errors.New(migrateUsage)
		}
		return migrateHost(*plan, *asJSON, *v1)
	}
	if flags.NArg() > 1 {
		return errors.New(migrateUsage)
	}
	return migrateRepo(*plan, *asJSON, *v1, accepted, flags.Arg(0))
}

func migrateHost(plan, asJSON bool, v1 string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	h, err := migrate.HostFromEnv(self)
	if err != nil {
		return err
	}
	h.V1 = v1
	p, err := h.Plan()
	if err != nil {
		return err
	}
	if plan {
		if asJSON {
			return printJSON(p)
		}
		p.Print(os.Stdout)
		if !p.Empty() {
			fmt.Println("Nothing was changed (--plan). Apply it with: satelle migrate host")
		}
		return nil
	}
	if !asJSON {
		_, err = h.Apply(p, os.Stdout)
		return err
	}
	rec, err := h.Apply(p, os.Stderr)
	if rec == nil {
		rec = &migrate.HostRecord{HostPlan: p}
	}
	if jerr := printJSON(rec); jerr != nil && err == nil {
		err = jerr
	}
	return err
}

func migrateRepo(plan, asJSON bool, v1 string, accept []string, dir string) error {
	if dir == "" {
		dir = "."
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if top, err := gitQuiet(root, "rev-parse", "--show-toplevel"); err == nil && top != "" {
		root = top
	}
	r := migrate.Repo{Root: root, Ignores: projectIgnores, Accept: accept}
	r.V1, r.V1Home = findV1(v1)
	p, err := r.Plan()
	var refusal *migrate.Refusal
	if errors.As(err, &refusal) {
		return refused(err)
	}
	if err != nil {
		return err
	}
	if plan {
		if asJSON {
			return printJSON(p)
		}
		p.Print(os.Stdout)
		if len(p.Refused) > 0 {
			fmt.Printf("Nothing was changed (--plan). Applying is refused until --accept-loss names %s.\n", strings.Join(p.Refused, ", "))
			return nil
		}
		fmt.Println("Nothing was changed (--plan). Apply it with: " + p.ApplyCommand())
		return nil
	}
	if err := p.Refusal(); err != nil {
		return refused(err)
	}
	_, err = r.Apply(p, os.Stdout)
	if errors.As(err, &refusal) {
		return refused(err)
	}
	return err
}

func findV1(flagged string) (string, string) {
	if flagged != "" {
		return flagged, ""
	}
	h, err := migrate.HostFromEnv("")
	if err != nil {
		return "", ""
	}
	if bin := migrate.V1OnPath(h.PathDirs); bin != "" {
		return bin, ""
	}
	return migrate.ArchivedV1(h.DataDir)
}
