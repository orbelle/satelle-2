package hook

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func readTool(tool, key, path string) map[string]any {
	return map[string]any{"tool_name": tool, "tool_input": map[string]any{key: path}}
}

func TestSessionDirAC2AReadUnderRuntimeOutsideTheSessionsOwnDirectoryIsRecordedAsWouldRefuseInObserve(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.setModes("observe", "")
	r.env.Launch = Launch{Item: "sto_a", Epoch: 2}
	runtime := filepath.Join(r.project, "runtime")
	own := SessionDir(runtime, "sto_a", 2)
	write(t, filepath.Join(own, SessionContextFile), "mine\n")
	write(t, filepath.Join(SessionDir(runtime, "sto_b", 1), SessionLogFile), "theirs\n")
	write(t, filepath.Join(SessionDir(runtime, "sto_a", 1), SessionLogFile), "earlier\n")
	write(t, filepath.Join(runtime, "drafts", "d.md"), "draft\n")

	for _, p := range []string{filepath.Join(own, SessionContextFile), filepath.Join(r.root, "README.md")} {
		if out := r.run("PreToolUse", "s1", readTool("Read", "file_path", p)); len(out) != 0 {
			t.Fatalf("AC2: a read of %s printed %s", p, out)
		}
	}
	if ev := r.events(factory.OpWouldRefuse); len(ev) != 0 {
		t.Fatalf("AC2: allowed reads were recorded: %+v", ev)
	}

	refused := []map[string]any{
		readTool("Read", "file_path", filepath.Join(SessionDir(runtime, "sto_b", 1), SessionLogFile)),
		readTool("Read", "file_path", filepath.Join(SessionDir(runtime, "sto_a", 1), SessionLogFile)),
		readTool("Grep", "path", filepath.Join(runtime, "drafts")),
		readTool("Glob", "path", filepath.Join(own, "..")),
	}
	for _, in := range refused {
		if out := r.run("PreToolUse", "s1", in); len(out) != 0 {
			t.Fatalf("AC2: observe printed %s for %v", out, in)
		}
	}
	ev := r.events(factory.OpWouldRefuse)
	if len(ev) != len(refused) {
		t.Fatalf("AC2: want %d would_refuse, got %+v", len(refused), ev)
	}
	for _, e := range ev {
		var got map[string]any
		if err := json.Unmarshal([]byte(e.Evidence), &got); err != nil {
			t.Fatal(err)
		}
		if e.Subject != "sto_a" || got["rule"] != RuleOutsideSession || got["mode"] != "observe" || got["policy"] != r.rev {
			t.Errorf("AC2: would_refuse %s: %s", e.Subject, e.Evidence)
		}
	}
	if n := len(r.events(factory.OpRefused)); n != 0 {
		t.Fatalf("AC2: observe refused %d reads", n)
	}
}

func TestSessionDirAC2EnforceRefusesAReadOutsideTheSessionDirectoryNamingTheRule(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.setModes("enforce", "")
	r.env.Launch = Launch{Item: "sto_a", Epoch: 1}
	runtime := filepath.Join(r.project, "runtime")
	other := filepath.Join(SessionDir(runtime, "sto_b", 3), SessionContextFile)
	write(t, other, "theirs\n")
	reason := deny(t, r.run("PreToolUse", "s1", readTool("Read", "file_path", other)))
	for _, want := range []string{"refused this read", "rule " + RuleOutsideSession, other, SessionDir(runtime, "sto_a", 1)} {
		if !strings.Contains(reason, want) {
			t.Errorf("AC2: the refusal lacks %q: %s", want, reason)
		}
	}
	if ev := r.events(factory.OpRefused); len(ev) != 1 || !strings.Contains(ev[0].Evidence, `"rule":"`+RuleOutsideSession+`"`) {
		t.Fatalf("AC2: refused: %+v", ev)
	}
}

func TestSessionDirAC2ASessionNotLaunchedForAStoryReadsTheRuntimeUnrefused(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.setModes("enforce", "")
	p := filepath.Join(SessionDir(filepath.Join(r.project, "runtime"), "sto_b", 1), SessionLogFile)
	write(t, p, "theirs\n")
	if out := r.run("PreToolUse", "s1", readTool("Read", "file_path", p)); len(out) != 0 {
		t.Fatalf("AC2: an unlaunched session's read printed %s", out)
	}
}

