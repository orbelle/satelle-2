package integration

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

// Separate processes must agree on both the work and the evidence after every
// command. Use the same example adapter a new operator can run locally.
func TestDisposableFactoryCLI(t *testing.T) {
	t.Parallel()
	clearSatelleEnv(t)
	root := testutil.TempDir(t)
	bin, adapter := testutil.Executable(root, "satelle"), testutil.Executable(root, "labels")
	build := exec.Command("go", "build", "-trimpath", "-tags", "satelle_testfixture", "-o", root, "../cmd/satelle", "../examples/labels")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI and adapter: %v: %s", err, out)
	}
	dir := filepath.Join(root, "authority")
	forge := testutil.TempDir(t)
	call := func(input string, args ...string) []byte {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"-dir", dir}, args...)...)
		cmd.Stdin = bytes.NewBufferString(input)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("satelle %v, input %s: %v: %s", args, input, err, out)
		}
		return out
	}
	do := func(actor, input string) {
		t.Helper()
		call(input, "-actor", actor, "-runner", adapter, "do")
	}
	call("", "init")
	call("", "-forge", forge, "commission-example")
	do("operator", `{"Op":"goal","ID":"welcome","Fields":{"objective":"Greet people in English and French"},"Options":["en","fr"],"Items":["en","fr"],"Files":{"en":"en","fr":"fr"}}`)
	do("worker", `{"Op":"submit","ID":"en","Fields":{"intent":"English greeting","label":"Hello"}}`)
	do("worker", `{"Op":"submit","ID":"fr","Fields":{"intent":"French greeting","label":"Bonjour"}}`)
	for range 8 {
		call("", "-actor", "worker2", "-adapter", adapter, "work")
	}
	for range 2 {
		call("", "-actor", "reviewer", "-adapter", adapter, "work")
	}
	do("scheduler", `{"Op":"build","ID":"both","Items":["en","fr"]}`)
	do("tester", `{"Op":"integrate","ID":"both"}`)
	do("evaluator", `{"Op":"validate","ID":"welcome","Revision":"both"}`)
	do("publisher", `{"Op":"release","ID":"both"}`)
	do("evaluator", `{"Op":"close","ID":"welcome"}`)
	var state factory.State
	if err := json.Unmarshal(call("", "status", "--raw"), &state); err != nil {
		t.Fatal(err)
	}
	candidate := state.Candidates["both"]
	if candidate == nil || !candidate.Released || state.Goals["welcome"] == nil || !state.Goals["welcome"].Closed {
		t.Fatalf("incomplete release: %+v", state.Events)
	}
	content, err := os.ReadFile(candidate.ReleasePath)
	if err != nil || !bytes.Equal(content, candidate.Artifact) || !bytes.Contains(content, []byte("Bonjour\n")) || !bytes.Contains(content, []byte("Hello\n")) {
		t.Fatalf("unexpected release at %q: %v", candidate.ReleasePath, err)
	}
}
