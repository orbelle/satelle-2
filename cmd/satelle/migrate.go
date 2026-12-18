package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/migrate"
	"github.com/orbelle/satelle/v2/replica"
)

const migrateUsage = `usage: satelle migrate host [--plan] [--json] [--v1-bin PATH]
       satelle migrate repo [--plan] [--json] [--from PATH] [DIR]`

func migrateCommand(args []string, g globals) error {
	if len(args) == 0 || args[0] != "host" && args[0] != "repo" {
		return errors.New(migrateUsage)
	}
	flags := flag.NewFlagSet("migrate "+args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	plan := flags.Bool("plan", false, "print what would change and change nothing")
	asJSON := flags.Bool("json", false, "with --plan, print the plan as one JSON object")
	v1 := flags.String("v1-bin", "", "the Satelle 1.x binary to read 1.x state with")
	from := flags.String("from", "", "the 1.x checkout whose ledger to read")
	if flags.Parse(args[1:]) != nil {
		return errors.New(migrateUsage)
	}
	if *asJSON && !*plan {
		return errors.New("--json is only for --plan")
	}
	if !*plan {
		if item := os.Getenv("SATELLE_ITEM"); item != "" {
			return refused(fmt.Errorf("satelle migrate %s changes a host for a person; SATELLE_ITEM=%s says this runs under an item's lease (--plan only reads)", args[0], item))
		}
	}
	if args[0] == "host" {
		if flags.NArg() != 0 || *from != "" {
			return errors.New(migrateUsage)
		}
		return migrateHost(*plan, *asJSON, *v1)
	}
	if flags.NArg() > 1 || *v1 != "" {
		return errors.New(migrateUsage)
	}
	return migrateRepo(*plan, *asJSON, *from, flags.Arg(0), g)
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
	_, err = h.Apply(p, os.Stdout)
	var refusal *migrate.Refusal
	if errors.As(err, &refusal) {
		return refused(err)
	}
	return err
}

func migrateRepo(plan, asJSON bool, from, dir string, g globals) error {
	root, err := filepath.Abs(cmpOr(dir, "."))
	if err != nil {
		return err
	}
	if top, err := gitQuiet(root, "rev-parse", "--show-toplevel"); err == nil && top != "" {
		root = top
	}
	h, err := migrate.HostFromEnv("")
	if err != nil {
		return err
	}
	r := migrate.Repo{Root: root, From: from, StateDir: h.StateDir, DataDir: h.DataDir}
	f, actor, err := appliedLedger(root, g)
	if err != nil {
		return err
	}
	if f != nil {
		s, err := f.Snapshot()
		if err != nil {
			return err
		}
		r.Applied, r.Members, r.Carried = true, slices.Sorted(maps.Keys(s.Policy.Members)), s.ImportedAs
	}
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
		fmt.Println("Nothing was changed (--plan). Carry them with: satelle migrate repo")
		return nil
	}
	p.Print(os.Stdout)
	for _, s := range p.Stories {
		if s.Carried != "" {
			fmt.Printf("%s already carried as %s; nothing recorded\n", s.V1ID, s.Carried)
		}
	}
	if !p.Applied {
		paths, err := p.WriteDrafts()
		for _, path := range paths {
			fmt.Printf("draft: %s\n", path)
		}
		if err != nil {
			return err
		}
		fmt.Printf("Wrote %d story drafts; nothing was raised. Port the process and apply it, then run satelle migrate repo again to raise them.\n", len(paths))
		return nil
	}
	return carryStories(f, actor, p)
}

func appliedLedger(root string, g globals) (*replica.Store, string, error) {
	dir := g.dir
	if dir == "" {
		dir = filepath.Join(root, ".satelle", "runtime")
		if migrate.IsLegacyRepo(root) || !hasLedger(dir) {
			return nil, "", nil
		}
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return nil, "", err
	}
	if err := f.Refresh(10*time.Second, true); err != nil {
		return nil, "", err
	}
	s, err := f.Snapshot()
	if err != nil {
		return nil, "", err
	}
	if s.Policy == nil {
		return nil, "", nil
	}
	return f, actor, nil
}

func hasLedger(dir string) bool {
	if held, err := factory.HasLedger(dir); err == nil && held {
		return true
	}
	_, err := os.Stat(filepath.Join(filepath.Dir(dir), "hub.local.toml"))
	return err == nil
}

func carryStories(f *replica.Store, actor string, p *migrate.RepoPlan) error {
	ins, err := p.Imports(f.PutBlob)
	if err != nil {
		return err
	}
	carried, already := 0, 0
	for len(ins) > 0 {
		n, size := 0, 0
		for n < len(ins) && n < importBatch && (n == 0 || size+importSize(ins[n]) <= importBatchBytes) {
			size += importSize(ins[n])
			n++
		}
		out, err := f.ImportStories(actor, ins[:n])
		if err != nil {
			return refused(fmt.Errorf("%w (carried %d before this batch of %d)", err, carried, n))
		}
		for i, o := range out {
			if o.Already {
				already++
				fmt.Printf("%s already carried as %s; nothing recorded\n", o.V1ID, o.ID)
				continue
			}
			carried++
			fmt.Printf("carried %s (%q) as %s: unconfirmed in the inbox; satelle story confirm %s queues it\n", o.V1ID, ins[i].Title, o.ID, o.ID)
		}
		ins = ins[n:]
	}
	fmt.Printf("carried %d open 1.x stories into the inbox, %d already carried\n", carried, already+len(p.Stories)-len(p.Pending()))
	return nil
}
