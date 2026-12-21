package replica

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
)

// sessionDoneLedger is a hub whose story had a session (epoch 1) and is done,
// with its improvement review due.
func sessionDoneLedger(t *testing.T) (*factory.Factory, string) {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "bob"})
	check(t, err)
	check(t, f.AddPrincipal("bob", "driver", kernel.Principal{Roles: []string{factory.DriverRole}}))
	check(t, f.AddPrincipal("bob", "agent", kernel.Principal{Roles: []string{"developer"}}))
	repeat := 2
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"test": {Name: "test", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{
			"code": {Role: "developer", Agent: "agent", Worktree: true, Scope: kernel.Scope{Write: []string{"**"}}, Next: "done"},
			"done": {Terminal: true}}}}}
	proc.Name, proc.Members = "test", map[string]kernel.Member{"self": {}}
	proc.Kaizen = &kernel.KaizenSettings{Skill: "kaizen-review", Roster: "kaizen", Repeat: &repeat, Workflow: "test"}
	_, err = f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, strings.Repeat("a", 40), nil
	})
	check(t, err)
	r, err := f.NewStory("bob", factory.StoryFile{Title: "had a session"})
	check(t, err)
	_, err = f.ConfirmStory("bob", r.ID)
	check(t, err)
	claimed, err := f.Claim("agent", factory.Claim{Item: r.ID})
	check(t, err)
	n := claimed.Epoch
	tip := strings.Repeat("c", 40)
	check(t, f.RecordWorktree("agent", r.ID, n, "story/"+r.ID, base))
	check(t, f.Push("agent", r.ID, n, "", tip))
	check(t, f.PushConfirmed("agent", r.ID, n, tip))
	_, err = f.Present("agent", r.ID, n, tip)
	check(t, err)
	s, err := f.Snapshot()
	check(t, err)
	check(t, f.AdvanceUngated(s, r.ID))
	s, err = f.Snapshot()
	check(t, err)
	if it := s.Items[r.ID]; !it.Done || it.Epoch == 0 {
		t.Fatalf("story not done after a session: done %v epoch %d", it.Done, it.Epoch)
	}
	if due := s.ImprovementsDue(); !slices.Equal(due, []string{r.ID}) {
		t.Fatalf("improvement reviews due %v", due)
	}
	return f, r.ID
}

// K4: an item-fenced driver act on a finished story (its session log) names
// the hub's epoch, so the hub takes it.
func TestJoinedDriverActOnAStoryDoneAtEpochNNamesItsEpoch(t *testing.T) {
	f, id := sessionDoneLedger(t)
	x := &drivenLedger{f: f}
	joined := join(t, f, x.serve(t), "driver")
	check(t, joined.Sync(t.Context(), false))
	lease, err := joined.ClaimDriver("", factory.DriverClaim{Host: "machine-a"})
	check(t, err)
	d := joined.AtDriverEpoch(lease.Epoch)
	if err := d.RecordStoryFileRemoved(id, ".satelle/stories/gone.md"); err != nil && strings.Contains(err.Error(), "is at epoch") {
		t.Fatalf("an item act on a story done at epoch 1 named another epoch: %v", err)
	}
}

