package factory

import (
	"errors"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestNoImplicitCommissioning(t *testing.T) {
	f, err := Init(testutil.TempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig("explicit", testutil.TempDir(t))
	cfg.Substrate = ""
	if err := f.Commission(cfg, DefaultAuthority()); err == nil {
		t.Fatal("inferred delivery from an otherwise valid reference flow")
	}
	if err := f.Configure("operator", cfg); !errors.Is(err, ErrBlank) {
		t.Fatalf("configure should not commission: %v", err)
	}
	for _, op := range []string{"claim", "submit", "hook", "goal", "dispatch", "integrate", "validate", "resolve"} {
		if _, err := f.Do("operator", Command{Op: op}); !errors.Is(err, ErrBlank) {
			t.Fatalf("%s: %v", op, err)
		}
	}
	cfg.Substrate = Delivery
	if err := f.Commission(cfg, nil); err == nil {
		t.Fatal("commissioned without independent grants")
	}
	if err := f.Commission(cfg, DefaultAuthority()); err != nil {
		t.Fatal(err)
	}
	if err := f.Configure("operator", Config{Name: cfg.Name, Substrate: Workflows}); err == nil {
		t.Fatal("swapped out a commissioned pack")
	}
}

func TestTerminalHoldRequiresCorrectionBeforeReassignment(t *testing.T) {
	for _, substrate := range []string{Workflows, Delivery} {
		t.Run(substrate, func(t *testing.T) {
			cfg := DefaultConfig("terminal", testutil.TempDir(t))
			flow := cfg.Flow
			if substrate == Workflows {
				flow = kernel.Flow{Start: "approve", Stations: map[string]kernel.Station{
					"approve": {Role: "reviewer", Next: "done"}, "done": {},
				}}
				cfg = Config{Name: "terminal", Substrate: Workflows, Workflows: map[string]kernel.Flow{"self": flow}}
			}
			st := flow.Stations["approve"]
			st.Checks = []kernel.Check{{Field: "ready", Op: "present"}}
			flow.Stations["approve"] = st
			end := flow.Stations["done"]
			end.Checks = []kernel.Check{{Field: "stamp", Op: "equal", Value: "sealed"}}
			flow.Stations["done"] = end
			f, err := Create(testutil.TempDir(t), cfg, DefaultAuthority())
			if err != nil {
				t.Fatal(err)
			}
			run := func(actor string, cmd Command, ok bool) *Item {
				t.Helper()
				cmd.ID = "subject"
				r, err := f.Do(actor, cmd)
				if (err == nil) != ok {
					t.Fatalf("expected success=%v for %+v: %v", ok, cmd, err)
				}
				return r.Item
			}
			submit := Command{Op: "submit", Repo: "self", Fields: map[string]string{"intent": "test", "ready": "yes"}}
			if substrate == Delivery {
				run("worker", submit, true)
				run("worker", Command{Op: "advance", Station: "plan"}, true)
				run("worker", Command{Op: "advance", Station: "code", Files: map[string]string{"x": "y"}}, true)
				run("worker", Command{Op: "advance", Station: "unit", Fields: map[string]string{"result": "pass"}, Evidence: "test"}, true)
				run("worker", Command{Op: "advance", Station: "propose"}, true)
			} else {
				run("reviewer", submit, true)
			}
			lease := run("reviewer", Command{Op: "claim"}, true)
			// The v2.1 tool-grant hook operation is retired (appendix I); renew
			// probes the same live assignment: owner, epoch and expiry.
			hook := Command{Op: "renew", Repo: "self", Station: "approve", Epoch: lease.Lease.Epoch}
			run("reviewer", hook, true)
			advance := Command{Op: "advance", Station: "approve", Revision: lease.Revision, Epoch: hook.Epoch}
			run("reviewer", advance, false)
			f, err = Open(f.Dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, fields := range []map[string]string{nil, {"stamp": "wrong"}, {"ready": ""}, {"ready": "yes"}} {
				run("reviewer", Command{Op: "resume", Fields: fields}, false)
				run("reviewer", Command{Op: "claim"}, false)
				run("reviewer", hook, false)
			}
			run("reviewer", Command{Op: "resume", Fields: map[string]string{"stamp": "sealed"}}, true)
			advance.Epoch = run("reviewer", Command{Op: "claim"}, true).Lease.Epoch
			run("reviewer", hook, false)
			hook.Epoch = advance.Epoch
			run("reviewer", hook, true)
			if item := run("reviewer", advance, true); item.Station != "done" || item.Hold != nil {
				t.Fatalf("corrected work did not finish: %+v", item)
			}
		})
	}
}

func TestRepositorySpecificSubstrates(t *testing.T) {
	cfg := Config{Name: "company", Substrate: Workflows, Workflows: map[string]kernel.Flow{
		"catalogue": {Start: "index", Stations: map[string]kernel.Station{
			"index":   {Role: "editor", Next: "indexed"},
			"indexed": {},
		}},
		"journal": {Start: "index", Required: []string{"revise", "archive"}, Stations: map[string]kernel.Station{
			"index": {Role: "editor", Next: "attest", Failure: "revise",
				Checks: []kernel.Check{{Field: "edition", Op: "present"}}},
			"revise":  {},
			"attest":  {Role: "archivist", Next: "archive"},
			"archive": {Checks: []kernel.Check{{Field: "stamp", Op: "present"}}},
		}},
	}}
	auth := kernel.Authority{"owner": {Roles: []string{"admin", "scheduler", "operator"}, Person: true},
		"bot": {Roles: []string{"editor"}}, "other": {Roles: []string{"editor"}}, "keeper": {Roles: []string{"archivist"}}}
	f, err := Create(testutil.TempDir(t), cfg, auth)
	if err != nil {
		t.Fatal(err)
	}
	do := func(actor string, cmd Command) *Item {
		t.Helper()
		r, err := f.Do(actor, cmd)
		if err != nil {
			t.Fatalf("%s %v: %v", actor, cmd, err)
		}
		return r.Item
	}
	refuse := func(actor string, cmd Command) {
		t.Helper()
		if _, err := f.Do(actor, cmd); err == nil {
			t.Fatalf("permitted %s %v", actor, cmd)
		}
	}
	refuse("bot", Command{Op: "submit", ID: "unknown", Repo: "other"})
	refuse("bot", Command{Op: "submit", ID: "j", Repo: "journal"})
	s, err := f.Snapshot()
	if err != nil || s.Items["j"].Hold.Route != "revise" {
		t.Fatal("declaration did not contain missing edition", err)
	}
	do("bot", Command{Op: "submit", ID: "c", Repo: "catalogue"})
	c := do("bot", Command{Op: "claim", Repo: "catalogue"})
	do("bot", Command{Op: "resume", ID: "j", Fields: map[string]string{"edition": "first"}})
	j := do("bot", Command{Op: "claim", Repo: "journal"})
	// renew probes the live assignment (the v2.1 tool-grant hook op is retired).
	hook := Command{Op: "renew", ID: "j", Epoch: j.Lease.Epoch}
	do("bot", hook)
	refuse("other", hook)
	st := cfg.Workflows["journal"].Stations["index"]
	st.Checks = append(st.Checks, kernel.Check{Field: "edition", Op: "matches", Value: "."})
	cfg.Workflows["journal"].Stations["index"] = st
	if err := f.Configure("owner", cfg); err != nil {
		t.Fatal(err)
	}
	refuse("bot", hook)
	if it := do("bot", Command{Op: "advance", ID: "c", Station: "index", Epoch: c.Lease.Epoch}); it.Station != "indexed" {
		t.Fatal("another workflow change disturbed the catalogue")
	}
	hook.Epoch = do("bot", Command{Op: "claim", ID: "j"}).Lease.Epoch
	do("bot", hook)
	do("bot", Command{Op: "advance", ID: "j", Station: "index", Epoch: hook.Epoch})
	refuse("bot", hook)
	refuse("bot", Command{Op: "advance", ID: "j", Station: "attest"})
	refuse("keeper", Command{Op: "advance", ID: "j", Station: "attest"})
	do("keeper", Command{Op: "resume", ID: "j", Fields: map[string]string{"stamp": "verified"}})
	if it := do("keeper", Command{Op: "advance", ID: "j", Station: "attest"}); it.Station != "archive" {
		t.Fatal("declared terminal station not reached")
	}
	for _, op := range []string{"goal", "build", "dispatch", "resolve", "integrate", "validate", "release", "close"} {
		if _, err := f.Do("owner", Command{Op: op, ID: "j"}); !errors.Is(err, ErrDeliveryOnly) {
			t.Fatalf("delivery operation leaked: %s: %v", op, err)
		}
	}
}
