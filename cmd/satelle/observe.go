package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/replica"
)

func classifyCommand(args []string, g globals) error {
	const usage = "usage: satelle classify (EVENT|OBSERVATION) (tp|fp)"
	if len(args) != 2 || args[1] != "tp" && args[1] != "fp" || args[0] == "" {
		return errors.New(usage)
	}
	// A chain sequence names a would_refuse event; anything else is the
	// observation ID of a would_refuse in the hub's observation log.
	seq, seqErr := strconv.ParseUint(args[0], 10, 64)
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	if os.Getenv("SATELLE_ITEM") != "" {
		s, err := f.Snapshot()
		if err != nil {
			return err
		}
		if s.Authority[actor].Person {
			return refused(errors.New("cannot classify as a person under an item lease"))
		}
	}
	if seqErr != nil {
		if err := f.ClassifyObservation(actor, args[0], args[1]); err != nil {
			return refused(err)
		}
		fmt.Printf("observation %s classified %s by %s\n", args[0], args[1], actor)
		return nil
	}
	if err := f.Classify(actor, seq, args[1]); err != nil {
		return refused(err)
	}
	fmt.Printf("event %d classified %s by %s\n", seq, args[1], actor)
	return nil
}

func observeReport(ctx context.Context, joined *joinedReader, s *factory.State, subject string) (*hub.ObserveReport, error) {
	if joined != nil && joined.Joined() {
		return joined.ObserveReport(ctx, subject)
	}
	return hub.ReportObservations(s, subject)
}

func printObserve(rep *hub.ObserveReport, asJSON bool) error {
	groups := rep.Groups
	if asJSON {
		return printJSON(groups)
	}
	if len(groups) == 0 {
		fmt.Println("No observed checks.")
	}
	for _, g := range groups {
		if g.Gate != "" {
			fmt.Printf("gate %s", g.Gate)
		} else {
			fmt.Printf("hook %s/%s", g.Harness, g.Rule)
		}
		fmt.Printf(": %d runs, %d would_refuse\n", len(g.Runs), len(g.Refusals))
		for _, r := range g.Runs {
			fmt.Printf("  run %s %s %s\n", ref(r.Event, r.Observation), r.Subject, r.Result)
		}
		for _, r := range g.Refusals {
			fmt.Printf("  would_refuse %s %s %s %s %s\n", ref(r.Event, r.Observation), r.Subject, r.Class, r.Action, r.Return)
		}
	}
	return nil
}

func hookPromotion(runtime string, s *factory.State, proc kernel.Process) (kernel.Diagnostics, string) {
	var applied *factory.AppliedPolicy
	if s != nil {
		applied = s.Policy
	}
	if runtime == "" || s == nil || !factory.PromotesHooks(applied, proc) {
		return factory.CheckHookPromotion(s, proc), ""
	}
	store, err := replica.Open(runtime)
	if err != nil || !store.Joined() {
		return factory.CheckHookPromotion(s, proc), ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), readBudget)
	defer cancel()
	rep, err := store.ObserveReport(ctx, "")
	if err != nil {
		return nil, fmt.Sprintf("hook-promotion: the observe evidence is unavailable from this machine (%v); policy apply checks it at the hub", err)
	}
	return factory.CheckHookPromotionFrom(applied, rep.HookEvidence, proc), ""
}

// ref is how satelle classify names a run or refusal: its observation ID in
// the observation log, else its chain sequence.
func ref(seq uint64, observation string) string {
	if observation != "" {
		return observation
	}
	return strconv.FormatUint(seq, 10)
}
