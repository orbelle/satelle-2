package judge

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// Story sto_5c430ce3 (SPEC 22.2 decision 4): judges and reviewer-approvers
// get the composed constitution in their cold prompt, and the verdict's
// recorded prompt covers it.

// recording approves and keeps every prompt it was given.
type recording struct {
	mu      sync.Mutex
	prompts []string
}

func (l *recording) Launch(_ context.Context, s Session) ([]byte, int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prompts = append(l.prompts, s.Prompt)
	return []byte("APPROVED"), 0, nil
}

// reviewerPrompts runs one judge and one approval session on a story of
// member, with the policy loaded at the applied revision of repo, and
// returns each kind's recorded prompt blob after checking its digest is
// the prompt the session was given.
func reviewerPrompts(t *testing.T, repo, applied, member string) map[string]string {
	t.Helper()
	p, err := policy.Load(repo, applied)
	if err != nil {
		t.Fatal(err)
	}
	p.Agents = map[string]kernel.Agent{"grok": {Harness: "grok", Family: "xai", Launch: []string{"grok"}, ReadOnly: true}}
	l := &recording{}
	f := &factory.Factory{Dir: t.TempDir()}
	x := suite{Runner: Runner{Launcher: l}, p: p, state: &factory.State{}, control: repo, f: f, reset: map[string]time.Time{},
		item: &factory.Item{ID: "sto_1", Member: member, Fields: map[string]string{"title": "t"}}}
	out := map[string]string{}
	for _, kind := range []string{"judge", "approval"} {
		r := review{def: kernel.Gate{Kind: kind}, timeout: time.Minute,
			result: factory.CheckResult{Gate: kind, Kind: kind, Round: 1, Base: applied, Revision: applied, Policy: applied}}
		input, err := x.inputs(t.Context(), repo, &r, factory.CheckResult{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		v, err := x.attempt(t.Context(), repo, "grok", input, &r, 0)
		if err != nil || v.Result != "pass" {
			t.Fatalf("%s: %+v %v", kind, v, err)
		}
		given := l.prompts[len(l.prompts)-1]
		blob, err := f.Blob(v.Prompt)
		if err != nil || string(blob) != given || v.Prompt != factory.BlobDigest([]byte(given)) {
			t.Fatalf("%s: the recorded prompt %s is not what the reviewer got (%v)", kind, v.Prompt, err)
		}
		recorded, err := f.Blob(v.Context)
		if err != nil || !strings.Contains(string(recorded), p.ConstitutionPrompt(member)) {
			t.Fatalf("%s: the recorded context lacks the constitution (%v):\n%s", kind, err, recorded)
		}
		out[kind] = string(blob)
	}
	return out
}

// AC2, AC3, AC5, AC6: the judge's and the approver's recorded prompts hold
// the factory's constitution then satelle-2's, the same section the
// performer's prompt holds (kernel.ConstitutionPrompt), never an unapplied
// edit and never satelle-2-infra's; and the other way round.
func TestReviewerPromptsCarryTheComposedConstitution(t *testing.T) {
	repo, applied := testutil.ConstitutionRepo(t, true, true)
	p, err := policy.Load(repo, applied)
	if err != nil {
		t.Fatal(err)
	}
	section := p.ConstitutionPrompt("satelle-2")
	for kind, prompt := range reviewerPrompts(t, repo, applied, "satelle-2") {
		factoryAt, memberAt := strings.Index(prompt, testutil.FactoryConstitution), strings.Index(prompt, testutil.MemberConstitution)
		if !strings.Contains(prompt, section) || factoryAt < 0 || memberAt < factoryAt || memberAt > strings.Index(prompt, "Review skill") {
			t.Fatalf("%s prompt lacks the composed constitution before the skill:\n%s", kind, prompt)
		}
		for _, never := range []string{testutil.UnappliedEdit, testutil.InfraConstitution, "satelle-2-infra"} {
			if strings.Contains(prompt, never) {
				t.Fatalf("%s prompt carries %q:\n%s", kind, never, prompt)
			}
		}
	}
	for kind, prompt := range reviewerPrompts(t, repo, applied, "satelle-2-infra") {
		if !strings.Contains(prompt, testutil.InfraConstitution) || strings.Contains(prompt, testutil.MemberConstitution) ||
			strings.Contains(prompt, "members/satelle-2/") || strings.Contains(prompt, testutil.UnappliedEdit) {
			t.Fatalf("%s prompt of satelle-2-infra:\n%s", kind, prompt)
		}
	}
}

// AC4: a member with none of its own gets the factory's only; with no
// constitution at all the reviewer's prompt has no constitution section.
func TestReviewerPromptsWithoutAMembersConstitution(t *testing.T) {
	repo, applied := testutil.ConstitutionRepo(t, true, false)
	for kind, prompt := range reviewerPrompts(t, repo, applied, "satelle-2") {
		if !strings.Contains(prompt, testutil.FactoryConstitution) || strings.Contains(prompt, "members/") || strings.Count(prompt, "### .satelle/") != 1 {
			t.Fatalf("%s prompt, factory's only:\n%s", kind, prompt)
		}
	}
	repo, applied = testutil.ConstitutionRepo(t, false, false)
	for kind, prompt := range reviewerPrompts(t, repo, applied, "satelle-2") {
		if strings.Contains(prompt, "## Constitution") || strings.Contains(prompt, "constitution.md") {
			t.Fatalf("%s prompt, no constitution, yet a section:\n%s", kind, prompt)
		}
	}
}
