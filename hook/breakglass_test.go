package hook

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func (r *repo) commitUnloadable(mode string) {
	r.t.Helper()
	write(r.t, filepath.Join(r.root, ".satelle", "satelle.toml"), "name = \"demo\"\nmode = \""+mode+"\"\nfield_this_build_does_not_know = true\n[members.self]\norigin = \"\"\n[members.self.commands]\ntest = \"go test ./...\"\n")
	gitRun(r.t, r.root, "add", "-f", ".satelle/satelle.toml")
	gitRun(r.t, r.root, "commit", "-q", "-m", "a policy this build cannot load")
	r.rev = gitRun(r.t, r.root, "rev-parse", "HEAD")
}

func TestAC2InEnforceModeAHookThatCannotLoadTheAppliedPolicyRefusesToolCallsNamingTheLoadError(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.commitUnloadable("enforce")
	for _, call := range []map[string]any{bash("git push origin HEAD"), r.writeTool(filepath.Join(r.root, "src", "a.go"))} {
		reason := deny(t, r.run("PreToolUse", "orchestrator", call))
		for _, want := range []string{"rule " + RulePolicyUnreadable, "cannot load the applied policy " + r.rev[:12], "field_this_build_does_not_know", "fails closed"} {
			if !strings.Contains(reason, want) {
				t.Errorf("AC2: the refusal of %v lacks %q: %s", call["tool_name"], want, reason)
			}
		}
	}
	ev := r.events(factory.OpRefused)
	if len(ev) != 2 {
		t.Fatalf("AC2: want 2 refused events, got %+v", ev)
	}
	if got := evidenceOf(t, ev[0]); got["rule"] != RulePolicyUnreadable || got["policy"] != r.rev || !strings.Contains(got["reason"].(string), "field_this_build_does_not_know") {
		t.Fatalf("AC2: the refused event %s", ev[0].Evidence)
	}
	if out := r.run("PreToolUse", "orchestrator", map[string]any{"tool_name": "Read", "tool_input": map[string]any{"file_path": filepath.Join(r.root, "README.md")}}); len(out) != 0 {
		t.Fatalf("AC2: a read is refused: %s", out)
	}
}

func TestAC2TheHarnessHooksModeDecidesWhetherAnUnloadablePolicyFailsClosed(t *testing.T) {
	r := newRepo(t)
	r.apply()
	write(r.t, filepath.Join(r.root, ".satelle", "satelle.toml"), "name = \"demo\"\nmode = \"observe\"\nfield_this_build_does_not_know = true\n[hooks.grok]\nmode = \"enforce\"\n[members.self]\norigin = \"\"\n[members.self.commands]\ntest = \"go test ./...\"\n")
	gitRun(r.t, r.root, "add", "-f", ".satelle/satelle.toml")
	gitRun(r.t, r.root, "commit", "-q", "-m", "grok hooks enforce a policy this build cannot load")
	r.rev = gitRun(r.t, r.root, "rev-parse", "HEAD")
	r.env.Harness = "pi"
	if out := r.run("PreToolUse", "orchestrator", bash("git push origin HEAD")); len(out) != 0 {
		t.Fatalf("AC2: pi hooks, observe by the top-level mode, refuse: %s", out)
	}
	r.env.Harness = "grok"
	if reason := deny(t, r.run("PreToolUse", "orchestrator", bash("git push origin HEAD"))); !strings.Contains(reason, "rule "+RulePolicyUnreadable) {
		t.Fatalf("AC2: grok hooks in enforce mode: %s", reason)
	}
	ev := r.events(factory.OpRefused)
	if len(ev) != 1 || evidenceOf(t, ev[0])["harness"] != "grok" {
		t.Fatalf("AC2: the refused events %+v", ev)
	}
}

func TestAC2InObserveModeAHookThatCannotLoadTheAppliedPolicyStillAllows(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.commitUnloadable("observe")
	if out := r.run("PreToolUse", "orchestrator", bash("git push origin HEAD")); len(out) != 0 {
		t.Fatalf("AC2: observe mode refuses: %s", out)
	}
}

