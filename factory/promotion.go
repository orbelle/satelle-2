package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// OpRefused is an enforce-mode hook refusal: the same fields as the
// would_refuse an observe-mode hook records for the same write (SPEC 9.5).
const OpRefused = "refused"

// Promotion thresholds (SPEC 10.2, the proposed default): a hook harness
// moves to enforce only with at least PromotionRuns runs from that harness
// over PromotionItems items, every would-refuse classified, and no false
// positive among the last PromotionWindow would-refuse events.
const (
	PromotionRuns   = 10
	PromotionItems  = 3
	PromotionWindow = 10
)

var Harnesses = kernel.HarnessNames()

// HookMode is the effective hook mode of a harness under a process: the
// top-level mode, overridden by [hooks.<harness>].mode (the most specific wins).
func HookMode(proc kernel.Process, harness string) kernel.Mode {
	return kernel.EffectiveMode(proc.Mode, proc.Hooks[harness].Mode)
}

// promotedHarnesses are the harnesses whose hook mode an apply checks and
// records: claude (whose hooks run in this build) and every harness the
// process names under [hooks].
func promotedHarnesses(proc kernel.Process) []string {
	declared := map[string]bool{"claude": true}
	for h := range proc.Hooks {
		declared[h] = true
	}
	return slices.Sorted(maps.Keys(declared))
}

// appliedHookModes are the effective hook modes an apply records, once
// CheckHookPromotion has passed for each, so the ledger keeps what was
// promoted rather than how it was written: a top-level mode alone, or one
// recorded before this, never later reads as a promotion.
func appliedHookModes(proc kernel.Process) map[string]kernel.Hook {
	out := map[string]kernel.Hook{}
	for _, h := range promotedHarnesses(proc) {
		out[h] = kernel.Hook{Mode: HookMode(proc, h)}
	}
	return out
}

// appliedHookMode is a harness's hook mode as the ledger's applied policy
// records it. Only a recorded effective enforce counts: a policy applied
// before hook modes were recorded (nil or empty Hooks) passed no promotion
// check, so it reads as observe whatever its top-level mode says.
func appliedHookMode(p *AppliedPolicy, harness string) kernel.Mode {
	if p == nil || p.Hooks[harness].Mode != kernel.Enforce {
		return kernel.Observe
	}
	return kernel.Enforce
}

// HookEvidence is one harness's observe evidence in the ledger.
type HookEvidence struct {
	Harness string
	// Runs counts hook.run, would_refuse and refused events from the harness.
	Runs int
	// Items counts the distinct ledger items those runs were about (a run
	// from a session no lease covers is about the session, not an item).
	Items int
	// WouldRefuse counts the harness's would_refuse events; Unclassified
	// those with no classification.
	WouldRefuse, Unclassified int
	// FalsePositives counts would_refuse events classified fp among the last
	// PromotionWindow of them.
	FalsePositives int
	// Err is why the observation log could not be read: the evidence is
	// then incomplete and promotion is refused.
	Err error
}

// Shortfalls names each way the evidence falls short of SPEC 10.2, with the
// count; none when the harness may be promoted.
func (e HookEvidence) Shortfalls() []string {
	var out []string
	if e.Err != nil {
		out = append(out, fmt.Sprintf("the observation log could not be read (%v)", e.Err))
	}
	if e.Runs < PromotionRuns {
		out = append(out, fmt.Sprintf("%d runs recorded, at least %d needed", e.Runs, PromotionRuns))
	}
	if e.Items < PromotionItems {
		out = append(out, fmt.Sprintf("runs cover %d items, at least %d needed", e.Items, PromotionItems))
	}
	if e.Unclassified > 0 {
		out = append(out, fmt.Sprintf("%d of %d would-refuse events unclassified (satelle classify EVENT|OBSERVATION tp|fp)", e.Unclassified, e.WouldRefuse))
	}
	if e.FalsePositives > 0 {
		out = append(out, fmt.Sprintf("%d false positives among the last %d would-refuse events", e.FalsePositives, PromotionWindow))
	}
	return out
}

// Evidence folds one harness's observe evidence from the ledger's events
// and the hub's observation log (State.Observations): hook observations
// recorded in the chain before the log and those in the log count alike.
// A log that cannot be read is a shortfall (Err), never missing evidence.
func (s *State) Evidence(harness string) HookEvidence {
	obs, err := s.Observations(OpClassify, OpHookRun, OpWouldRefuse, OpRefused)
	ev := s.EvidenceOf(obs, harness)
	ev.Err = err
	return ev
}

