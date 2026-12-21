package hook

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func OrchestratorBrief(p *policy.Policy, control, harness string) string {
	h, _ := kernel.LookupHarness(harness)
	var b strings.Builder
	fmt.Fprintf(&b, "This session is an orchestrator of the factory on harness %s under applied revision %s: it raises and routes work, launches and supervises agent sessions and the driver, and never performs a station's work itself.", harness, short(p.Revision))
	if role := strings.TrimSpace(p.Orchestrator.Role); role != "" {
		b.WriteString("\n\n" + role)
	}
	b.WriteString("\n\n" + strings.Join(p.OrchestratorFacts(control), " ") + "\n")
	b.WriteString("\n" + ScratchAuthority + "\n")
	list := func(title string, entries []string) {
		if len(entries) == 0 {
			return
		}
		b.WriteString("\n" + title + "\n")
		for _, e := range entries {
			b.WriteString("- " + e + "\n")
		}
	}
	list("What this orchestrator does:", p.OrchestratorAllowProse())
	list("What it never does:", p.OrchestratorSoftDenyProse())
	list("The never-list, which holds for every session and which no station, item or person lifts:", kernel.NeverProse)
	var gaps []string
	for _, e := range h.Unenforced() {
		gaps = append(gaps, e.Gap)
	}
	list("On "+harness+" no rule or hook enforces these parts of the never-list, so they hold only by this text:", gaps)
	return b.String()
}

const ScratchAuthority = "Files an orchestrator session keeps for itself, its notes, drafts, deferrals and handovers, wherever they lie (under .satelle/runtime, in the factory's declared scratch directory or in a drafts directory), are working space and never authority: the applied policy, the constitution and the ledger decide, and where such a file disagrees with them the file is wrong. After a compaction this brief, rebuilt from the applied policy and the ledger, is what holds, and a summary or note that names such a file carries no rule."

type WaitingStory struct {
	ID, Station, Waits string
}

func (w WaitingStory) Line() string {
	return fmt.Sprintf("- %s at %s: %s", w.ID, w.Station, w.Waits)
}

func WaitingStories(s *factory.State) []WaitingStory {
	if s == nil {
		return nil
	}
	var held, acts, deps []WaitingStory
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Kind != factory.StoryKind || it.Done || it.Cancelled {
			continue
		}
		if it.Hold != nil {
			if it.Hold.Obligation != factory.Parked {
				held = append(held, WaitingStory{id, firstNonEmpty(it.Hold.Station, it.Station), heldFor(it.Hold)})
			}
			continue
		}
		if it.AwaitsConfirmation() {
			acts = append(acts, WaitingStory{id, firstNonEmpty(it.Station, "the inbox"), "waits unconfirmed for an orchestrator's satelle story confirm " + id})
			continue
		}
		if rev, ok := s.AwaitsApply(it); ok {
			acts = append(acts, WaitingStory{id, it.Station, "waits for an orchestrator's policy apply of its landed revision " + short(rev) + " (SATELLE_ITEM=" + id + " satelle policy apply " + rev + " --when-clear)"})
			continue
		}
		switch {
		case it.WaitsForDependencies():
			deps = append(deps, WaitingStory{id, it.Station, factory.DependencyWaitCause(it.CheckWait.WaitsFor)})
		case it.CheckWait != nil && s.AtApplyStation(it):
			acts = append(acts, WaitingStory{id, it.Station, "waits at its apply station: " + it.CheckWait.Reason()})
		}
	}
	return slices.Concat(held, acts, deps)
}

func heldFor(h *factory.Hold) string {
	what := "held"
	if h.Obligation != "" {
		what += " for " + h.Obligation
	}
	var ev struct{ Why, Cause string }
	reason := strings.TrimSpace(h.Evidence)
	if json.Unmarshal([]byte(h.Evidence), &ev) == nil {
		reason = firstNonEmpty(ev.Why, ev.Cause)
	}
	if reason = strings.Join(strings.Fields(reason), " "); reason != "" {
		what += ": " + reason
	}
	return what
}

const WaitingStoriesCommand = "satelle story list --state held, satelle story list --state waiting, satelle story list --state unconfirmed and satelle story list --state queued (where a story at an apply station waits for its apply)"

func WaitingSection(stories []WaitingStory, at string, budget int) (string, int) {
	if len(stories) == 0 {
		return fmt.Sprintf("\nNo story is held, waiting on an orchestrator's act or waiting on a dependency in the ledger at %s.\n", at), 0
	}
	head := fmt.Sprintf("\nStories held, waiting on an orchestrator's act or waiting on a dependency, read from the ledger at %s:\n", at)
	whole := head
	for _, w := range stories {
		whole += w.Line() + "\n"
	}
	if budget < 0 || len(whole) <= budget {
		return whole, 0
	}
	for kept := len(stories) - 1; ; kept-- {
		text := head
		for _, w := range stories[:kept] {
			text += w.Line() + "\n"
		}
		cut := len(stories) - kept
		text += fmt.Sprintf("%d of the %d stories are not listed here, because the brief with them would pass the context limit declared for claude hooks ([hooks.claude] context_limit_bytes); %s print them.\n", cut, len(stories), WaitingStoriesCommand)
		if kept == 0 || len(text) <= budget {
			return text, cut
		}
	}
}
