package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
)

const candidateAbandonUse = "usage: satelle candidate abandon CANDIDATE --why REASON (role orchestrator, or a person with role owner)"

func trainCandidateCommand(args []string, g globals) error {
	if len(args) == 0 || args[0] != "abandon" {
		return errors.New(candidateAbandonUse)
	}
	id, v, err := storyFlags(args[1:], candidateAbandonUse, "why")
	if err != nil {
		return err
	}
	if os.Getenv("SATELLE_ITEM") != "" {
		return refused(errors.New("candidate abandon runs outside a lease (role orchestrator, or a person with role owner); SATELLE_ITEM is set, so this session works an item"))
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