func (s *State) EvidenceOf(obs []Observed, harness string) HookEvidence {
	ev := HookEvidence{Harness: harness}
	classes := map[string]string{}
	for _, e := range obs {
		if e.Operation == OpClassify {
			var c Classification
			if json.Unmarshal([]byte(e.Evidence), &c) == nil {
				classes[c.Ref()] = c.Class // a later classification supersedes
			}
		}
	}
	items := map[string]bool{}
	var refusals []string
	for _, e := range obs {
		switch e.Operation {
		case OpHookRun, OpWouldRefuse, OpRefused:
		default:
			continue
		}
		var d struct{ Harness string }
		if json.Unmarshal([]byte(e.Evidence), &d) != nil || d.Harness != harness {
			continue
		}
		ev.Runs++
		if s.Items[e.Subject] != nil {
			items[e.Subject] = true
		}
		if e.Operation == OpWouldRefuse {
			ev.WouldRefuse++
			refusals = append(refusals, e.Ref())
			if classes[e.Ref()] == "" {
				ev.Unclassified++
			}
		}
	}
	ev.Items = len(items)
	for _, ref := range refusals[max(0, len(refusals)-PromotionWindow):] {
		if classes[ref] == "fp" {
			ev.FalsePositives++
		}
	}
	return ev
}

// CheckHookPromotion refuses a process that moves a harness's hooks to
// enforce without observe evidence from that harness (SPEC 10.2). A harness
// already enforcing under the applied policy is not promoted again. One
// diagnostic per harness names every shortfall and its count.
func CheckHookPromotion(s *State, proc kernel.Process) kernel.Diagnostics {
	if s == nil {
		return CheckHookPromotionFrom(nil, nil, proc)
	}
	return CheckHookPromotionFrom(s.Policy, s.Evidence, proc)
}

func PromotesHooks(applied *AppliedPolicy, proc kernel.Process) bool {
	for _, h := range promotedHarnesses(proc) {
		if HookMode(proc, h) == kernel.Enforce && appliedHookMode(applied, h) != kernel.Enforce {
			return true
		}
	}
	return false
}

func CheckHookPromotionFrom(applied *AppliedPolicy, evidence func(harness string) HookEvidence, proc kernel.Process) kernel.Diagnostics {
	var out kernel.Diagnostics
	for _, h := range promotedHarnesses(proc) {
		if HookMode(proc, h) != kernel.Enforce {
			continue
		}
		ev := HookEvidence{Harness: h}
		if evidence != nil {
			if appliedHookMode(applied, h) == kernel.Enforce {
				continue
			}
			ev = evidence(h)
		}
		short := ev.Shortfalls()
		if len(short) == 0 {
			continue
		}
		loc := "hooks." + h + ".mode"
		if proc.Hooks[h].Mode == "" {
			loc = "mode"
		}
		out = append(out, kernel.Diagnostic{Severity: kernel.SeverityError, File: ".satelle/satelle.toml", Location: loc,
			Message:     fmt.Sprintf("hook-promotion: %s hooks set to enforce without enough observe evidence from %s: %s", h, h, strings.Join(short, "; ")),
			Consequence: "the harness would refuse writes on a check whose observe record does not show it is right",
			Suggestion:  fmt.Sprintf("keep %s in observe until satelle status --observe shows %d runs over %d items, every would-refuse classified and no false positive in the last %d", h, PromotionRuns, PromotionItems, PromotionWindow)})
	}
	return out
}

// OpEscape is a person's escape (SPEC 10.3): its scope runs as observe until
// the window ends. satelle escape does not write it yet; enforcement already
// honours the record so the command only has to append it.
const OpEscape = "escape"

// Escape is an escape event's evidence. Scope is "all", "item:ID" or
// "gate:G"; Until is when the window ends (RFC 3339).
type Escape struct {
	Scope  string `json:"scope"`
	Reason string `json:"reason"`
	Until  string `json:"until"`
}

// Escaped reports whether a person's escape covers hooks on subject at now:
// an --all escape, or one naming the item. An escape recorded by anyone who
// is not a person is ignored: escape is a person's act.
func (s *State) Escaped(subject string, now time.Time) bool {
	for _, e := range s.PinnedEvents(OpEscape) {
		if !s.Authority[e.Actor].Person {
			continue
		}
		var x Escape
		if json.Unmarshal([]byte(e.Evidence), &x) != nil {
			continue
		}
		until, err := time.Parse(time.RFC3339, x.Until)
		if err != nil || !now.Before(until) {
			continue
		}
		if x.Scope == "all" || (subject != "" && x.Scope == "item:"+subject) {
			return true
		}
	}
	return false
}

// RecordEscape appends a person's escape (SPEC 10.3). Only the ledger record
// is built: satelle escape, its interactive-terminal check and the correction
// it opens are not, so nothing in this build calls it but tests and tools.
func (f *Factory) RecordEscape(actor string, x Escape) error {
	if strings.TrimSpace(x.Reason) == "" {
		return errors.New("an escape needs a reason")
	}
	if _, err := time.Parse(time.RFC3339, x.Until); err != nil {
		return fmt.Errorf("escape window end: %w", err)
	}
	scope, name, _ := strings.Cut(x.Scope, ":")
	if !(x.Scope == "all" || (scope == "item" || scope == "gate") && name != "") {
		return fmt.Errorf("escape scope %q is not all, item:ID or gate:G", x.Scope)
	}
	return f.update(func(s *State) error {
		if !s.Authority[actor].Person {
			return errors.New("escape is a person's act")
		}
		s.record(actor, OpEscape, x.Scope, "", mustJSON(x))
		return nil
	})
}
