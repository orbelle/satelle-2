package judge

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/policy"
)

// Story sto_d3626b04 (SPEC 22.3 decisions 3 and 4): a roster entry is
// followed in place by its declared backups.

// scripted answers each agent with its script: APPROVED, or a quota.
type scripted struct {
	mu     sync.Mutex
	quota  map[string]bool
	called []string
}

func (l *scripted) Launch(_ context.Context, s Session) ([]byte, int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.called = append(l.called, s.Agent)
	if l.quota[s.Agent] {
		return []byte("SATELLE-WAIT quota 2099-01-01T00:00:00Z\n"), 75, nil
	}
	return []byte("APPROVED"), 0, nil
}

func reviewRepo(t *testing.T) (dir, rev string) {
	dir = t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q", "-b", "main")
	run("-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-qm", "base")
	return dir, run("rev-parse", "HEAD")
}

// backupSuite is a review of an item a claude agent (family anthropic)
// performed, with roster code-review = ["gemini"] and gemini's backup
// gemini-grok: the grok CLI running gemini-4-neon, family google.
func backupSuite(t *testing.T, l Launcher) (*suite, kernel.Flow) {
	dir, _ := reviewRepo(t)
	p := &policy.Policy{}
	p.Agents = map[string]kernel.Agent{
		"claude":      {Harness: "claude", Family: "anthropic", Launch: []string{"claude"}},
		"gemini":      {Harness: "agy", Family: "google", Launch: []string{"agy"}, ReadOnly: true, Backup: []string{"gemini-grok"}},
		"gemini-grok": {Harness: "grok", Family: "google", Model: "gemini-4-neon", Launch: []string{"grok", "-m", "gemini-4-neon", "--reasoning-effort", "high", "-p", "{prompt}"}, ReadOnly: true},
		"grok":        {Harness: "grok", Family: "xai", Launch: []string{"grok"}, ReadOnly: true},
	}
	p.Rosters = map[string][]string{"code-review": {"gemini"}}
	flow := kernel.Flow{Stations: map[string]kernel.Station{"code": {Agent: "claude", Role: "developer"}}}
	auth := kernel.Authority{"gemini-grok": {Roles: []string{"reviewer"}}, "gemini": {Roles: []string{"reviewer"}}}
	x := &suite{Runner: Runner{Launcher: l}, p: p, control: dir, f: &factory.Factory{Dir: t.TempDir()},
		item: &factory.Item{ID: "sto_1", Member: "self"}, reset: map[string]time.Time{},
		state: &factory.State{Authority: auth, Events: []factory.Event{
			{Operation: factory.OpClaim, Subject: "sto_1", Station: "code", Actor: "claude", ActorKind: ledger.KindAgent},
		}}}
	return x, flow
}

