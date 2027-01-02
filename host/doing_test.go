package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
)

func (w *trial) puts(event uint64, c *child) *child {
	w.t.Helper()
	if c.session != "" {
		must(w.t, os.MkdirAll(w.sessionDir(c.session), 0o755))
		must(w.t, c.hears(w.Factory, nil, nil))
		w.t.Cleanup(func() { c.log.Close() })
	}
	w.share.mu.Lock()
	defer w.share.mu.Unlock()
	w.share.hands = append(w.share.hands, &hand{f: w.Factory, action: engine.Action{Item: "sto_1"}, lease: cloud.Lease{Event: event}, phase: atProcess, child: c})
	w.t.Cleanup(func() { w.share.hands = nil })
	return c
}

func (w *trial) agentIs(program string) *child {
	w.t.Helper()
	return &child{session: newUUID(), agent: Agent{Program: program}, answer: answer{calls: map[string]string{}}}
}

func (c *child) prints(line string) { c.outs[0].lines.Write([]byte(line + "\n")) }

func TestEachProgramIsSeenAtWhatItDidLast(t *testing.T) {
	for program, acts := range map[string][]string{
		"claude": {"", "runs git status --short", "", "", "", `runs grep -n '^STORY=\|^AC=' scripts/check.sh | tail -8`, "", "", "reads RUN.md", "writes"},
		"grok": {"", "glob", "", "grep", "reads internal/testutil/main_test.go", "", "writes",
			"runs .satelle/runtime/commits/da925157d9a36bdc550aab79cc815edf1632ce13/scripts/rulings", "", "writes"},
		"agy": {"", "", "", "runs wc -l .satelle/runtime/sessions/SESSION/change/change.diff && git status && ls -la integration/", "",
			"reads internal/testutil/program.go", "", "", "reads .satelle/runtime/sessions/SESSION/change/change.diff", "", "writes", "writes", "writes", "writes", ""},
	} {
		w := newTrial(t)
		c := w.puts(1, w.agentIs(program))
		recorded := strings.Split(strings.TrimSpace(read(t, "testdata", "doing/"+program+".jsonl")), "\n")
		if len(recorded) != len(acts) {
			t.Fatalf("%d lines of %s are recorded, and not %d", len(recorded), program, len(acts))
		}
		old, last := time.Now().Add(-time.Hour), ""
		for i, line := range recorded {
			c.doing.At, c.doing.Heard = old, old
			c.prints(strings.ReplaceAll(line, `/factory/`, w.Root+"/"))
			if acts[i] != "" {
				last = acts[i]
			}
			d := w.doing(time.Now())[0]
			if d.What != last || c.doing.At.Equal(old) != (acts[i] == "") || c.doing.Heard.Equal(old) {
				t.Errorf("%s after %s\nis seen at %q, and not at %q: %+v", program, line, d.What, last, c.doing)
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
		a := answer{calls: map[string]string{}}
		if adapters[c.program].out([]byte(line), &a); a.did != c.want {
			t.Errorf("%s with %s is seen as %q, and not as %q", c.program, c.tool, a.did, c.want)
		}
	}
}

func TestAScriptIsSeenAtTheLastLineItEnded(t *testing.T) {
	w := newTrial(t)
	c := w.puts(1, &child{scratch: t.TempDir()})
	at := time.Now().Add(-time.Minute).Truncate(time.Second)
	for name, x := range map[string]struct{ out, want string }{
		"several lines":        {"one\ntwo\n", "two"},
		"a blank last line":    {"one\n \t\n\n", "one"},
		"an unfinished line":   {"one\ntwo", "one"},
		"nothing ended yet":    {"one", ""},
		"progress":             {"10%\r20%\r30%", "20%"},
		"colours and a title":  {"\x1b]0;title\x07\x1b[1;32mok\x1b[0m\tgo  test\n", "ok go test"},
		"nothing":              {"", ""},
		"more than is read":    {strings.Repeat("x", 2*printMost) + "\nlast\n", "last"},
		"one line of too much": {"one\n" + strings.Repeat("x", 2*printMost) + "\n", ""},
		"a long line":          {strings.Repeat("é", 150) + "\n", strings.Repeat("é", 100)},
		"a file of the work":   {w.workDir("sto_1") + "/host/a.go is wrong\n", "host/a.go is wrong"},
	} {
		out := filepath.Join(c.scratch, "out")
		write(t, out, x.out)
		must(t, os.Chtimes(out, at, at))
		d := w.doing(at.Add(4 * time.Second))
		if len(d) != 1 || d[0].What != x.want || d[0].Heard != 4000 || (d[0].Ago == 4000) != (x.want != "") {
			t.Errorf("%s: it is seen as %+v, and not at %q 4 seconds ago", name, d, x.want)
		}
	}
}

func TestTheRunsOfOneItemShareTheLength(t *testing.T) {
	w := newTrial(t)
	for i := range 3 {
		c := w.puts(uint64(i+1), &child{scratch: t.TempDir()})
		write(t, filepath.Join(c.scratch, "out"), strings.Repeat("x", 200)+"\n")
	}
	length := 0
	for _, d := range w.doing(time.Now()) {
		length += len(d.What)
	}
	if length != 99 {
		t.Errorf("three runs of one item say %d characters", length)
	}
}

func TestASecretInACommandOrAPrintedLineIsHiddenInWhatIsSeen(t *testing.T) {
	const secret = "s3cret-of-what-is-seen-4711"
	conceal(secret)
	w := newTrial(t)
	agent := w.puts(1, w.agentIs("claude"))
	agent.prints(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"` + strings.Repeat("a", 80) + ` ` + secret + `"}}]}}`)
	script := w.puts(2, &child{scratch: t.TempDir()})
	out := filepath.Join(script.scratch, "out")
	seen := func(want string) {
		t.Helper()
		all := w.doing(time.Now())
		if len(all) != 2 || all[1].What != want {
			t.Errorf("it is seen as %+v", all)
		}
		must(t, w.noteDoing())
		p, err := agent.recorded(w.Factory, &loans{})
		must(t, err)
		handed, err := json.Marshal(p)
		must(t, err)
		for where, text := range map[string]string{"the file for the screen": read(t, w.runtime(), doingFile), "the offer": offertest.Text(w.offer(t.Context())), "the record for the next program": string(handed)} {
			if !strings.Contains(text, "aaa") || strings.Contains(text, secret[:4]) {
				t.Errorf("%s holds the secret, or not what is done: %s", where, text)
			}
		}
	}
	write(t, out, "it is "+secret+"\n")
	seen("it is " + hidden)
	const given = "s3cret-of-the-server-2718"
	script.signIn = t.TempDir()
	write(t, filepath.Join(script.signIn, "call-1", ghToken), given)
	write(t, out, "it is now "+given+"\n")
	seen("it is now " + hidden)
	write(t, out, "done\nit is "+secret[:12])
	seen("done")
	w.share.hands = w.share.hands[:1]
	if all := w.doing(time.Now()); all[0].What != "runs "+strings.Repeat("a", 80)+" "+hidden {
		t.Errorf("alone it is seen as %+v", all)
	}
	w.share.hands = nil
	must(t, w.noteDoing())
	if exists(w.runtime(doingFile)) {
		t.Error("what was done is still said when nothing runs")
	}
}

func TestWhatRunsOnAnotherMachineIsSeenAndOnlyTheLastIsKept(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	long := strings.Repeat("y", 150)
	fl := s.fleet(2, "", map[string]string{"small.toml": strings.Replace(oneStep, `"small"`+"\npass", `"talk"`+"\npass", 1)}, map[string]string{
		"talk": "echo said first\nwhile [ ! -e $stage/next ]; do sleep 0.1; done\necho then " + long + "\nwhile [ ! -e $stage/open ]; do sleep 0.1; done\n"})
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	var mu sync.Mutex
	paths := map[string]bool{}
	asked := func(r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(data))
		if bytes.Contains(data, []byte("said first")) || bytes.Contains(data, []byte("then yyy")) {
			mu.Lock()
			defer mu.Unlock()
			paths[r.URL.Path] = true
		}
	}
	b.asked.Store(&asked)
	for i, id := range []string{"sto_1", "sto_2"} {
		a.raise(id)
		a.until(id+" is begun", a.started(id))
		if who := a.runs(id); who != fmt.Sprintf("host %d", i+1) {
			t.Fatalf("%s is with %s", id, who)
		}
	}
	view := a.liveView()
	sees := func(want string) {
		t.Helper()
		a.until("the other machine is seen at "+want, func() bool {
			l := a.lives(view)
			for _, v := range l.Views {
				for _, e := range v.Entries {
					if e.ID == "sto_2" && len(e.Runs) == 1 {
						return l.Does[e.Runs[0].Event].What == want
					}
				}
			}
			return false
		})
	}
	sees("said first")
	write(t, filepath.Join(fl.stage, "next"), "")
	sees(("then " + long)[:shownMost])
	kept := column(t, s.Owner, "SELECT offer::text FROM cloud.hosts WHERE host = 2")
	var o offer
	must(t, json.Unmarshal([]byte(kept[0]), &o))
	if len(kept) != 1 || len(o.Does) != 1 || len(o.Does[0].What) != shownMost || strings.Contains(kept[0], "said first") {
		t.Errorf("the server keeps %q", kept)
	}
	mu.Lock()
	if len(paths) != 1 || !paths[cloud.PrimePath] {
		t.Errorf("what is done goes to %v, and not only with the beat", paths)
	}
	mu.Unlock()
	for _, e := range a.events0() {
		if strings.Contains(e.Evidence, "said first") || strings.Contains(e.Evidence, "yyy") {
			t.Errorf("the ledger holds what is done: %+v", e)
		}
	}
	write(t, filepath.Join(fl.stage, "open"), "")
}
