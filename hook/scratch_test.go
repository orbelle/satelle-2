package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/replica"
)

func (r *repo) orchestrator() string {
	r.t.Helper()
	r.apply()
	r.signIn("bob")
	return ScratchDir(filepath.Join(r.project, "runtime"), "orc1")
}

func evidenceOf(t *testing.T, e factory.Event) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(e.Evidence), &m); err != nil {
		t.Fatalf("evidence %s: %v", e.Evidence, err)
	}
	return m
}

func TestScratchAC1AnOrchestratorSessionStartMakesItsScratchDirectoryNamesItInTheBoundaryAndTheContext(t *testing.T) {
	r := newRepo(t)
	scratch := r.orchestrator()
	text := context(t, r.run("SessionStart", "orc1", map[string]any{"source": "startup"}), "SessionStart")
	if info, err := os.Stat(scratch); err != nil || !info.IsDir() {
		t.Fatalf("AC1: the scratch directory %s is not there: %v", scratch, err)
	}
	if filepath.Dir(scratch) != filepath.Join(r.project, "runtime", SessionsDir) || !strings.Contains(filepath.Base(scratch), "orc1") {
		t.Fatalf("AC1: the scratch directory %s is not keyed by the session id under runtime/sessions", scratch)
	}
	if !strings.Contains(text, "scratch directory is "+scratch) {
		t.Fatalf("AC1: the context does not name the scratch path %s:\n%s", scratch, text)
	}
	store, err := replica.Open(filepath.Join(r.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	h := &handler{Env: r.env, in: Input{SessionID: "orc1"}, f: store}
	b, err := h.boundary()
	if err != nil {
		t.Fatal(err)
	}
	if b.Scratch != resolveExisting(scratch) {
		t.Fatalf("AC1: the boundary's scratch is %q, want %q", b.Scratch, scratch)
	}

	r.signIn("")
	text = context(t, r.run("SessionStart", "worker", map[string]any{"source": "startup"}), "SessionStart")
	if _, err := os.Stat(ScratchDir(filepath.Join(r.project, "runtime"), "worker")); !os.IsNotExist(err) {
		t.Fatalf("AC1: a session that is not the orchestrator got a scratch directory: %v", err)
	}
	if strings.Contains(text, "scratch directory is") {
		t.Fatalf("AC1: a worker's context names a scratch directory:\n%s", text)
	}
}

func TestScratchAC2AFileToolWriteUnderRuntimeOutsideTheScratchIsRefusedInEveryMode(t *testing.T) {
	for _, mode := range []string{"observe", "enforce"} {
		r := newRepo(t)
		scratch := r.orchestrator()
		r.setModes(mode, "")
		r.run("SessionStart", "orc1", map[string]any{"source": "startup"})
		runtime := filepath.Join(r.project, "runtime")
		for _, p := range []string{filepath.Join(runtime, "orchestrator", "handover.md"), filepath.Join(runtime, "context", "x.md"), filepath.Join(runtime, "harness", "settings.json")} {
			reason := deny(t, r.run("PreToolUse", "orc1", r.writeTool(p)))
			for _, want := range []string{"rule " + RuleOutsideScratch, p, scratch} {
				if !strings.Contains(reason, want) {
					t.Errorf("AC2 %s: the refusal of %s lacks %q: %s", mode, p, want, reason)
				}
			}
		}
		ev := r.events(factory.OpRefused)
		if len(ev) != 3 {
			t.Fatalf("AC2 %s: want three refused, got %+v", mode, ev)
		}
		for _, e := range ev {
			if m := evidenceOf(t, e); e.Subject != "orc1" || m["rule"] != RuleOutsideScratch || m["mode"] != "every" || m["scratch"] != scratch {
				t.Errorf("AC2 %s: refused %s: %s", mode, e.Subject, e.Evidence)
			}
		}
		if out := r.run("PreToolUse", "orc1", r.writeTool(filepath.Join(scratch, "attention.sh"))); len(out) != 0 {
			t.Fatalf("AC2 %s: a write in the scratch directory printed %s", mode, out)
		}
		if n := len(r.events(factory.OpRefused)) + len(r.events(factory.OpWouldRefuse)); n != 3 {
			t.Fatalf("AC2 %s: a write in the scratch directory was recorded as refused", mode)
		}
	}
}

func TestScratchAC3AReadUnderAnotherSessionsDirectoryIsRefusedByTheOutsideSessionRule(t *testing.T) {
	r := newRepo(t)
	scratch := r.orchestrator()
	r.setModes("observe", "")
	r.run("SessionStart", "orc1", map[string]any{"source": "startup"})
	runtime := filepath.Join(r.project, "runtime")
	write(t, filepath.Join(scratch, "notes.md"), "mine\n")
	theirs := filepath.Join(ScratchDir(runtime, "orc2"), "handover.md")
	story := filepath.Join(SessionDir(runtime, "sto_b", 1), SessionLogFile)
	write(t, theirs, "theirs\n")
	write(t, story, "a story's log\n")

	if out := r.run("PreToolUse", "orc1", readTool("Read", "file_path", filepath.Join(scratch, "notes.md"))); len(out) != 0 {
		t.Fatalf("AC3: a read of its own scratch printed %s", out)
	}
	if ev := r.events(factory.OpWouldRefuse); len(ev) != 0 {
		t.Fatalf("AC3: a read of its own scratch was recorded: %+v", ev)
	}
	for _, p := range []string{theirs, story} {
		if out := r.run("PreToolUse", "orc1", readTool("Read", "file_path", p)); len(out) != 0 {
			t.Fatalf("AC3: observe printed %s for %s", out, p)
		}
	}
	ev := r.events(factory.OpWouldRefuse)
	if len(ev) != 2 {
		t.Fatalf("AC3: want two would_refuse, got %+v", ev)
	}
	for i, e := range ev {
		m := evidenceOf(t, e)
		if e.Subject != "orc1" || m["rule"] != RuleOutsideSession || m["mode"] != "observe" || m["path"] != resolveExisting([]string{theirs, story}[i]) {
			t.Errorf("AC3: would_refuse %s: %s", e.Subject, e.Evidence)
		}
	}
	if n := len(r.events(factory.OpRefused)); n != 0 {
		t.Fatalf("AC3: observe refused %d reads", n)
	}

	r.setModes("enforce", "")
	reason := deny(t, r.run("PreToolUse", "orc1", readTool("Read", "file_path", theirs)))
	for _, want := range []string{"refused this read", "rule " + RuleOutsideSession, theirs, scratch} {
		if !strings.Contains(reason, want) {
			t.Errorf("AC3: the enforce refusal lacks %q: %s", want, reason)
		}
	}
}

func TestScratchAC4ACompactedSessionKeepsItsScratchDirectoryAndItsFiles(t *testing.T) {
	r := newRepo(t)
	scratch := r.orchestrator()
	r.run("SessionStart", "orc1", map[string]any{"source": "startup"})
	script := filepath.Join(scratch, "attention.sh")
	write(t, script, "#!/bin/sh\necho attention\n")
	old := time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC)
	if err := os.Chtimes(script, old, old); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(time.Hour)
	text := context(t, r.run("SessionStart", "orc1", map[string]any{"source": "compact"}), "SessionStart")
	if !strings.Contains(text, "scratch directory is "+scratch) {
		t.Fatalf("AC4: the compacted session's context does not name the same scratch:\n%s", text)
	}
	b, err := os.ReadFile(script)
	if err != nil || string(b) != "#!/bin/sh\necho attention\n" {
		t.Fatalf("AC4: the script changed across compaction: %q %v", b, err)
	}
	if info, err := os.Stat(script); err != nil || !info.ModTime().Equal(old) {
		t.Fatalf("AC4: the script was rewritten across compaction: %v %v", info, err)
	}
	entries, _ := os.ReadDir(scratch)
	if len(entries) != 1 {
		t.Fatalf("AC4: the scratch holds %d entries after compaction", len(entries))
	}
}

func TestScratchAC6AShellCallThatCreatesAFileUnderRuntimeOutsideTheScratchIsRecordedAgainstTheSession(t *testing.T) {
	r := newRepo(t)
	scratch := r.orchestrator()
	r.run("SessionStart", "orc1", map[string]any{"source": "startup"})
	runtime := filepath.Join(r.project, "runtime")
	write(t, filepath.Join(runtime, "orchestrator", "old.md"), "before\n")
	bash := map[string]any{"tool_name": "Bash", "tool_use_id": "t1", "tool_input": map[string]any{"command": "make files"}}
	r.run("PreToolUse", "orc1", bash)
	write(t, filepath.Join(runtime, "orchestrator", "new.md"), "after\n")
	write(t, filepath.Join(runtime, "handover.md"), "after\n")
	write(t, filepath.Join(scratch, "ok.md"), "mine\n")
	write(t, filepath.Join(runtime, "orchestrator", "old.md"), "changed\n")
	r.run("PostToolUse", "orc1", bash)

	var found []factory.Event
	for _, e := range r.events(factory.OpTripwire) {
		if evidenceOf(t, e)["rule"] == RuleOutsideScratch {
			found = append(found, e)
		}
	}
	if len(found) != 1 || found[0].Subject != "orc1" {
		t.Fatalf("AC6: want one tripwire against orc1, got %+v", found)
	}
	var x struct {
		Paths   []string `json:"paths"`
		Scratch string   `json:"scratch"`
	}
	if err := json.Unmarshal([]byte(found[0].Evidence), &x); err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(runtime, "handover.md"), filepath.Join(runtime, "orchestrator", "new.md")}
	slices.Sort(x.Paths)
	if !slices.Equal(x.Paths, want) || x.Scratch != scratch {
		t.Fatalf("AC6: paths %v (scratch %s), want %v", x.Paths, x.Scratch, want)
	}

	r.run("PreToolUse", "orc1", bash)
	write(t, filepath.Join(scratch, "more.md"), "mine\n")
	r.run("PostToolUse", "orc1", bash)
	n := 0
	for _, e := range r.events(factory.OpTripwire) {
		if evidenceOf(t, e)["rule"] == RuleOutsideScratch {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("AC6: a call that wrote only in the scratch was recorded (%d tripwires)", n)
	}
}

func TestScratchAC5ScratchEndedOnceTheSessionEndOrStaleRecordIsSeen(t *testing.T) {
	r := newRepo(t)
	scratch := r.orchestrator()
	runtime := filepath.Join(r.project, "runtime")
	r.run("SessionStart", "orc1", map[string]any{"source": "startup"})
	if ScratchEnded(runtime, filepath.Base(scratch), r.now) {
		t.Fatal("AC5: a live session's scratch is seen as ended")
	}
	if !ScratchEnded(runtime, filepath.Base(scratch), r.now.Add(gapAfter+time.Minute)) {
		t.Fatal("AC5: a stale session's scratch is not seen as ended")
	}
	r.run("SessionEnd", "orc1", map[string]any{"reason": "exit"})
	if !ScratchEnded(runtime, filepath.Base(scratch), r.now) {
		t.Fatal("AC5: a session whose SessionEnd ran is not seen as ended")
	}
	if ScratchEnded(runtime, "sto_a-1", r.now) {
		t.Fatal("AC5: a story session directory is read as a scratch")
	}
}