// A joined replica holds a done story as its stub, which carries no epoch, so
// it names epoch 0; the hub must still take the story's improvement record
// (a hotfix: every review of a story that had a session was refused with
// "is at epoch N, not 0" and run again each minute).
func TestJoinedDriverRecordsTheImprovementOfAStoryDoneAtEpochN(t *testing.T) {
	for _, op := range []string{factory.OpImprovementFinding, factory.OpImprovementFailed} {
		t.Run(op, func(t *testing.T) {
			f, id := sessionDoneLedger(t)
			x := &drivenLedger{f: f}
			joined := join(t, f, x.serve(t), "driver")
			check(t, joined.Sync(t.Context(), false))
			lease, err := joined.ClaimDriver("", factory.DriverClaim{Host: "machine-a"})
			check(t, err)
			d := joined.AtDriverEpoch(lease.Epoch)
			rs, err := d.Snapshot()
			check(t, err)
			if it := rs.Items[id]; it == nil || !it.Done || !it.Stubbed() {
				t.Fatalf("the replica holds the done story as %+v, not its stub", it)
			}
			// K4: a driver act on the finished story names the hub's epoch, not 0.
			if n, err := d.itemEpoch(id); err != nil || n != 1 {
				t.Fatalf("the replica names epoch %d for a story done at epoch 1: %v", n, err)
			}
			after := head(t, f)
			wrote, err := d.RecordImprovementWait(id, "timeout", "gemini: slow")
			if err != nil || !wrote {
				t.Fatalf("improvement.wait on a story done at epoch N: %v %v", wrote, err)
			}
			output, err := d.PutBlob([]byte(`{"change":false}`))
			check(t, err)
			if op == factory.OpImprovementFinding {
				out, err := d.RecordImprovement(id, factory.ImprovementReport{Agent: "gemini", Family: "google", Output: output})
				if err != nil || out.Outcome != factory.ImprovementNone {
					t.Fatalf("improvement finding on a story done at epoch N: %+v %v", out, err)
				}
			} else {
				check(t, d.RecordImprovementFailure(id, factory.ImprovementFailure{Agent: "gemini", Family: "google", Cause: "reply", Reason: "no JSON", Output: output}))
			}
			if ops := x.ops(t, after); !slices.Equal(ops, []string{factory.OpImprovementWait, op}) {
				t.Fatalf("recorded %v", ops)
			}
			s, err := f.Snapshot()
			check(t, err)
			if due := s.ImprovementsDue(); len(due) != 0 {
				t.Fatalf("reviews still due %v", due)
			}
			_, err = d.RecordImprovement(id, factory.ImprovementReport{Agent: "gemini"})
			if err == nil || !errors.Is(err, factory.ErrNoImprovementDue) {
				t.Fatalf("a second finding: %v", err)
			}
		})
	}
}

// F1: an improvement record names no story epoch, so it reads nothing from the
// hub; another act on a finished story reads the epoch alone, and a failed
// read is returned, never sent as epoch 0.
func TestAFinishedStorysEpochIsReadAloneAndOnlyWhenTheActIsFencedOnIt(t *testing.T) {
	f, id := sessionDoneLedger(t)
	var reads, whole atomic.Int64
	var fail atomic.Bool
	h := hub.NewHandler(f)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, hub.ItemsPath) {
			if r.URL.Query().Get("only") != hub.OnlyEpoch {
				whole.Add(1)
			} else {
				reads.Add(1)
				if fail.Load() {
					http.Error(w, "item store down", http.StatusInternalServerError)
					return
				}
			}
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	joined := join(t, f, srv.URL, "driver")
	joined.NoShedRetry = true
	check(t, joined.Sync(t.Context(), false))
	lease, err := joined.ClaimDriver("", factory.DriverClaim{Host: "machine-a"})
	check(t, err)
	d := joined.AtDriverEpoch(lease.Epoch)
	wholeBefore := whole.Load()

	if _, err := d.RecordImprovementWait(id, "timeout", "gemini: slow"); err != nil {
		t.Fatalf("improvement wait: %v", err)
	}
	if n := reads.Load(); n != 0 {
		t.Fatalf("an improvement record read the story's epoch %d times", n)
	}

	fail.Store(true)
	x := &drivenLedger{f: f}
	before := head(t, f)
	err = d.RecordStoryFileRemoved(id, ".satelle/stories/gone.md")
	if err == nil || !strings.Contains(err.Error(), "the epoch of finished "+id) {
		t.Fatalf("an act on a finished story whose epoch could not be read: %v", err)
	}
	if ops := x.ops(t, before); len(ops) != 0 {
		t.Fatalf("the act was sent anyway: %v", ops)
	}

	if reads.Load() == 0 {
		t.Fatal("the act on a finished story did not read its epoch")
	}
	fail.Store(false)
	failed := reads.Load()
	if err := d.RecordStoryFileRemoved(id, ".satelle/stories/gone.md"); err != nil && strings.Contains(err.Error(), "is at epoch") {
		t.Fatalf("an act on a finished story named another epoch: %v", err)
	}
	if n := reads.Load() - failed; n != 1 {
		t.Fatalf("epoch reads for one act %d, want 1", n)
	}
	if n := whole.Load() - wholeBefore; n != 0 {
		t.Fatalf("the driver read the whole item %d times for its epoch", n)
	}
}
