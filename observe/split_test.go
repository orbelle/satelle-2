package observe_test

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/storetest"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/observe"
)

// step is one hook observation of the fixture; item is a story index, or
// -1 for a subject that is not an item (subject).
type step struct {
	op, harness, rule, subject string
	item                       int
	class                      string
}

var steps = []step{
	{op: factory.OpHookRun, harness: "claude", item: 0},
	{op: factory.OpWouldRefuse, harness: "claude", rule: "protected-path", item: 1, class: "fp"},
	{op: factory.OpSessionSeen, harness: "claude", item: -1, subject: "sess-a"},
	{op: factory.OpWouldRefuse, harness: "claude", rule: "no-lease", item: -1, subject: "sess-x", class: "tp"},
	{op: factory.OpHookRun, harness: "claude", item: 2},
	{op: factory.OpTripwire, harness: "claude", rule: "outside-scope", item: 0},
	{op: factory.OpWouldRefuse, harness: "claude", rule: "protected-path", item: 2},
	{op: factory.OpHookRun, harness: "grok", item: 1},
	{op: factory.OpSessionSeen, harness: "claude", item: -1, subject: "sess-b"},
	{op: factory.OpWouldRefuse, harness: "claude", rule: "protected-path", item: 0, class: "fp"},
	{op: factory.OpHookGap, harness: "claude", item: -1, subject: "hook"},
	{op: factory.OpWouldRefuse, harness: "claude", rule: "no-lease", item: 1, class: "tp"},
	{op: factory.OpWouldRefuse, harness: "grok", rule: "protected-path", item: 2, class: "fp"},
}

// fixture records steps, the first split of them in the chain (a memory
// store keeps hook observations in the chain, as every ledger did before
// the observation log), then moves the ledger to a file store, where the
// rest go to the observation log. split == len(steps) keeps all in the chain.
func fixture(t *testing.T, split int) *factory.State {
	t.Helper()
	mem := storetest.NewMemStore()
	f, err := factory.InitOwnedIn(mem, "x", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	f.Entropy = rand.NewChaCha8([32]byte{7}) // the same story IDs in every fixture
	var items []string
	for i := range 3 {
		r, err := f.NewStory("bob", factory.StoryFile{Title: fmt.Sprintf("story %d", i)})
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, r.ID)
	}
	for i, st := range steps {
		if i == split {
			head, state, err := mem.LoadHead()
			if err != nil {
				t.Fatal(err)
			}
			events, err := mem.ReadEvents(0, 0)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			if head != factory.HeadOf(events) {
				t.Fatal("memory store head")
			}
			if err := factory.NewFileStore(dir).Commit(factory.Head{}, events, state); err != nil {
				t.Fatal(err)
			}
			f = &factory.Factory{Dir: dir}
		}
		subject := st.subject
		if st.item >= 0 {
			subject = items[st.item]
		}
		evidence := map[string]any{"harness": st.harness, "checks": []string{"outside-checkout", "protected-path"}}
		if st.rule != "" {
			evidence["rule"] = st.rule
		}
		if st.op == factory.OpSessionSeen {
			f.Origin.Session = subject
		}
		if _, err := f.Observe(st.op, subject, evidence, st.op == factory.OpSessionSeen); err != nil {
			t.Fatal(err)
		}
		if st.class == "" {
			continue
		}
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		if i < split {
			err = f.Classify("bob", s.Sequence, st.class)
		} else {
			lines, lerr := s.ObservationLines()
			if lerr != nil {
				t.Fatal(lerr)
			}
			err = f.ClassifyObservation("bob", lines[len(lines)-1].ID, st.class)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type row struct{ Subject, Result, Class, Action string }

type summary struct {
	Evidence map[string]factory.HookEvidence
	Groups   map[string][]row
	Order    []string
	Refusals map[string]int
	IDs      []string
	Sessions []string
	Chain    int
	Log      int
}

func summarise(t *testing.T, s *factory.State) summary {
	t.Helper()
	obs, err := s.Observations()
	if err != nil {
		t.Fatal(err)
	}
	out := summary{Evidence: map[string]factory.HookEvidence{}, Groups: map[string][]row{}, Refusals: map[string]int{}}
	for _, h := range []string{"claude", "grok"} {
		out.Evidence[h] = s.Evidence(h)
	}
	for _, g := range observe.Report(obs, "") {
		key := g.Gate + "|" + g.Harness + "|" + g.Rule
		out.Order = append(out.Order, key)
		for _, r := range g.Runs {
			out.Groups[key] = append(out.Groups[key], row{Subject: r.Subject, Result: r.Result})
		}
		for _, r := range g.Refusals {
			out.Groups[key] = append(out.Groups[key], row{Subject: r.Subject, Class: r.Class, Action: r.Action})
		}
	}
	fr := frame.Build(s, frame.Settings{})
	for _, st := range fr.Stories {
		out.Refusals[st.ID] = st.WouldRefuse
		out.IDs = append(out.IDs, st.ID)
	}
	out.Sessions = fr.Sessions
	for _, o := range obs {
		if o.ID != "" {
			out.Log++
		} else if o.Operation != factory.OpClassify && o.Operation != factory.OpObserveAnchor {
			switch o.Operation {
			case factory.OpHookRun, factory.OpWouldRefuse, factory.OpTripwire, factory.OpSessionSeen, factory.OpHookGap:
				out.Chain++
			}
		}
	}
	return out
}

// sto_dc54c163 AC6: hook observations split between chain events recorded
// before the observation log and log lines read the same as a fixture
// holding all of them in the chain: satelle status --observe's report
// (runs, would-refuse events, classifications), State.Evidence (runs,
// items, would-refuse, unclassified, false positives: promotion at policy
// apply), and the frame's session list. The frame's per-story would-refuse
// count reads the chain only (sto_b1119b83 AC5, SPEC 7.1 decision 6
// revision c), so it counts the would-refuses chained before the split.
func TestSplitObservationsReadAsAllInTheChain(t *testing.T) {
	chain := summarise(t, fixture(t, len(steps)))
	if chain.Log != 0 || chain.Chain != len(steps) {
		t.Fatalf("all-chain fixture: %d in the log, %d in the chain", chain.Log, chain.Chain)
	}
	if ev := chain.Evidence["claude"]; ev.Runs != 7 || ev.Items != 3 || ev.WouldRefuse != 5 || ev.Unclassified != 1 || ev.FalsePositives != 2 {
		t.Fatalf("fixture evidence: %+v", ev)
	}
	for _, split := range []int{0, 3, 6, 10} {
		got := summarise(t, fixture(t, split))
		if got.Chain != split || got.Log != len(steps)-split {
			t.Fatalf("split %d: %d in the chain, %d in the log", split, got.Chain, got.Log)
		}
		want := map[string]int{}
		for id := range chain.Refusals {
			want[id] = 0
		}
		for _, st := range steps[:split] {
			if st.op == factory.OpWouldRefuse && st.item >= 0 {
				want[chain.IDs[st.item]]++
			}
		}
		if !reflect.DeepEqual(got.Refusals, want) {
			t.Fatalf("AC5: split %d: the frame's would-refuse counts %v, the chain holds %v", split, got.Refusals, want)
		}
		got.Chain, got.Log, got.Refusals = chain.Chain, chain.Log, chain.Refusals
		if !reflect.DeepEqual(got, chain) {
			t.Fatalf("split %d reads differently:\n got  %+v\n want %+v", split, got, chain)
		}
	}
}
