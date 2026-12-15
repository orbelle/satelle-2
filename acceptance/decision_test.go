package acceptance_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func missingFormat(t *testing.T, f *factory.Factory, id string) {
	t.Helper()
	if _, err := f.Do("worker", factory.Command{Op: "submit", ID: id, Fields: map[string]string{"intent": "normalise format"}}); err == nil {
		t.Fatal("intake did not detect missing format")
	}
}

func TestG05(t *testing.T) {
	f := newDecisionFactory(t)

	missingFormat(t, f, "bad-input")
	delegated := factory.Command{
		Op:       "resolve",
		ID:       "bad-input",
		Policy:   "delegated-remedy",
		Revision: "r1",
		Fields:   map[string]string{"effect": "intake correction applied"},
	}
	got, err := f.Do("worker", delegated)
	if err != nil {
		t.Fatal(err)
	}
	if got.Request.Status != "delegated" || got.Request.Effect == "" {
		t.Fatalf("delegated remedy had no observable effect: %#v", got.Request)
	}
	before := snapshot(t, f)
	if it := before.Items["bad-input"]; it.Hold != nil || it.Station != "plan" || it.Fields["format"] != "standard" {
		t.Fatalf("remedy did not correct and recheck intake: %+v", it)
	}
	again, err := f.Do("worker", delegated)
	if err != nil {
		t.Fatal(err)
	}
	after := snapshot(t, f)
	if again.ID != got.ID || len(after.Events) != len(before.Events) {
		t.Fatal("replayed delegated remedy produced a duplicate interruption or effect")
	}

	prior := factory.Command{Op: "resolve", ID: "known", Policy: "business-approval", Revision: "r1"}
	ruling, err := f.Do("worker", prior)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Do("reviewer", factory.Command{Op: "answer", ID: ruling.ID, Policy: prior.Policy, Answer: "approved"}); err != nil {
		t.Fatal(err)
	}
	before = snapshot(t, f)
	reused, err := f.Do("worker", prior)
	if err != nil || reused.Request.Answer != "approved" || len(snapshot(t, f).Events) != len(before.Events) {
		t.Fatal("valid prior ruling interrupted operator again", err)
	}
	open := factory.Command{
		Op:       "resolve",
		ID:       "business-outcome",
		Policy:   "business-decision",
		Revision: "r1",
		Evidence: "risk and consequence",
		Fields:   map[string]string{"consequence": "publishes customer-visible behavior"},
		Options:  []string{"accept", "reject"},
	}
	req, err := f.Do("worker", open)
	if err != nil {
		t.Fatal(err)
	}
	again, err = f.Do("worker", open)
	if err != nil {
		t.Fatal(err)
	}
	state := snapshot(t, f)
	waiting := 0
	for _, r := range state.Requests {
		if r.Status == "open" {
			waiting++
		}
	}
	if again.ID != req.ID || waiting != 1 || len(state.Requests) != 3 {
		t.Fatal("waiting decision was interrupted more than once")
	}
	if req.Request.Mode != "decision" || len(req.Request.Options) != 2 || req.Request.Consequence == "" {
		t.Fatalf("unsettled business outcome was not recorded as a real decision: %#v", req.Request)
	}
}

