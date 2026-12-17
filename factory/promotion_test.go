package factory

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

func enforcing(p kernel.Process) kernel.Process {
	p.Hooks = map[string]kernel.Hook{"claude": {Mode: kernel.Enforce}}
	return p
}

// AC3: an apply (and validate, through CheckHookPromotion) that moves the
// claude hooks to enforce is refused while the ledger's claude observe
// evidence falls short of SPEC 10.2, naming each shortfall with its count,
// and applies once the evidence is sufficient. Another harness's runs do not
// count for claude.
func TestHookPromotionNeedsObserveEvidence(t *testing.T) {
	f := ownedLedger(t)
	if _, err := f.ApplyPolicy("bob", "", source(process(storyFlow("delivery", "sto")), revA, nil)); err != nil {
		t.Fatal(err)
	}
	unchanged := ledgerBytes(t, f)
	_, err := f.ApplyPolicy("bob", "", source(enforcing(process(storyFlow("delivery", "sto"))), revB, nil))
	for _, want := range []string{"hook-promotion", "hooks.claude.mode", "0 runs recorded, at least 10 needed", "runs cover 0 items, at least 3 needed"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("no evidence: want %q in %v", want, err)
		}
	}
	if ledgerBytes(t, f) != unchanged {
		t.Fatal("a refused promotion changed the ledger")
	}

	var items []string
	for i := range 3 {
		r, err := f.NewStory("bob", StoryFile{Title: "s" + string(rune('a'+i))})
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, r.ID)
	}
	// run returns the observation ID of the line the hook observation
	// appended to the observation log, which classify names.
	run := func(op, subject, harness string) string {
		t.Helper()
		if _, err := f.Observe(op, subject, map[string]any{"harness": harness, "checks": []string{"protected-path"}, "rule": "protected-path"}, false); err != nil {
			t.Fatal(err)
		}
		lines, err := mustState(t, f).ObservationLines()
		if err != nil {
			t.Fatal(err)
		}
		return lines[len(lines)-1].ID
	}
	for range 20 {
		run(OpHookRun, items[0], "grok") // another harness's evidence
	}
	for i := range 8 {
		run(OpHookRun, items[i%3], "claude")
	}
	wr := run(OpWouldRefuse, "session-x", "claude")
	fp := run(OpWouldRefuse, "session-y", "claude")
	if err := f.ClassifyObservation("bob", fp, "fp"); err != nil {
		t.Fatal(err)
	}
	ev := mustState(t, f).Evidence("claude")
	if ev.Runs != 10 || ev.Items != 3 || ev.WouldRefuse != 2 || ev.Unclassified != 1 || ev.FalsePositives != 1 {
		t.Fatalf("evidence: %+v", ev)
	}
	_, err = f.ApplyPolicy("bob", "", source(enforcing(process(storyFlow("delivery", "sto"))), revB, nil))
	for _, want := range []string{"1 of 2 would-refuse events unclassified", "1 false positives among the last 10"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("partial evidence: want %q in %v", want, err)
		}
	}
	if err == nil || strings.Contains(err.Error(), "runs recorded") || strings.Contains(err.Error(), "items, at least") {
		t.Fatalf("met thresholds are not shortfalls: %v", err)
	}
	// The false positive leaves the last 10 would-refuse events, and the
	// other is classified: the evidence now suffices.
	if err := f.ClassifyObservation("bob", wr, "tp"); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		id := run(OpWouldRefuse, items[1], "claude")
		if err := f.ClassifyObservation("bob", id, "tp"); err != nil {
			t.Fatal(err)
		}
	}
	if ds := CheckHookPromotion(mustState(t, f), enforcing(process(storyFlow("delivery", "sto")))); len(ds) != 0 {
		t.Fatalf("sufficient evidence: %v", ds)
	}
	if _, err := f.ApplyPolicy("bob", "", source(enforcing(process(storyFlow("delivery", "sto"))), revB, nil)); err != nil {
		t.Fatalf("sufficient evidence must apply: %v", err)
	}
	if s := mustState(t, f); s.Policy.Hooks["claude"].Mode != kernel.Enforce {
		t.Fatalf("applied hooks: %+v", s.Policy.Hooks)
	}
	// A harness already enforcing is not promoted again; a new unclassified
	// would-refuse does not block the next apply.
	run(OpWouldRefuse, items[2], "claude")
	if _, err := f.ApplyPolicy("bob", "", source(enforcing(process(storyFlow("delivery", "sto"))), revC, nil)); err != nil {
		t.Fatalf("already enforcing: %v", err)
	}
}

