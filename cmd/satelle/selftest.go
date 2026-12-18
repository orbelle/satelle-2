package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

// serveSelfTest is satelle serve --self-test (SPEC 22.1 decision 5): the
// staged build checks itself against this control checkout, joined or
// local, before the install contract renames it into the driver's path. It
// reads only: it opens the ledger (or the replica) read-only and verifies
// its chain and sealed snapshot, loads the applied policy at the applied
// revision, makes one dry sweep that selects and plans but sends no command
// and launches nothing, and checks that the hub speaks this build's /v1
// protocol. It prints each check; the first failure is returned, naming
// it (exit 1). The ledger is unchanged either way.
func serveSelfTest(ctx context.Context, w io.Writer, dir, control string) error {
	fail := func(check string, err error) error {
		if factory.IsNewerLedger(err) {
			return fmt.Errorf("self-test failed: %s: %w", check, err)
		}
		fmt.Fprintf(w, "self-test: FAIL %s: %v\n", check, err)
		return fmt.Errorf("self-test failed: %s: %w", check, err)
	}
	build := buildInfo()
	fmt.Fprintf(w, "self-test: build %s (commit %s) in %s\n", build.Version, cmpOr(build.Commit, "unknown"), control)
	ro, err := replica.Verify(dir)
	if err != nil {
		return fail("ledger", err)
	}
	s, joined := ro.State, ro.Joined()
	seq, hash := s.Head()
	if s.Reduced() {
		fmt.Fprintf(w, "self-test: ok ledger: the joined replica opened read-only; its checkpoint of %d index rows verified to head %d %.12s; sealed snapshot matches it\n",
			seq, seq, hash)
	} else {
		if err := ledger.Verify(s.Events); err != nil {
			return fail("ledger chain", err)
		}
		where := "the local ledger (this host is the hub)"
		if joined {
			where = "the joined replica"
		}
		fmt.Fprintf(w, "self-test: ok ledger: %s opened read-only; chain of %d events verified to head %d %.12s; sealed snapshot matches it\n",
			where, len(s.Events), seq, hash)
	}
	if s.Policy == nil {
		return fail("applied policy", fmt.Errorf("the hub has no applied policy"))
	}
	pol, err := policy.Load(control, s.Policy.Revision)
	if err != nil {
		return fail("applied policy", fmt.Errorf("revision %s: %w", s.Policy.Revision, err))
	}
	fmt.Fprintf(w, "self-test: ok applied policy: revision %.12s loaded at the hub's applied revision (%d workflows)\n", s.Policy.Revision, len(pol.Workflows))
	plan, err := driver.DrySweep(s, pol, time.Now())
	if err != nil {
		return fail("dry sweep", err)
	}
	fmt.Fprintf(w, "self-test: ok dry sweep: selected and planned %d decision(s); no command sent, nothing launched\n", len(plan))
	for _, line := range plan {
		fmt.Fprintf(w, "self-test:     %s\n", line)
	}
	pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	got, err := ro.HubProtocol(pctx)
	switch {
	case err != nil:
		return fail("hub protocol", err)
	case got != hub.Protocol:
		return fail("hub protocol", fmt.Errorf("the hub speaks /v1 protocol %d, this build %d", got, hub.Protocol))
	}
	if joined {
		fmt.Fprintf(w, "self-test: ok hub protocol: the hub speaks /v1 protocol %d, as this build does\n", got)
	} else {
		fmt.Fprintf(w, "self-test: ok hub protocol: this host is the hub; /v1 protocol %d is this build's\n", got)
	}
	fmt.Fprintln(w, "self-test: passed")
	return nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