func prepared(t *testing.T, x *suite, flow kernel.Flow, panel int) review {
	t.Helper()
	families, err := x.performers(flow)
	if err != nil {
		t.Fatal(err)
	}
	r, err := x.prepare("review", kernel.Gate{Kind: "judge", Roster: "code-review", Panel: panel}, flow, kernel.Station{}, families)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("git", "-C", x.control, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(string(out))
	r.result.Round, r.result.Base, r.result.Revision, r.result.Policy = 1, head, head, head
	return r
}

// AC1: gemini cooling, the roster ["gemini"] is asked and gemini-grok
// judges in its place; the verdict's evidence names gemini-grok with
// fallback = true and instead_of = "gemini". A performer of family
// anthropic keeps the review cross-family: family is the model's.
func TestARosterEntrysBackupJudgesInItsPlace(t *testing.T) {
	l := &scripted{}
	x, flow := backupSuite(t, l)
	r := prepared(t, x, flow, 1)
	if !slices.Equal(r.roster, []string{"gemini", "gemini-grok"}) || r.backupOf["gemini-grok"] != "gemini" ||
		!slices.Equal(r.result.Candidates, []string{"gemini", "gemini-grok"}) {
		t.Fatalf("roster %v, backups %v, candidates %v", r.roster, r.backupOf, r.result.Candidates)
	}
	// gemini available: it judges, and its backup is not asked.
	if err := x.panel(t.Context(), &r, nil); err != nil {
		t.Fatal(err)
	}
	if r.result.Result != "pass" || !slices.Equal(l.called, []string{"gemini"}) || r.result.Reviews[0].Fallback {
		t.Fatalf("gemini available: %+v, called %v", r.result, l.called)
	}
	// gemini cooling (agent.unavailable until a reset): gemini-grok judges.
	l.called = nil
	x.noteReset(factory.ReviewAttempt{Agent: "gemini", Reset: "2099-01-01T00:00:00Z"})
	r = prepared(t, x, flow, 1)
	if err := x.panel(t.Context(), &r, nil); err != nil {
		t.Fatal(err)
	}
	v := r.result.Reviews
	if r.result.Result != "pass" || !slices.Equal(l.called, []string{"gemini-grok"}) || len(v) != 1 ||
		v[0].Agent != "gemini-grok" || v[0].Family != "google" || !v[0].Fallback || v[0].InsteadOf != "gemini" {
		t.Fatalf("gemini cooling: %+v, called %v", r.result, l.called)
	}
	// gemini's launch proves unavailable: the backup is asked at once.
	x.reset = map[string]time.Time{}
	l.called, l.quota = nil, map[string]bool{"gemini": true}
	r = prepared(t, x, flow, 1)
	if err := x.panel(t.Context(), &r, nil); err != nil {
		t.Fatal(err)
	}
	if r.result.Result != "pass" || !slices.Equal(l.called, []string{"gemini", "gemini-grok"}) || !r.result.Reviews[1].Fallback {
		t.Fatalf("gemini unavailable: %+v, called %v", r.result, l.called)
	}
}

// AC1: a backup fills only its entry's seat: on a panel of two, gemini
// voting leaves its backup unasked and the next entry is asked.
func TestABackupFillsOnlyItsEntrysSeat(t *testing.T) {
	l := &scripted{}
	x, flow := backupSuite(t, l)
	x.p.Rosters["code-review"] = []string{"gemini", "grok"}
	r := prepared(t, x, flow, 2)
	if err := x.panel(t.Context(), &r, nil); err != nil {
		t.Fatal(err)
	}
	if r.result.Result != "pass" || !slices.Equal(l.called, []string{"gemini", "grok"}) {
		t.Fatalf("panel: %+v, called %v", r.result, l.called)
	}
	// A roster of one entry and its backup is one seat: no panel of two.
	x.p.Rosters["code-review"] = []string{"gemini"}
	families, _ := x.performers(flow)
	if _, err := x.prepare("review", kernel.Gate{Kind: "judge", Roster: "code-review", Panel: 2}, flow, kernel.Station{}, families); err == nil {
		t.Fatal("a backup counted as a second seat")
	}
}

// AC4: a judge backup of the same family as any performer on the item is
// dropped (SPEC 12.2).
func TestAJudgeBackupOfAPerformersFamilyIsDropped(t *testing.T) {
	l := &scripted{}
	x, flow := backupSuite(t, l)
	x.p.Agents["gemini"] = kernel.Agent{Harness: "agy", Family: "google", Launch: []string{"agy"}, Backup: []string{"claude", "grok"}}
	families, _ := x.performers(flow)
	r, err := x.prepare("review", kernel.Gate{Kind: "judge", Roster: "code-review", Panel: 1}, flow, kernel.Station{}, families)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.roster, []string{"gemini", "grok"}) || r.result.Excluded["claude"] != "backup of gemini: performer or unknown family" {
		t.Fatalf("roster %v, excluded %v", r.roster, r.result.Excluded)
	}
	// A performer of family google on the item drops gemini and its google
	// backup alike.
	x.p.Agents["gemini"] = kernel.Agent{Harness: "agy", Family: "google", Launch: []string{"agy"}, Backup: []string{"gemini-grok"}}
	x.state.Events = append(x.state.Events, factory.Event{Operation: factory.OpClaim, Subject: "sto_1", Station: "plan", Actor: "gemini-grok", ActorKind: ledger.KindAgent})
	families, _ = x.performers(flow)
	if _, err := x.prepare("review", kernel.Gate{Kind: "judge", Roster: "code-review", Panel: 1}, flow, kernel.Station{}, families); err == nil {
		t.Fatal("a google backup reviews a google performer's work")
	}
}