func TestAC3AC4UnderAnOpenBreakGlassOutOfScopeActsAreAllowedAndRecordedNamingItThenRefusedOnceItExpires(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.commitOwned("enforce")
	b, err := r.ledger().OpenBreakGlass("bob", "sev-1: the hub is down", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if out := r.run("PreToolUse", "orchestrator", bash("flyctl deploy")); len(out) != 0 {
		t.Fatalf("AC3: the out-of-scope act is refused under an open break-glass: %s", out)
	}
	ev := r.events(factory.OpWouldRefuse)
	if len(ev) != 1 {
		t.Fatalf("AC3: want the act recorded once, got %+v", ev)
	}
	got := evidenceOf(t, ev[0])
	if got["breakglass"] != b.ID || got["breakglass_person"] != "bob" || got["mode"] != "breakglass" || got["rule"] != "owned-program" || got["command"] != "flyctl deploy" {
		t.Fatalf("AC3: the record does not name the break-glass: %s", ev[0].Evidence)
	}
	if n := len(r.events(factory.OpRefused)); n != 0 {
		t.Fatalf("AC3: %d refusals under the break-glass", n)
	}

	r.now = r.now.Add(time.Hour)
	reason := deny(t, r.run("PreToolUse", "orchestrator", bash("flyctl deploy")))
	if !strings.Contains(reason, "rule owned-program") {
		t.Fatalf("AC4: after expiry: %s", reason)
	}
	if got := evidenceOf(t, r.events(factory.OpRefused)[0]); got["breakglass"] != nil {
		t.Fatalf("AC4: the refusal names an expired break-glass: %v", got)
	}
}

func TestAC4AClosedBreakGlassNoLongerAllowsAndAPublishOrPolicyFaultIsRefusedAgain(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.commitPublishWorkflow()
	b, err := r.ledger().OpenBreakGlass("bob", "sev-1", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	const publish = "gh workflow run Release -f commit=abc"
	if out := r.run("PreToolUse", "orchestrator", bash(publish)); len(out) != 0 {
		t.Fatalf("AC3: a publish is refused under the break-glass: %s", out)
	}
	if ev := r.events(factory.OpWouldRefuse); len(ev) != 1 || evidenceOf(t, ev[0])["breakglass"] != b.ID {
		t.Fatalf("AC3: the publish is not recorded naming the break-glass: %+v", ev)
	}
	r.commitUnloadable("enforce")
	if out := r.run("PreToolUse", "orchestrator", r.writeTool(filepath.Join(r.root, "src", "a.go"))); len(out) != 0 {
		t.Fatalf("AC3: a fail-closed call is refused under the break-glass: %s", out)
	}
	if ev := r.events(factory.OpWouldRefuse); len(ev) != 2 || evidenceOf(t, ev[1])["rule"] != RulePolicyUnreadable || evidenceOf(t, ev[1])["breakglass"] != b.ID {
		t.Fatalf("AC3: the fail-closed call is not recorded naming the break-glass: %+v", ev)
	}

	if _, err := r.ledger().CloseBreakGlass("bob"); err != nil {
		t.Fatal(err)
	}
	if reason := deny(t, r.run("PreToolUse", "orchestrator", r.writeTool(filepath.Join(r.root, "src", "a.go")))); !strings.Contains(reason, "rule "+RulePolicyUnreadable) {
		t.Fatalf("AC4: after close: %s", reason)
	}
	r.commitPublishWorkflow()
	if reason := deny(t, r.run("PreToolUse", "orchestrator", bash(publish))); !strings.Contains(reason, "rule publish-workflow") {
		t.Fatalf("AC4: after close: %s", reason)
	}
}

func TestAC2AHarnessWhoseHooksObserveUnderAnEnforcingTopLevelModeDoesNotFailClosed(t *testing.T) {
	r := newRepo(t)
	r.apply()
	proc := r.policyAt().Process
	write(r.t, filepath.Join(r.root, ".satelle", "satelle.toml"), "name = \"demo\"\nmode = \"enforce\"\nfield_this_build_does_not_know = true\n[hooks.grok]\nmode = \"observe\"\n[members.self]\norigin = \"\"\n[members.self.commands]\ntest = \"go test ./...\"\n")
	gitRun(r.t, r.root, "add", "-f", ".satelle/satelle.toml")
	gitRun(r.t, r.root, "commit", "-q", "-m", "grok hooks observe a policy this build cannot load")
	r.rev = gitRun(r.t, r.root, "rev-parse", "HEAD")
	proc.Mode = kernel.Enforce
	proc.Hooks = map[string]kernel.Hook{"grok": {Mode: kernel.Observe}}
	r.applyObserved(proc, "claude", "pi")
	r.env.Harness = "grok"
	if out := r.run("PreToolUse", "orchestrator", bash("git push origin HEAD")); len(out) != 0 {
		t.Fatalf("AC2: grok hooks declared observe refuse: %s", out)
	}
	r.env.Harness = "pi"
	if reason := deny(t, r.run("PreToolUse", "orchestrator", bash("git push origin HEAD"))); !strings.Contains(reason, "rule "+RulePolicyUnreadable) {
		t.Fatalf("AC2: pi hooks, enforce by the top-level mode: %s", reason)
	}
}

func TestAC2WhenSatelleTomlCannotBeParsedTheAppliedHarnessHooksModeDecides(t *testing.T) {
	r := newRepo(t)
	r.apply()
	proc := r.policyAt().Process
	proc.Mode = kernel.Observe
	proc.Hooks = map[string]kernel.Hook{"grok": {Mode: kernel.Enforce}}
	write(r.t, filepath.Join(r.root, ".satelle", "satelle.toml"), "name = \"demo\"\nmode = [\n")
	gitRun(r.t, r.root, "add", "-f", ".satelle/satelle.toml")
	gitRun(r.t, r.root, "commit", "-q", "-m", "a satelle.toml that does not parse")
	r.rev = gitRun(r.t, r.root, "rev-parse", "HEAD")
	r.applyObserved(proc, "grok")
	if s := r.state(); s.Policy.Revision != r.rev || s.Policy.Mode != string(kernel.Observe) || s.Policy.Hooks["grok"].Mode != kernel.Enforce {
		t.Fatalf("AC2: the applied policy %+v", s.Policy)
	}
	r.env.Harness = "grok"
	if reason := deny(t, r.run("PreToolUse", "orchestrator", bash("git push origin HEAD"))); !strings.Contains(reason, "rule "+RulePolicyUnreadable) {
		t.Fatalf("AC2: grok hooks the applied policy enforces: %s", reason)
	}
	r.env.Harness = "pi"
	if out := r.run("PreToolUse", "orchestrator", bash("git push origin HEAD")); len(out) != 0 {
		t.Fatalf("AC2: pi hooks, observe by the applied top-level mode, refuse: %s", out)
	}
}

func (r *repo) applyObserved(proc kernel.Process, harnesses ...string) {
	r.t.Helper()
	f := r.ledger()
	for _, harness := range harnesses {
		r.observedRuns(f, harness)
	}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, r.rev, nil
	}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) observedRuns(f *factory.Factory, harness string) {
	r.t.Helper()
	for i := range 3 {
		st, err := f.NewStory("bob", factory.StoryFile{Title: "observed " + harness + " " + string(rune('a'+i))})
		if err != nil {
			r.t.Fatal(err)
		}
		for range 4 {
			if _, err := f.Observe(factory.OpHookRun, st.ID, map[string]any{"harness": harness, "checks": []string{"scope"}}, false); err != nil {
				r.t.Fatal(err)
			}
		}
	}
}
