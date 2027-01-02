package engine

import (
	"maps"
	"slices"
)

func (f *folder) tagsOfEnded(n entry, ended map[uint64]bool) (tags []string) {
	for _, open := range f.endedBy(n) {
		if open.Worker == "" || ended[open.seq] {
			continue
		}
		ended[open.seq] = true
		for _, tag := range open.MachineTags {
			tags = include(tags, tag)
		}
	}
	return tags
}

func (f *folder) endedBy(n entry) (ended []Attempt) {
	drops := func(it *Item, which func(k string, open Attempt) bool) {
		if it == nil {
			return
		}
		for _, k := range slices.Sorted(maps.Keys(it.Open)) {
			if open := it.Open[k]; which(k, open) {
				ended = append(ended, open)
			}
		}
	}
	every := func(string, Attempt) bool { return true }
	gates := func(k string, _ Attempt) bool { return k != "" }
	switch n.op {
	case OpMoved, OpAdopted, OpPaused, OpReplied, OpWithdrawn, OpTakenBack:
		drops(f.item(n.item), every)
	case OpRecalled:
		if n.payload.(recalled).Ends {
			drops(f.item(n.item), every)
		}
	case OpFinished, OpAsked, OpLimited:
		it, r := f.item(n.item), n.payload.(Result)
		of := key(r.Gate, r.Part)
		revises := r.After != nil && r.After.ID != it.Revision.ID && (r.Gate == "" || n.op == OpLimited)
		switch {
		case n.op == OpAsked && r.Attempt == 0,
			n.op == OpFinished && r.Gate == ReviewGate && !r.Again && it.Call != nil && it.Call.For == ForReview && f.sendsBack(it, r):
			drops(it, every)
		case n.op == OpLimited && (r.Visit != it.Visit || r.Attempt != it.Open[of].Attempt):
		default:
			drops(it, func(k string, _ Attempt) bool { return k == of || revises && k != "" })
		}
	case OpLapsed:
		a := n.payload.(Action)
		drops(f.item(n.item), func(k string, open Attempt) bool {
			return open.Worker == a.Worker && (a.Attempt == 0 || k == key(a.Gate, a.Part))
		})
	case OpEnded:
		it := f.item(n.item)
		if it.Trial != nil && n.payload.(Action).Cause == CauseOver || it.Trial == nil && it.Run == nil && it.Queue != "" {
			drops(it, every)
		}
	case OpReceived:
		if it := f.item(n.item); n.payload.(received).From != "" && f.step(it).codes() {
			drops(it, every)
		}
	case OpRevised:
		if it := f.item(n.item); n.payload.(Revision).ID != it.Revision.ID {
			drops(it, gates)
		}
	}
	return ended
}
