package replica

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

type assessLedger interface {
	PutBlob(data []byte) (string, error)
	RecordAssessment(before *factory.State, id string, a factory.Assessment, attempts []factory.ReviewAttempt) error
}

var (
	_ assessLedger = (*factory.Factory)(nil)
	_ assessLedger = (*Store)(nil)
)

func newAssessedLedger(t *testing.T) *drivenLedger {
	t.Helper()
	x := newDrivenLedger(t)
	f := x.f
	flow := kernel.Flow{Name: "assessed", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog",
		Stations: map[string]kernel.Station{
			"backlog": {Gates: []string{"risk"}, Next: "code", Rounds: 3},
			"code":    {Role: "developer", Agent: "agent", Worktree: true, Next: "done"},
			"done":    {Terminal: true},
		}}
	flow.Risk.Levels = map[string]kernel.RiskLevel{"normal": {AtRaise: kernel.AtRaiseProceed, AtApproval: kernel.AtApprovalProceed}}
	applied, err := f.Snapshot()
	check(t, err)
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"assessed": flow, "test": applied.Policy.Workflows["test"]}}
	proc.Name = "test"
	proc.Members = map[string]kernel.Member{"self": {}}
	proc.Gates = map[string]kernel.Gate{"risk": {Kind: kernel.AssessKind, Skill: "riskelle", Roster: "assessors"}}
	_, err = f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, policyRev, nil })
	check(t, err)
	r, err := f.NewStory("bob", factory.StoryFile{Title: "assessed", Workflow: "assessed"})
	check(t, err)
	_, err = f.ConfirmStory("bob", r.ID)
	check(t, err)
	x.id = r.ID
	if it := x.item(t); !it.AwaitsAssessment() {
		t.Fatalf("the story does not await its assessment: %+v", it)
	}
	return x
}

func reapply(t *testing.T, f *factory.Factory, s *factory.State) {
	t.Helper()
	proc := kernel.Process{Workflows: s.Policy.Workflows}
	proc.Gates = s.Policy.Gates
	proc.Name = "test"
	proc.Members = map[string]kernel.Member{"self": {}}
	rev := strings.Repeat("e", 40)
	if s.Policy.Revision == rev {
		rev = strings.Repeat("f", 40)
	}
	_, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, rev, nil })
	check(t, err)
}

func assess(t *testing.T, l assessLedger, x *drivenLedger, read func() *factory.State, refused func(string, error)) {
	t.Helper()
	out, err := l.PutBlob([]byte("RISK normal"))
	check(t, err)
	assessment := func(s *factory.State) (factory.Assessment, []factory.ReviewAttempt) {
		it := s.Items[x.id]
		a := factory.Assessment{Moment: kernel.MomentRaise, Gate: it.Assessing.Gate, Workflow: it.Assessing.Workflow, Level: "normal",
			Factors: []factory.RiskFactor{{Name: "blast", Level: "normal", Reason: "one package"}},
			Policy:  s.Policy.Revision, Base: base, InboxRevision: it.Assessing.Revision, Digest: it.Assessing.Digest}
		return a, []factory.ReviewAttempt{{Agent: "gemini", Family: "google", Session: x.id + "-s", Prompt: out, Context: out, Output: out, Result: "pass"}}
	}
	before := read()
	a, attempts := assessment(before)
	reapply(t, x.f, before)
	x.now.Add(1000)
	refused(factory.OpRiskAssessed, l.RecordAssessment(before, x.id, a, attempts))
	before = read()
	a, attempts = assessment(before)
	check(t, l.RecordAssessment(before, x.id, a, attempts))
	if it := x.item(t); it.AwaitsAssessment() || it.Station != "backlog" {
		t.Fatalf("after the assessment: at %q, awaiting %v", it.Station, it.AwaitsAssessment())
	}
}

func TestAC1TheLocalStoreRecordsARiskAssessmentThroughTheDriverLedgerAsTheFactoryDoes(t *testing.T) {
	direct, wrapped := newAssessedLedger(t), newAssessedLedger(t)
	store := &Store{Local: wrapped.f}
	from, fromWrapped := head(t, direct.f), head(t, wrapped.f)
	assess(t, direct.f, direct, func() *factory.State {
		s, err := direct.f.Snapshot()
		check(t, err)
		return s
	}, stale(t, false))
	assess(t, store, wrapped, func() *factory.State {
		s, err := store.Snapshot()
		check(t, err)
		return s
	}, stale(t, false))
	want, got := direct.ops(t, from), wrapped.ops(t, fromWrapped)
	if !slices.Equal(want, got) || !slices.Contains(got, factory.OpRiskAssessed) {
		t.Fatalf("the local store recorded\n%v\nthe factory\n%v", got, want)
	}
}

func TestAC1AJoinedDriverLeavesTheRiskAssessmentToTheHubHostsDriver(t *testing.T) {
	x := newAssessedLedger(t)
	d := join(t, x.f, x.serve(t), "driver")
	check(t, d.Sync(t.Context(), false))
	s, err := d.Snapshot()
	check(t, err)
	it := s.Items[x.id]
	out := factory.BlobDigest([]byte("RISK normal"))
	a := factory.Assessment{Moment: kernel.MomentRaise, Gate: it.Assessing.Gate, Workflow: it.Assessing.Workflow, Level: "normal",
		Policy: s.Policy.Revision, Base: base, InboxRevision: it.Assessing.Revision, Digest: it.Assessing.Digest}
	from := head(t, x.f)
	err = d.RecordAssessment(s, x.id, a, []factory.ReviewAttempt{{Agent: "gemini", Family: "google", Session: "s", Prompt: out, Context: out, Output: out, Result: "pass"}})
	if !errors.Is(err, ErrAssessAtHub) {
		t.Fatalf("a joined driver recorded a risk assessment: %v", err)
	}
	if ops := x.ops(t, from); len(ops) != 0 || !x.item(t).AwaitsAssessment() {
		t.Fatalf("the hub recorded %v for a joined driver's assessment", ops)
	}
}
