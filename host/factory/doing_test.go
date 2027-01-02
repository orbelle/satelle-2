package factory_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestEachProgramIsSeenAtWhatItDidLast(t *testing.T) {
	for program, acts := range map[string][]string{
		"claude": {"", "runs git status --short", "", "", "", `runs grep -n '^STORY=\|^AC=' scripts/check.sh | tail -8`, "", "", "reads RUN.md", "writes"},
		"grok": {"", "glob", "", "grep", "reads internal/testutil/main_test.go", "", "writes",
			"runs .satelle/runtime/commits/da925157d9a36bdc550aab79cc815edf1632ce13/scripts/rulings", "", "writes"},
		"agy": {"", "", "", "runs wc -l .satelle/runtime/sessions/SESSION/change/change.diff && git status && ls -la integration/", "",
			"reads internal/testutil/program.go", "", "", "reads .satelle/runtime/sessions/SESSION/change/change.diff", "", "writes", "writes", "writes", "writes", ""},
	} {
		w := hosttest.NewTrial(t)
		c := w.Puts(1, w.AgentIs(program))
		recorded := strings.Split(strings.TrimSpace(hosttest.Read(t, "testdata", "doing/"+program+".jsonl")), "\n")
		if len(recorded) != len(acts) {
			t.Fatalf("%d lines of %s are recorded, and not %d", len(recorded), program, len(acts))
		}
		old, last := time.Now().Add(-time.Hour), ""
		for i, line := range recorded {
			c.Doing.At, c.Doing.Heard = old, old
			hosttest.Prints(c, strings.ReplaceAll(line, `/factory/`, w.Root+"/"))
			if acts[i] != "" {
				last = acts[i]
			}
			d := w.Doing(time.Now())[0]
			if d.What != last || c.Doing.At.Equal(old) != (acts[i] == "") || c.Doing.Heard.Equal(old) {
				t.Errorf("%s after %s\nis seen at %q, and not at %q: %+v", program, line, d.What, last, c.Doing)
			}
		}
	}
	for _, c := range []struct{ program, tool, input, want string }{
		{"claude", "Edit", `{"file_path":"host/a.go"}`, "edits host/a.go"},
		{"claude", "Write", `{"file_path":"host/a.go"}`, "edits host/a.go"},
		{"claude", "Glob", `{"pattern":"*.go"}`, "Glob"},
		{"grok", "search_replace", `{"file_path":"host/a.go"}`, "edits host/a.go"},
		{"grok", "write", `{"file_path":"host/a.go"}`, "edits host/a.go"},
		{"agy", "write_to_file", `{"TargetFile":"host/a.go"}`, "edits host/a.go"},
		{"agy", "replace_file_content", `{"TargetFile":"host/a.go"}`, "edits host/a.go"},
	} {
		line := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"` + c.tool + `","input":` + c.input + `}]}}`
		if c.program == "agy" {
			line = `{"event":"step_update","step_update":{"state":"ACTIVE","step_type":"tool","tool_name":"` + c.tool + `","tool_info":{"parameters":` + c.input + `}}}`
		}
		a := factory.Answer{Calls: map[string]string{}}
		if factory.Adapters[c.program].Out([]byte(line), &a); a.Did != c.want {
			t.Errorf("%s with %s is seen as %q, and not as %q", c.program, c.tool, a.Did, c.want)
		}
	}
}

func TestAScriptIsSeenAtTheLastLineItEnded(t *testing.T) {
	w := hosttest.NewTrial(t)
	c := w.Puts(1, &factory.Child{Scratch: t.TempDir()})
	at := time.Now().Add(-time.Minute).Truncate(time.Second)
	for name, x := range map[string]struct{ out, want string }{
		"several lines":        {"one\ntwo\n", "two"},
		"a blank last line":    {"one\n \t\n\n", "one"},
		"an unfinished line":   {"one\ntwo", "one"},
		"nothing ended yet":    {"one", ""},
		"progress":             {"10%\r20%\r30%", "20%"},
		"colours and a title":  {"\x1b]0;title\x07\x1b[1;32mok\x1b[0m\tgo  test\n", "ok go test"},
		"nothing":              {"", ""},
		"more than is read":    {strings.Repeat("x", 2*factory.PrintMost) + "\nlast\n", "last"},
		"one line of too much": {"one\n" + strings.Repeat("x", 2*factory.PrintMost) + "\n", ""},
		"a long line":          {strings.Repeat("é", 150) + "\n", strings.Repeat("é", 100)},
		"a file of the work":   {w.WorkDir("sto_1") + "/host/a.go is wrong\n", "host/a.go is wrong"},
	} {
		out := filepath.Join(c.Scratch, "out")
		hosttest.Write(t, out, x.out)
		hosttest.Must(t, os.Chtimes(out, at, at))
		d := w.Doing(at.Add(4 * time.Second))
		if len(d) != 1 || d[0].What != x.want || d[0].Heard != 4000 || (d[0].Ago == 4000) != (x.want != "") {
			t.Errorf("%s: it is seen as %+v, and not at %q 4 seconds ago", name, d, x.want)
		}
	}
}

func TestTheRunsOfOneItemShareTheLength(t *testing.T) {
	w := hosttest.NewTrial(t)
	for i := range 3 {
		c := w.Puts(uint64(i+1), &factory.Child{Scratch: t.TempDir()})
		hosttest.Write(t, filepath.Join(c.Scratch, "out"), strings.Repeat("x", 200)+"\n")
	}
	length := 0
	for _, d := range w.Doing(time.Now()) {
		length += len(d.What)
	}
	if length != 99 {
		t.Errorf("three runs of one item say %d characters", length)
	}
}