// AC3: the top-level mode promotes every harness without its own mode, so
// it needs the same evidence, reported at "mode"; with no ledger at all
// there is no evidence.
func TestTopLevelEnforceNeedsHookEvidence(t *testing.T) {
	p := process(storyFlow("delivery", "sto"))
	p.Mode = kernel.Enforce
	ds := CheckHookPromotion(nil, p)
	if len(ds) != 1 || ds[0].Location != "mode" || !strings.Contains(ds[0].Message, "claude") {
		t.Fatalf("no ledger: %v", ds)
	}
	p.Hooks = map[string]kernel.Hook{"claude": {Mode: kernel.Observe}}
	if ds := CheckHookPromotion(nil, p); len(ds) != 0 {
		t.Fatalf("[hooks.claude] observe wins over the top-level mode: %v", ds)
	}
}

// AC6: only a person's escape is recorded, and Escaped honours its scope
// and window.
func TestEscapeRecordAndWindow(t *testing.T) {
	f := ownedLedger(t)
	now := time.Now()
	until := now.Add(time.Hour).Format(time.RFC3339)
	for _, bad := range []Escape{{Scope: "all", Until: until}, {Scope: "everything", Reason: "r", Until: until}, {Scope: "item:", Reason: "r", Until: until}, {Scope: "all", Reason: "r", Until: "soon"}} {
		if err := f.RecordEscape("bob", bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	if err := f.RecordEscape("bob", Escape{Scope: "item:sto_1", Reason: "r", Until: until}); err != nil {
		t.Fatal(err)
	}
	s := mustState(t, f)
	if !s.Escaped("sto_1", now) || s.Escaped("sto_2", now) || s.Escaped("sto_1", now.Add(2*time.Hour)) {
		t.Fatal("item escape scope or window")
	}
}

// AC3: the ledger records each harness's effective hook mode at apply, and
// only a recorded enforce skips the evidence check. A policy applied before
// hook modes were recorded (top-level enforce, [hooks.claude] observe, nil
// Hooks) reads as observe, so promoting claude still needs evidence.
func TestLegacyAppliedPolicyIsNotEnforcing(t *testing.T) {
	f := ownedLedger(t)
	p := process(storyFlow("delivery", "sto"))
	p.Mode = kernel.Enforce
	p.Hooks = map[string]kernel.Hook{"claude": {Mode: kernel.Observe}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	// Recorded effective: claude observe ([hooks.claude] wins), and no
	// harness the apply did not check (grok under the top-level enforce).
	s := mustState(t, f)
	if len(s.Policy.Hooks) != 1 || s.Policy.Hooks["claude"].Mode != kernel.Observe || appliedHookMode(s.Policy, "grok") != kernel.Observe {
		t.Fatalf("recorded effective modes: %+v", s.Policy.Hooks)
	}
	// The legacy shape: top-level enforce recorded, no hook modes.
	s.Policy.Mode, s.Policy.Hooks = string(kernel.Enforce), nil
	if ds := CheckHookPromotion(s, enforcing(process(storyFlow("delivery", "sto")))); len(ds) != 1 || !strings.Contains(ds[0].Message, "0 runs recorded") {
		t.Fatalf("legacy applied policy must not count as enforcing: %v", ds)
	}
	s.Policy.Hooks = map[string]kernel.Hook{}
	if ds := CheckHookPromotion(s, enforcing(process(storyFlow("delivery", "sto")))); len(ds) != 1 {
		t.Fatalf("empty applied hooks must not count as enforcing: %v", ds)
	}
}