func TestSessionDirParseSessionNameRoundTrips(t *testing.T) {
	id, epoch, ok := ParseSessionName(SessionName("sto_01354dff", 12))
	if !ok || id != "sto_01354dff" || epoch != 12 {
		t.Fatalf("parsed %q %d %v", id, epoch, ok)
	}
	for _, bad := range []string{"sto", "sto-", "sto-0", "-3", "sto-x"} {
		if _, _, ok := ParseSessionName(bad); ok {
			t.Errorf("%q parsed as a session", bad)
		}
	}
}

func search(tool string, input map[string]any, cwd string) map[string]any {
	return map[string]any{"tool_name": tool, "tool_input": input, "cwd": cwd}
}

func TestSessionDirAC2ASearchReachingRuntimeOutsideTheSessionDirectoryIsRecordedAsWouldRefuse(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.setModes("observe", "")
	r.env.Launch = Launch{Item: "sto_a", Epoch: 2}
	runtime := filepath.Join(r.project, "runtime")
	own := SessionDir(runtime, "sto_a", 2)
	write(t, filepath.Join(own, SessionContextFile), "mine\n")
	write(t, filepath.Join(SessionDir(runtime, "sto_b", 1), SessionLogFile), "theirs\n")
	src := filepath.Join(r.root, "src")
	write(t, filepath.Join(src, "a.go"), "package a\n")

	allowed := []map[string]any{
		search("Grep", map[string]any{"pattern": "x"}, src),
		search("Grep", map[string]any{"pattern": "x", "path": "src"}, r.root),
		search("Glob", map[string]any{"pattern": "**/*.go"}, src),
		search("Glob", map[string]any{"pattern": "src/**/*.go"}, r.root),
		search("Glob", map[string]any{"pattern": own + "/*.md"}, src),
		search("Grep", map[string]any{"pattern": "x"}, own),
	}
	for _, in := range allowed {
		if out := r.run("PreToolUse", "s1", in); len(out) != 0 {
			t.Fatalf("AC2: %v printed %s", in, out)
		}
	}
	if ev := r.events(factory.OpWouldRefuse); len(ev) != 0 {
		t.Fatalf("AC2: allowed searches were recorded: %+v", ev)
	}

	refused := []map[string]any{
		search("Grep", map[string]any{"pattern": "x", "path": r.project}, src),
		search("Grep", map[string]any{"pattern": "x", "path": r.root, "glob": "*.log"}, src),
		search("Grep", map[string]any{"pattern": "x"}, r.root),
		search("Grep", map[string]any{"pattern": "x"}, filepath.Join(runtime, SessionsDir)),
		search("Glob", map[string]any{"pattern": runtime + "/**/session.log"}, src),
		search("Glob", map[string]any{"pattern": ".satelle/runtime/sessions/*/session.log"}, r.root),
		search("Glob", map[string]any{"pattern": "**/session.log"}, r.root),
		search("LS", map[string]any{}, runtime),
	}
	for _, in := range refused {
		if out := r.run("PreToolUse", "s1", in); len(out) != 0 {
			t.Fatalf("AC2: observe printed %s for %v", out, in)
		}
	}
	ev := r.events(factory.OpWouldRefuse)
	if len(ev) != len(refused) {
		t.Fatalf("AC2: want %d would_refuse, got %d: %+v", len(refused), len(ev), ev)
	}
	for _, e := range ev {
		if e.Subject != "sto_a" || !strings.Contains(e.Evidence, `"rule":"`+RuleOutsideSession+`"`) {
			t.Errorf("AC2: would_refuse %s: %s", e.Subject, e.Evidence)
		}
	}
}

func TestSessionDirAC2EnforceRefusesASearchRootedAboveRuntimeNamingTheRule(t *testing.T) {
	r := newRepo(t)
	r.apply()
	r.setModes("enforce", "")
	r.env.Launch = Launch{Item: "sto_a", Epoch: 1}
	reason := deny(t, r.run("PreToolUse", "s1", search("Grep", map[string]any{"pattern": "x", "path": r.project}, r.root)))
	for _, want := range []string{"refused this read", "rule " + RuleOutsideSession, ".satelle/runtime"} {
		if !strings.Contains(reason, want) {
			t.Errorf("AC2: the refusal lacks %q: %s", want, reason)
		}
	}
}
