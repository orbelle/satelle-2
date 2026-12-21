package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
)

const (
	candidateAbandonUse = "usage: satelle candidate abandon CANDIDATE --why REASON (role orchestrator, or a person with role owner)"
	candidateCloseUse   = "usage: satelle candidate close CANDIDATE --why REASON (role orchestrator, or a person with role operator or owner)"
	candidateUse        = "usage: satelle candidate abandon|close CANDIDATE --why REASON"
	requestCloseUse     = "usage: satelle request close REQ --why REASON (role orchestrator, or a person with role operator or owner)"
)

func trainCandidateCommand(args []string, g globals) error {
	if len(args) == 0 {
		return errors.New(candidateUse)
	}
	switch args[0] {
	case "abandon":
		return candidateAbandon(args[1:], g)
	case "close":
		return candidateClose(args[1:], g)
	}
	return errors.New(candidateUse)
}

func outsideLease(act, roles string) error {
	if os.Getenv("SATELLE_ITEM") != "" {
		return refused(fmt.Errorf("%s runs outside a lease (%s); SATELLE_ITEM is set, so this session works an item", act, roles))
	}
	return nil
}

func candidateAbandon(args []string, g globals) error {
	id, v, err := storyFlags(args, candidateAbandonUse, "why")
	if err != nil {
		return err
	}
	if err := outsideLease("candidate abandon", "role orchestrator, or a person with role owner"); err != nil {
		return err
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	it, err := f.AbandonTrain(actor, id, v["why"])
	if err != nil {
		return refused(err)
	}
	fmt.Printf("%s abandoned by %s: %s\n", id, actor, v["why"])
	if it == nil || it.Train == nil {
		return nil
	}
	if refs := slices.Sorted(maps.Keys(it.Train.Refs)); len(refs) > 0 {
		fmt.Printf("candidate refs kept for inspection: %s\n", strings.Join(refs, ", "))
	}
	for _, sid := range it.Train.Stories {
		fmt.Printf("%s returned to its approved station, carried by no train\n", sid)
	}
	return nil
}

func candidateClose(args []string, g globals) error {
	id, v, err := storyFlags(args, candidateCloseUse, "why")
	if err != nil {
		return err
	}
	if err := outsideLease("candidate close", "role orchestrator, or a person with role operator or owner"); err != nil {
		return err
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	it, err := f.CloseCandidate(actor, id, v["why"])
	if err != nil {
		return refused(err)
	}
	fmt.Printf("%s closed by %s: %s\n", id, actor, v["why"])
	if it != nil && it.Train != nil {
		fmt.Printf("its landing %s and its stories stand; its post-land command does not run again\n", it.Train.Landed)
	}
	return nil
}

func requestCommand(args []string, g globals) error {
	if len(args) == 0 || args[0] != "close" {
		return errors.New(requestCloseUse)
	}
	id, v, err := storyFlags(args[1:], requestCloseUse, "why")
	if err != nil {
		return err
	}
	if err := outsideLease("request close", "role orchestrator, or a person with role operator or owner"); err != nil {
		return err
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	if err := f.CloseRequest(actor, id, v["why"]); err != nil {
		return refused(err)
	}
	fmt.Printf("%s closed by %s: %s\n", id, actor, v["why"])
	return nil
}
