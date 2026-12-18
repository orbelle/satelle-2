package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/migrate"
	"github.com/orbelle/satelle/v2/replica"
)

const migrateUsage = `usage: satelle migrate host [--plan] [--json] [--v1-bin PATH]
       satelle migrate repo [--plan] [--json] [--v1-state DIR] [DIR]`

func migrateCommand(args []string, g globals) error {
	if len(args) == 0 || args[0] != "host" && args[0] != "repo" {
		return errors.New(migrateUsage)
	}
	flags := flag.NewFlagSet("migrate "+args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	plan := flags.Bool("plan", false, "print what would change and change nothing")
	asJSON := flags.Bool("json", false, "print the plan, or for migrate host the record of what it did, as one JSON object")
	v1 := flags.String("v1-bin", "", "the Satelle 1.x binary to read 1.x state with")
	state := flags.String("v1-state", "", "the Satelle 1.x state directory to read the factory's 1.x ledger from")
	if flags.Parse(args[1:]) != nil {
		return errors.New(migrateUsage)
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
		if flags.NArg() != 0 || *state != "" {
			return errors.New(migrateUsage)
		}
		return migrateHost(*plan, *asJSON, *v1)
	}
	if flags.NArg() > 1 || *v1 != "" {
		return errors.New(migrateUsage)
	}
	return migrateRepo(*plan, *asJSON, *state, flags.Arg(0), g)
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

func migrateRepo(plan, asJSON bool, state, dir string, g globals) error {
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
	r := migrate.Repo{Root: root, State: state}
	if h, err := migrate.HostFromEnv(""); err == nil {
		r.Live, r.DataDir = h.StateDir, h.DataDir
	}
	ledgerDir := g.dir
	if ledgerDir == "" {
		ledgerDir = filepath.Join(root, ".satelle", "runtime")
	}
	f, actor, s, why := appliedFactory(ledgerDir, g.actor, plan)
	if s != nil {
		r.Members = map[string]string{}
		for name := range s.Policy.Members {
			r.Members[name] = s.Policy.Origins[name]
		}
	}
	p, err := r.Plan()
	var refusal *migrate.Refusal
	if errors.As(err, &refusal) {
		return refused(err)
	}
	if err != nil {
		return err
	}
	drafts := migrate.DraftDir(root)
	if plan {
		if asJSON {
			return printJSON(p)
		}
		p.Print(os.Stdout)
		if s != nil {
			fmt.Printf("Nothing was changed (--plan). satelle migrate repo raises each open 1.x story into this factory's inbox, unconfirmed.\n")
		} else {
			fmt.Printf("Nothing was changed (--plan). %s, so satelle migrate repo writes the story drafts to %s.\n", why, drafts)
		}
		return nil
	}
	if s == nil {
		p.Print(os.Stdout)
		written, err := p.WriteDrafts(drafts)
		if err != nil {
			return err
		}
		fmt.Printf("%s: wrote %d story drafts to %s.\n", why, len(written), drafts)
		fmt.Println("The factory's process must be ported to Satelle 2 and applied (satelle policy apply) before the drafts are raised; then run satelle migrate repo again, and it raises each open 1.x story into the inbox, unconfirmed.")
		return nil
	}
	p.Print(os.Stdout)
	return carryStories(f, actor, s, p)
}

func appliedFactory(dir, actor string, plan bool) (*replica.Store, string, *factory.State, string) {
	if _, err := os.Stat(dir); err != nil {
		return nil, "", nil, "No Satelle 2 policy is applied here (no ledger at " + dir + ")"
	}
	var f *replica.Store
	var err error
	if plan {
		f, err = openStore(dir)
	} else {
		f, actor, err = guardedLedger(dir, actor)
	}
	if err != nil {
		return nil, "", nil, fmt.Sprintf("No Satelle 2 policy is applied here (the ledger at %s does not open: %v)", dir, err)
	}
	if !plan {
		if err := f.Refresh(10*time.Second, true); err != nil {
			return nil, "", nil, fmt.Sprintf("No Satelle 2 policy is known here (the ledger at %s does not refresh: %v)", dir, err)
		}
	}
	s, err := f.Snapshot()
	if err != nil {
		return nil, "", nil, fmt.Sprintf("No Satelle 2 policy is known here (the ledger at %s has no snapshot: %v)", dir, err)
	}
	if s.Policy == nil {
		return nil, "", nil, "No Satelle 2 policy is applied to the ledger at " + dir
	}
	return f, actor, s, ""
}

func carryStories(f *replica.Store, actor string, s *factory.State, p *migrate.RepoPlan) error {
	var raised, already, skipped int
	for _, st := range p.Stories {
		if id := s.ImportedAs(st.ID); id != "" {
			already++
			fmt.Printf("1.x story %s was already carried as %s; not raised again\n", st.ID, id)
			continue
		}
		if _, ok := s.Policy.Members[st.Member]; !ok {
			skipped++
			fmt.Printf("1.x story %s not carried: its member %q is not declared in the applied policy\n", st.ID, st.Member)
			continue
		}
		record, verified, err := st.Record()
		if err != nil {
			return fmt.Errorf("1.x story %s: %w", st.ID, err)
		}
		history, err := f.PutBlob(record)
		if err != nil {
			return fmt.Errorf("1.x story %s: %w", st.ID, err)
		}
		in := factory.Import{V1ID: st.ID, Title: st.Title, Body: st.Body, Criteria: st.Criteria, Member: st.Member, Status: st.Status,
			History: history, Unverified: !verified, Unconfirmed: true, Summary: st.History.String(), Category: st.Category, Tags: st.Tags}
		out, err := f.ImportStories(actor, []factory.Import{in})
		if err != nil {
			return refused(fmt.Errorf("1.x story %s: %w (raised %d before it)", st.ID, err, raised))
		}
		if out[0].Already {
			already++
			fmt.Printf("1.x story %s was already carried as %s; not raised again\n", st.ID, out[0].ID)
			continue
		}
		raised++
		fmt.Printf("raised 1.x story %s (status %s) as %s, unconfirmed in the inbox: %s\n", st.ID, dash(st.Status), out[0].ID, st.History)
	}
	fmt.Printf("raised %d, %d already carried, %d not carried; satelle story confirm ID (role operator or orchestrator) queues each raised story\n", raised, already, skipped)
	return nil
}
