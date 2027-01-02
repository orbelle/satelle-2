package work_test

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
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func prints(c *factory.Child, line string) { c.Outs[0].Lines.Write([]byte(line + "\n")) }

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
			prints(c, strings.ReplaceAll(line, `/factory/`, w.Root+"/"))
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

func TestASecretInACommandOrAPrintedLineIsHiddenInWhatIsSeen(t *testing.T) {
	const secret = "s3cret-of-what-is-seen-4711"
	factory.Conceal(secret)
	w := hosttest.NewTrial(t)
	agent := w.Puts(1, w.AgentIs("claude"))
	prints(agent, `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"`+strings.Repeat("a", 80)+` `+secret+`"}}]}}`)
	script := w.Puts(2, &factory.Child{Scratch: t.TempDir()})
	out := filepath.Join(script.Scratch, "out")
	seen := func(want string) {
		t.Helper()
		all := w.Doing(time.Now())
		if len(all) != 2 || all[1].What != want {
			t.Errorf("it is seen as %+v", all)
		}
		hosttest.Must(t, w.NoteDoing())
		p, err := agent.Recorded(w.Base(), &factory.Loans{})
		hosttest.Must(t, err)
		handed, err := json.Marshal(p)
		hosttest.Must(t, err)
		for where, text := range map[string]string{"the file for the screen": hosttest.Read(t, w.Runtime(), work.DoingFile), "the offer": offertest.Text(w.Offer(t.Context())), "the record for the next program": string(handed)} {
			if !strings.Contains(text, "aaa") || strings.Contains(text, secret[:4]) {
				t.Errorf("%s holds the secret, or not what is done: %s", where, text)
			}
		}
	}
	hosttest.Write(t, out, "it is "+secret+"\n")
	seen("it is " + factory.Hidden)
	const given = "s3cret-of-the-server-2718"
	script.SignIn = t.TempDir()
	hosttest.Write(t, filepath.Join(script.SignIn, "call-1", factory.GhToken), given)
	hosttest.Write(t, out, "it is now "+given+"\n")
	seen("it is now " + factory.Hidden)
	hosttest.Write(t, out, "done\nit is "+secret[:12])
	seen("done")
	w.Share.Hands = w.Share.Hands[:1]
	if all := w.Doing(time.Now()); all[0].What != "runs "+strings.Repeat("a", 80)+" "+factory.Hidden {
		t.Errorf("alone it is seen as %+v", all)
	}
	w.Share.Hands = nil
	hosttest.Must(t, w.NoteDoing())
	if factory.Exists(w.Runtime(work.DoingFile)) {
		t.Error("what was done is still said when nothing runs")
	}
}

func TestWhatRunsOnAnotherMachineIsSeenAndOnlyTheLastIsKept(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	long := strings.Repeat("y", 150)
	fl := s.Fleet(2, "", map[string]string{"small.toml": strings.Replace(hosttest.OneStep, `"small"`+"\npass", `"talk"`+"\npass", 1)}, map[string]string{
		"talk": "echo said first\nwhile [ ! -e $stage/next ]; do sleep 0.1; done\necho then " + long + "\nwhile [ ! -e $stage/open ]; do sleep 0.1; done\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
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
	b.Asked.Store(&asked)
	for i, id := range []string{"sto_1", "sto_2"} {
		a.RaiseAt(id)
		a.Until(id+" is begun", a.Started(id))
		if who := a.Runs(id); who != fmt.Sprintf("host %d", i+1) {
			t.Fatalf("%s is with %s", id, who)
		}
	}
	view := a.LiveView()
	sees := func(want string) {
		t.Helper()
		a.Until("the other machine is seen at "+want, func() bool {
			l := a.Lives(view)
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
	hosttest.Write(t, filepath.Join(fl.Folder, "next"), "")
	sees(("then " + long)[:factory.ShownMost])
	kept := hosttest.Column(t, s.Owner, "SELECT offer::text FROM cloud.hosts WHERE host = 2")
	var o factory.Offer
	hosttest.Must(t, json.Unmarshal([]byte(kept[0]), &o))
	if len(kept) != 1 || len(o.Does) != 1 || len(o.Does[0].What) != factory.ShownMost || strings.Contains(kept[0], "said first") {
		t.Errorf("the server keeps %q", kept)
	}
	mu.Lock()
	if len(paths) != 1 || !paths[cloud.PrimePath] {
		t.Errorf("what is done goes to %v, and not only with the beat", paths)
	}
	mu.Unlock()
	for _, e := range a.Events0() {
		if strings.Contains(e.Evidence, "said first") || strings.Contains(e.Evidence, "yyy") {
			t.Errorf("the ledger holds what is done: %+v", e)
		}
	}
	hosttest.Write(t, filepath.Join(fl.Folder, "open"), "")
}