func TestG06(t *testing.T) {
	// One exact correction, three explicit grants. Observe the actual item,
	// not just the status of the request.
	for _, mode := range []string{"delegated", "approval", "person"} {
		t.Run(mode, func(t *testing.T) {
			f := newDecisionFactory(t)
			cfg := snapshot(t, f).Config
			p := cfg.Policies["delegated-remedy"]
			p.Mode = mode
			p.ReviewerRole = "reviewer"
			if mode == "person" {
				p.PerformerRole = "operator"
			}
			cfg.Policies["delegated-remedy"] = p
			if err := f.Configure("operator", cfg); err != nil {
				t.Fatal(err)
			}
			missingFormat(t, f, "format")
			c := factory.Command{Op: "resolve", ID: "format", Policy: "delegated-remedy", Revision: "r1", Evidence: "input is missing format"}
			r, err := f.Do("worker", c)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.Do("worker", c); err != nil {
				t.Fatal(err)
			}
			s := snapshot(t, f)
			if len(s.Requests) != 1 {
				t.Fatal("duplicate request")
			}
			if mode != "delegated" {
				if s.Items["format"].Hold == nil || r.Request.Status != "open" {
					t.Fatal("reserved action was executed")
				}
				if _, err := f.Do("worker", factory.Command{Op: "resume", ID: "format", Fields: map[string]string{"format": "standard"}}); err == nil {
					t.Fatal("resume bypassed authority")
				}
				if _, err := f.Do("worker", factory.Command{Op: "resume", ID: "format", Fields: map[string]string{"format": "alternate"}}); err == nil || snapshot(t, f).Items["format"].Fields["format"] != "" {
					t.Fatal("a different value displaced the reserved correction")
				}
				answer := factory.Command{Op: "answer", ID: r.ID, Policy: c.Policy, Answer: "approved"}
				if mode == "approval" {
					if _, err := f.Do("reviewer", answer); err != nil {
						t.Fatal(err)
					}
					if _, err := f.Do("worker", c); err != nil {
						t.Fatal(err)
					}
				} else {
					if _, err := f.Do("operator", answer); err == nil {
						t.Fatal("approval performed a personal task")
					}
					answer.Answer = "performed"
					answer.Receipt = personReceipt(r.Request.Scope, "capable-agent", "performed")
					if _, err := f.Do("capable-agent", answer); err == nil || snapshot(t, f).Items["format"].Hold == nil {
						t.Fatal("a capable non-person performed the reserved correction")
					}
					answer.Receipt = personReceipt(r.Request.Scope, "operator", "performed")
					if _, err := f.Do("operator", answer); err != nil {
						t.Fatal(err)
					}
				}
			}
			if it := snapshot(t, f).Items["format"]; it.Fields["format"] != "standard" || it.Hold != nil || it.Station != "plan" {
				t.Fatalf("correction did not run: %+v", it)
			}
			next, err := f.Do("worker", factory.Command{Op: "advance", ID: "format", Station: "plan"})
			if err != nil || next.Item.Station != "code" {
				t.Fatalf("corrected intake lacks valid worker authority: %v", err)
			}
		})
	}
	f := newDecisionFactory(t)

	missingFormat(t, f, "safe-remedy")
	if got, err := f.Do("worker", factory.Command{
		Op:     "resolve",
		ID:     "safe-remedy",
		Policy: "delegated-remedy",
		Fields: map[string]string{"effect": "remedy executed"},
	}); err != nil || got.Request.Status != "delegated" {
		t.Fatalf("delegated execution failed: %#v %v", got.Request, err)
	}

	approval, err := f.Do("worker", factory.Command{
		Op:     "resolve",
		ID:     "change-r1",
		Policy: "business-approval",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Do("worker", factory.Command{
		Op:     "answer",
		ID:     approval.ID,
		Policy: "business-approval",
		Answer: "approved",
	}); err == nil {
		t.Fatal("performer certified its own approval")
	}
	if _, err := f.Do("scheduler", factory.Command{
		Op:     "answer",
		ID:     approval.ID,
		Policy: "business-approval",
		Answer: "approved",
	}); err == nil {
		t.Fatal("scheduler waived approval gate")
	}
	if got, err := f.Do("reviewer", factory.Command{
		Op:     "answer",
		ID:     approval.ID,
		Policy: "business-approval",
		Answer: "approved",
	}); err != nil || got.Request.Status != "answered" {
		t.Fatalf("reviewer approval failed: %#v %v", got.Request, err)
	}
	rejected, err := f.Do("worker", factory.Command{
		Op:     "resolve",
		ID:     "change-r2",
		Policy: "business-approval",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Do("reviewer", factory.Command{
		Op:     "answer",
		ID:     rejected.ID,
		Policy: "business-approval",
		Answer: "rejected",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Do("reviewer2", factory.Command{
		Op:     "consume",
		ID:     rejected.ID,
		Policy: "business-approval",
	}); err == nil {
		t.Fatal("rejected approval consumed as success")
	}

	action, err := f.Do("worker", factory.Command{
		Op:     "resolve",
		ID:     "person-action",
		Policy: "person-action",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Do("capable-agent", factory.Command{
		Op:      "answer",
		ID:      action.ID,
		Policy:  "person-action",
		Answer:  "operator said yes",
		Receipt: personReceipt(action.Request.Scope, "capable-agent", "operator said yes"),
	}); err == nil {
		t.Fatal("non-person performed person-only action")
	}
	if _, err := f.Do("operator", factory.Command{
		Op:     "answer",
		ID:     action.ID,
		Policy: "person-action",
		Answer: "performed",
	}); err == nil {
		t.Fatal("person-only action accepted without receipt")
	}
	if _, err := f.Do("operator", factory.Command{
		Op:      "answer",
		ID:      action.ID,
		Policy:  "person-action",
		Answer:  "performed",
		Receipt: personReceipt("different-scope", "operator", "performed"),
	}); err == nil {
		t.Fatal("person-only action accepted receipt for another scope")
	}
	if got, err := f.Do("operator", factory.Command{
		Op:      "answer",
		ID:      action.ID,
		Policy:  "person-action",
		Answer:  "performed",
		Receipt: personReceipt(action.Request.Scope, "operator", "performed"),
	}); err != nil || got.Request.Receipt == "" {
		t.Fatalf("person receipt rejected: %#v %v", got.Request, err)
	}
}

func TestG07(t *testing.T) {
	f := newDecisionFactory(t)
	req, err := f.Do("worker", factory.Command{
		Op:       "resolve",
		ID:       "change-r1",
		Policy:   "business-approval",
		Revision: "r1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Do("reviewer", factory.Command{
		Op:     "answer",
		ID:     req.ID,
		Policy: "business-approval",
		Answer: "approved",
	}); err != nil {
		t.Fatal(err)
	}

	consume := factory.Command{
		Op:       "consume",
		ID:       req.ID,
		Policy:   "business-approval",
		Revision: "r1",
		Fields:   map[string]string{"subject": "change-r1"},
	}
	restarted, err := factory.Open(f.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := restarted.Do("reviewer2", consume); err != nil || got.Request.Status != "consumed" {
		t.Fatalf("different reviewer could not consume authoritative record: %#v %v", got.Request, err)
	}
	events := len(snapshot(t, restarted).Events)
	if _, err := restarted.Do("reviewer2", consume); err != nil || len(snapshot(t, restarted).Events) != events {
		t.Fatal("replay consumed evidence more than once")
	}

	unrelated := cloneFactory(t, f)
	cfg := snapshot(t, unrelated).Config
	cfg.LeaseSeconds = 60
	if err := unrelated.Configure("operator", cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := unrelated.Do("reviewer2", consume); err != nil {
		t.Fatalf("unrelated configuration change invalidated answer: %v", err)
	}

	changedSubject := consume
	changedSubject.Fields = map[string]string{"subject": "change-r2"}
	if _, err := cloneFactory(t, f).Do("reviewer2", changedSubject); err == nil {
		t.Fatal("changed approved subject reused answer")
	}
	changedRevision := consume
	changedRevision.Revision = "r2"
	if _, err := cloneFactory(t, f).Do("reviewer2", changedRevision); err == nil {
		t.Fatal("changed approved revision reused answer")
	}
	changedPolicy := cloneFactory(t, f)
	cfg = snapshot(t, changedPolicy).Config
	policy := cfg.Policies["business-approval"]
	policy.Version = "v2"
	cfg.Policies["business-approval"] = policy
	if err := changedPolicy.Configure("operator", cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := changedPolicy.Do("reviewer2", consume); err == nil {
		t.Fatal("changed relevant policy reused answer")
	}
	if _, err := changedPolicy.Do("reviewer2", factory.Command{
		Op:     "consume",
		ID:     req.ID,
		Policy: "business-approval",
	}); err == nil {
		t.Fatal("changed relevant policy reused answer by request ID")
	}
}

func newDecisionFactory(t *testing.T) *factory.Factory {
	t.Helper()
	forge := testutil.TempDir(t)
	cfg := factory.DefaultConfig("decision-acceptance", forge)
	intake := cfg.Flow.Stations["intake"]
	intake.Checks = append(intake.Checks, kernel.Check{Field: "format", Op: "equal", Value: "standard"})
	cfg.Flow.Stations["intake"] = intake
	cfg.Policies = map[string]factory.Policy{
		"delegated-remedy":  {Mode: "delegated", Field: "format", Value: "standard", PerformerRole: "worker", Version: "v1"},
		"business-decision": {Mode: "decision", PerformerRole: "worker", ReviewerRole: "reviewer", Version: "v1"},
		"business-approval": {Mode: "approval", PerformerRole: "worker", ReviewerRole: "reviewer", Version: "v1"},
		"person-action":     {Mode: "person", PerformerRole: "operator", Version: "v1"},
	}
	auth := factory.DefaultAuthority()
	auth["capable-agent"] = kernel.Principal{Roles: []string{"operator"}}
	reviewer := auth["reviewer"]
	reviewer.Person = true
	auth["reviewer"] = reviewer
	reviewer2 := auth["reviewer2"]
	reviewer2.Person = true
	auth["reviewer2"] = reviewer2
	f, err := factory.Create(testutil.TempDir(t), cfg, auth)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func snapshot(t *testing.T, f *factory.Factory) *factory.State {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func cloneFactory(t *testing.T, f *factory.Factory) *factory.Factory {
	t.Helper()
	src := snapshot(t, f)
	data, err := json.Marshal(src)
	if err != nil {
		t.Fatal(err)
	}
	var cloned factory.State
	if err := json.Unmarshal(data, &cloned); err != nil {
		t.Fatal(err)
	}
	dir := testutil.TempDir(t)
	if err := os.WriteFile(filepath.Join(dir, "state.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lock"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	out, err := factory.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func personReceipt(scope, actor, answer string) string {
	data, err := json.Marshal(struct{ Scope, Actor, Answer string }{scope, actor, answer})
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(data)
	return "receipt:" + hex.EncodeToString(sum[:])
}
