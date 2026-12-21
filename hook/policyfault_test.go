package hook

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func policyFaultEvents(r *repo) []string {
	var out []string
	for _, e := range r.events(factory.OpHookGap) {
		if strings.Contains(e.Evidence, `"fault":"policy-unreadable"`) {
			out = append(out, e.Evidence)
		}
	}
	return out
}

func TestAC2HookThatCannotReadThePolicyRecordsAFaultOncePerBinary(t *testing.T) {
	r := newRepo(t)
	r.rev = "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"
	bins := testutil.TempDir(t)
	old := filepath.Join(bins, "satelle-old")
	other := filepath.Join(bins, "satelle-other")
	write(t, old, "old\n")
	write(t, other, "other\n")
	r.env.Binary, r.env.Version, r.env.Harness = old, "2.2.79", "fixture-harness"
	runtimeDir := filepath.Join(r.project, "runtime")

	for _, s := range []string{"s1", "s2", "s3"} {
		if text := context(t, r.run("SessionStart", s, nil), "SessionStart"); !strings.Contains(text, "could not be read") {
			t.Fatalf("the session context still says so: %s", text)
		}
	}
	ev := policyFaultEvents(r)
	if len(ev) != 1 || !strings.Contains(ev[0], old) || !strings.Contains(ev[0], `"version":"2.2.79"`) || !strings.Contains(ev[0], r.rev) || !strings.Contains(ev[0], `"harness":"fixture-harness"`) {
		t.Fatalf("want one fault naming the binary, its version and the revision, got %v", ev)
	}
	faults := PolicyFaults(runtimeDir)
	if len(faults) != 1 || faults[0].Binary != old || faults[0].Version != "2.2.79" || faults[0].Revision != r.rev || faults[0].Harness != "fixture-harness" || faults[0].Cause == "" {
		t.Fatalf("the fault is kept on the host for satelle status: %+v", faults)
	}
	if d := faults[0].Describe(); !strings.Contains(d, old) || !strings.Contains(d, "2.2.79") || !strings.Contains(d, "allowed everything") {
		t.Fatalf("describe: %s", d)
	}

	r.env.Binary = other
	r.run("SessionStart", "s4", nil)
	r.run("SessionStart", "s5", nil)
	if ev := policyFaultEvents(r); len(ev) != 2 || !strings.Contains(ev[1], other) {
		t.Fatalf("another binary records its own fault, once: %v", ev)
	}
	if n := len(PolicyFaults(runtimeDir)); n != 2 {
		t.Fatalf("want two faults kept, got %d", n)
	}

	write(t, old, "rebuilt, a different size\n")
	if faults := PolicyFaults(runtimeDir); len(faults) != 1 || faults[0].Binary != other {
		t.Fatalf("a fault whose binary changed since is no longer shown: %+v", faults)
	}

	r.env.Binary = old
	r.run("SessionStart", "s4b", nil)
	r.run("SessionStart", "s4c", nil)
	if ev := policyFaultEvents(r); len(ev) != 3 || !strings.Contains(ev[2], old) || !strings.Contains(ev[2], `"version":"2.2.79"`) {
		t.Fatalf("a binary rebuilt in place under the same version that still cannot read the policy records its fault again, once: %v", ev)
	}
	if faults := PolicyFaults(runtimeDir); len(faults) != 2 {
		t.Fatalf("the rebuilt binary's fault is shown again: %+v", faults)
	}

	r.apply()
	r.run("SessionStart", "s6", nil)
	r.env.Binary = other
	r.run("SessionStart", "s7", nil)
	if faults := PolicyFaults(runtimeDir); len(faults) != 0 {
		t.Fatalf("a session that reads the policy clears its binary's fault: %+v", faults)
	}
}

func TestAC2AHookWithNoKnownBinaryRecordsNoFault(t *testing.T) {
	r := newRepo(t)
	r.rev = "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"
	r.run("SessionStart", "s1", nil)
	if ev := policyFaultEvents(r); len(ev) != 0 {
		t.Fatalf("no binary, no fault: %v", ev)
	}
}
