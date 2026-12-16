package hook

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/agentcheck"
)

// runtimeFiles lists every file under runtime/ but probes/, with its size.
func runtimeFiles(t *testing.T, runtime string) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	err := filepath.WalkDir(runtime, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.Contains(p, string(filepath.Separator)+"probes"+string(filepath.Separator)) {
			return err
		}
		info, err := d.Info()
		if err == nil {
			out[p] = info.Size()
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// AC5: a hook that sees SATELLE_PROBE writes the session it saw to
// runtime/probes/NONCE.json and does nothing else: no lease is bound, no
// session or event is recorded, and no context is printed.
func TestProbeHookRecordsSessionAndBindsNothing(t *testing.T) {
	r := newRepo(t)
	r.apply()
	runtime := filepath.Join(r.project, "runtime")
	before := runtimeFiles(t, runtime)
	e := r.env
	e.Probe = "abc123"
	e.Launch = Launch{Item: "sto_x", Epoch: 1}
	for _, event := range []string{"SessionStart", "UserPromptSubmit", "Stop", "SessionEnd"} {
		out, err := Handle(e, event, r.in(event, "sess-probe", nil))
		if err != nil || len(out) != 0 {
			t.Fatalf("AC5: %s: out %q err %v", event, out, err)
		}
	}
	b, err := os.ReadFile(agentcheck.ProbePath(runtime, "abc123"))
	if err != nil {
		t.Fatalf("AC5: no probe record: %v", err)
	}
	var rec agentcheck.ProbeRecord
	if err := json.Unmarshal(b, &rec); err != nil || rec.Session != "sess-probe" || rec.Nonce != "abc123" || rec.Harness != "claude" {
		t.Fatalf("AC5: record %s (%v)", b, err)
	}
	after := runtimeFiles(t, runtime)
	for p, size := range after {
		if before[p] != size {
			t.Errorf("AC5: the probe hook changed %s", p)
		}
	}
	if len(after) != len(before) {
		t.Errorf("AC5: the probe hook added files: %v -> %v", before, after)
	}
	e.Probe = "../escape"
	if _, err := Handle(e, "SessionStart", r.in("SessionStart", "s2", nil)); err == nil {
		t.Error("AC5: an unsafe nonce must be refused")
	}
}
