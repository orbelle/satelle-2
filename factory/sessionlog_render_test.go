package factory

import (
	"strings"
	"testing"
)

func TestAC3AbandonedHoldRecoveryNamesShowLog(t *testing.T) {
	f, id := rebaseLedger(t, false, resumeBase, resumeFrom)
	if err := f.Return("bob", id, "rework"); err != nil {
		t.Fatal(err)
	}
	claimed, err := f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	if held, err := f.Lapse(id, claimed.Lease.Epoch, LapseEnded, 0, nil); !held || err != nil {
		t.Fatalf("lapse held %v: %v", held, err)
	}
	it := snap(t, f).Items[id]
	want := "satelle show " + id + " --log EPOCH"
	if !strings.Contains(it.Hold.Recovery, want) || !strings.Contains(HoldRecovery(it), want) {
		t.Fatalf("AC3: the abandoned hold's recovery does not name %q: %q", want, HoldRecovery(it))
	}
}

func TestAC2RenderSessionLogShowsTextToolsResultsAndFinalInOrder(t *testing.T) {
	log := strings.Join([]string{
		`{"type":"system","subtype":"init","model":"claude-opus-5-5"}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Reading the file."},{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/x"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"line one\nline two"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t2","name":"Bash","input":{"command":"go test"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t2","is_error":true,"content":[{"type":"text","text":"exit status 1"}]}]}}`,
		`not json from the harness`,
		`{"type":"result","subtype":"error_max_turns","is_error":true,"result":"","errors":["reached the turn limit"]}`,
	}, "\n") + "\n"
	var out strings.Builder
	if err := RenderSessionLog(strings.NewReader(log), &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	order := []string{
		"session: started (model claude-opus-5-5)",
		"assistant: Reading the file.",
		`tool Read: {"file_path":"/x"}`,
		"  result: line one\n    line two",
		`tool Bash: {"command":"go test"}`,
		"  error: exit status 1",
		"| not json from the harness",
		"final error error_max_turns: reached the turn limit",
	}
	at := 0
	for _, w := range order {
		i := strings.Index(got[at:], w)
		if i < 0 {
			t.Fatalf("AC2: %q missing or out of order in\n%s", w, got)
		}
		at += i + len(w)
	}
	out.Reset()
	if err := RenderSessionLog(strings.NewReader(`{"type":"result","subtype":"success","result":"done and presented"}`), &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "final success: done and presented\n" {
		t.Fatalf("AC2: final result rendered %q", out.String())
	}
}
