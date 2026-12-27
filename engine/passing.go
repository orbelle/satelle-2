package engine

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
)

func (it *Item) Passing(open Attempt) (title, why string) {
	title = "Does \"" + cmp.Or(it.Title, it.ID) + "\" pass "
	if open.Gate == "" {
		title += "step " + open.Step + "?"
	} else {
		title += "gate " + open.Gate + " at step " + open.Step + "?"
		why = open.Reason
	}
	if r := it.Request; r != nil {
		why = fmt.Sprintf("%s asks for the move to %s: %s", r.By, r.To, r.Reason)
	}
	if open.Unlike != "" {
		why = strings.TrimPrefix(why+"\n"+open.Unlike, "\n")
	}
	return title, why
}

func Wordless(applied Applied, state State, now time.Time, id string, open Attempt) *OpenCall {
	v := deciding(applied, state, now).view(state.Items[id])
	title, why := v.it.Passing(open)
	return &OpenCall{ID: open.Event(), At: open.Started, Step: v.it.Step, For: ForPerson, Call: Call{Kind: CallDecide, Title: title, Reason: why,
		Options: []Option{{Title: ReplyYes, Follows: v.follows(open, Passed)}, {Title: ReplyNo, Follows: v.follows(open, Failed)}}}}
}

func (v view) follows(open Attempt, verdict Verdict) string {
	it := *v.it
	it.Open, it.Results = maps.Clone(it.Open), maps.Clone(it.Results)
	v.it, v.flow.Look, v.step.Orchestrates = &it, nil, false
	settles := func(a Action, r Outcome) {
		r.Revision, r.Version = it.Revision, it.Version
		delete(it.Open, key(a.Gate, a.Part))
		switch {
		case a.Queue != "":
			it.Queued = &r
		case a.Gate == "":
			it.Work = &r
		default:
			it.Results[key(a.Gate, a.Part)] = r
		}
	}
	settles(open.Action, Outcome{Verdict: verdict, Seq: open.seq})
	var first []string
	for seen := map[string]bool{}; ; {
		next := v.next()
		if it.Call != nil || len(next) == 0 {
			return v.leadsTo(v.base(KindWait, ""), verdict, first)
		}
		if a := &next[0]; a.Kind == KindWait && a.Gate == "" && a.Queue == "" && a.crowded == "" {
			a.Gate = v.roomGate()
		}
		for _, a := range next {
			r, name, k := Outcome{Verdict: Passed, Seq: math.MaxUint64}, "", key(a.Gate, a.Part)
			switch {
			case a.Kind == KindSkip:
				r = Outcome{Verdict: Skipped, Rule: a.Rule}
			case a.Kind == KindStand:
			case a.Queue != "":
				name, k = "queue "+a.Queue, "queue"
			case a.begins(), a.Gate != "":
				name = WorkOf(a.Gate)
			default:
				return v.leadsTo(a, verdict, first)
			}
			if seen[k] {
				return v.leadsTo(v.base(KindWait, ""), verdict, first)
			}
			if seen[k] = true; name != "" {
				first = include(first, name)
			}
			settles(a, r)
		}
	}
}

func (v view) leadsTo(a Action, verdict Verdict, first []string) string {
	who := "The story"
	switch {
	case v.it.Trial != nil:
		who = "The trial"
	case v.it.IsTask():
		who = "The task"
	}
	stays, once := who+" stays at step "+v.it.Step, ", once"
	onward := a.Kind == KindMove && !slices.Contains([]string{CauseFail, CauseStuck, CauseHold}, a.Cause)
	fails := !onward && a.Kind != KindWait && (a.Cause != "" || a.Kind == KindDecline)
	var said string
	switch {
	case a.Kind == KindMove && a.To == v.it.Step:
		said, once = who+" begins step "+a.To+" again", " once"
	case a.Kind == KindMove:
		said, once = who+" goes to step "+a.To, " once"
	case a.Kind == KindEnd:
		said, once = who+" ends at step "+a.Step, " once"
		fails = fails && a.Cause != CausePass
	case a.Kind == KindStay:
		said = stays + " until it changes"
	case a.Kind == KindDecline:
		said = stays + ", and the move to " + v.requested().To + " is declined"
	case a.crowded != "":
		said = stays + " until there is a place at step " + a.crowded + ", and goes there then"
	default:
		awaits, _ := v.awaits()
		said = stays + " and " + awaits
	}
	if len(first) != 0 {
		answer := " these pass: "
		if fails || verdict != Passed && !onward {
			answer = " these have answered: "
		}
		said += once + answer + strings.Join(first, ", ")
	}
	if verdict == Passed && fails {
		said += ", because " + Opening(a.Reason)
	}
	return strings.TrimSuffix(said, ".") + "."
}
