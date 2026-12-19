package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/orbelle/satelle/v2/driver"
)

func serveRecovery(ctx context.Context, g globals, item string, poll time.Duration) error {
	dir, _, control, err := controlRepo(g, "serve --recovery")
	if err != nil {
		return err
	}
	runtime := driver.RecoveryRuntime(control)
	rec, journaled, err := driver.LoadRecovery(runtime, item)
	if err != nil {
		return err
	}
	if (!journaled || len(rec.Sessions) == 0) && driver.StoppedSpellIn(runtime) == nil {
		return refused(fmt.Errorf("satelle serve --recovery %s: %w: %s", item, driver.ErrNotStopped, driver.StoppedCondition()))
	}
	store, err := openStore(dir)
	if err != nil {
		return err
	}
	if !journaled {
		s, err := store.Snapshot()
		if err != nil {
			return err
		}
		rec, raised, err := driver.RaiseRecovery(control, s, item, time.Now())
		if err != nil {
			return refused(err)
		}
		if raised {
			fmt.Printf("REQUEST %s (%s) for the owner: %s\n", rec.Request.ID, rec.Request.Kind, rec.Request.Question)
			for _, e := range rec.Request.Evidence {
				fmt.Printf("  evidence: %s\n", e)
			}
			fmt.Printf("The owner approves it with: satelle answer %s approve; then satelle serve --recovery %s runs it.\n", rec.Request.ID, item)
			return nil
		}
	}
	actor := store.Principal
	if store.Local != nil {
		if actor, err = principalForOSUser(store); err != nil {
			return err
		}
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	r := driver.Recovery{Ledger: store, Control: control, Item: item, Actor: actor, Bin: bin, Origin: gitOrigin(control), Log: os.Stdout, Poll: poll}
	if err := r.Run(ctx); err != nil {
		if errors.Is(err, driver.ErrNotStopped) || errors.Is(err, driver.ErrRecoveryUnapproved) {
			return refused(err)
		}
		return err
	}
	return nil
}

func answerRecovery(g globals, req, answer string) error {
	dir, _, control, err := controlRepo(g, "answer")
	if err != nil {
		return err
	}
	store, err := openStore(dir)
	if err != nil {
		return err
	}
	actor, err := principalForOSUser(store)
	if err != nil {
		return err
	}
	if g.actor != "" && g.actor != actor {
		return refused(fmt.Errorf("-actor %s is not the principal mapped to this OS user (%s); a person answer cannot pose as someone else", g.actor, actor))
	}
	if !interactiveStdin() {
		return refused(errors.New("approving a recovery is the owner's act and needs an interactive terminal"))
	}
	s, err := store.Snapshot()
	if err != nil {
		return err
	}
	rec, err := driver.ApproveRecovery(control, req, actor, answer, s.Authority, time.Now())
	if err != nil {
		return refused(err)
	}
	fmt.Printf("%s answered %q by %s: satelle serve --recovery %s runs %s without the hub\n", req, answer, actor, rec.Story, rec.Story)
	return nil
}
