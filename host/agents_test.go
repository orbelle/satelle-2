package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func TestEachProgramIsStartedWithThesePermissions(t *testing.T) {
	works := session{id: "ID", model: "MODEL", dir: "/work", prompt: "PROMPT", file: "/prompt.md", writes: []string{"src/**", "docs"}, commands: []string{"/s/build"}}
	reads := session{id: "ID", dir: "/checkout", facts: "/facts", prompt: "PROMPT", file: "/prompt.md"}
	writes := session{id: "ID", dir: "/work", prompt: "PROMPT", writes: []string{"src/**"}}
	for _, c := range []struct {
		program string
		session session
		want    []string
	}{
		{"claude", works, []string{"--print", "--session-id", "ID", "--model", "MODEL", "--output-format", "stream-json", "--verbose",
			"--permission-mode", "auto", "--permission-prompts", "none", "--setting-sources", "", "--strict-mcp-config", "--disable-slash-commands",
			"--json-schema", verdictSchema, "--tools", "Read,Glob,Grep,Edit,Write,Bash",
			"--allowedTools", "Edit(/src/**)", "Edit(/docs)", "Edit(/docs/**)", "Bash(/s/build)", "Bash(/s/build *)"}},
		{"claude", reads, []string{"--print", "--session-id", "ID", "--output-format", "stream-json", "--verbose",
			"--permission-mode", "dontAsk", "--permission-prompts", "none", "--setting-sources", "", "--strict-mcp-config", "--disable-slash-commands",
			"--json-schema", verdictSchema, "--tools", "Read,Glob,Grep", "--add-dir", "/facts"}},
		{"grok", works, []string{"--cwd", "/work", "--session-id", "ID", "--model", "MODEL", "--output-format", "streaming-messages-json",
			"--permission-mode", "auto", "--no-subagents", "--no-memory", "--no-plan", "--disable-web-search", "--verbatim",
			"--tools", "read_file,grep,list_dir,search_replace,write,run_terminal_cmd",
			"--allow", "Edit(./src/**)", "--allow", "Write(./src/**)", "--allow", "Edit(./docs)", "--allow", "Edit(./docs/**)",
			"--allow", "Write(./docs)", "--allow", "Write(./docs/**)", "--allow", "Bash(/s/build)", "--allow", "Bash(/s/build *)", "--prompt-file", "/prompt.md"}},
		{"grok", reads, []string{"--cwd", "/checkout", "--session-id", "ID", "--output-format", "streaming-messages-json",
			"--permission-mode", "dontAsk", "--no-subagents", "--no-memory", "--no-plan", "--disable-web-search", "--verbatim",
			"--tools", "read_file,grep,list_dir", "--allow", "Read(/facts/**)", "--prompt-file", "/prompt.md"}},
		{"agy", works, []string{"--input-format", "stream-json", "--output-format", "stream-json", "--json-schema", verdictSchema, "--model", "MODEL", "--mode", "auto",
			"--settings", `{"permissions":{"allow":["write_file(src/**)","write_file(docs)","write_file(docs/**)","command(/s/build)","command(/s/build *)"]}}`,
			"--disable-slash-commands", "--no-server"}},
		{"agy", writes, []string{"--input-format", "stream-json", "--output-format", "stream-json", "--json-schema", verdictSchema, "--mode", "accept-edits",
			"--settings", `{"permissions":{"allow":["write_file(src/**)"],"deny":["command(*)"]}}`, "--disable-slash-commands", "--no-server"}},
		{"agy", reads, []string{"--input-format", "stream-json", "--output-format", "stream-json", "--json-schema", verdictSchema, "--mode", "accept-edits",
			"--settings", `{"permissions":{"allow":[],"deny":["command(*)","write_file(*)"]}}`, "--disable-slash-commands", "--no-server", "--add-dir", "/facts"}},
	} {
		if got := adapters[c.program].args(c.session); !slices.Equal(got, c.want) {
			t.Errorf("%s is started with\n%q\nand not\n%q", c.program, got, c.want)
		}
	}
}

func TestEveryProgramThatAsksHangsOrSaysNothingCouldNotDoIt(t *testing.T) {
	w := newTrial(t)
	for _, c := range []struct{ program, how, want string }{
		{"claude", "", ""}, {"grok", "", ""}, {"agy", "", ""},
		{"claude", "carry-on", ""}, {"grok", "carry-on", ""}, {"agy", "carry-on", ""},
		{"claude", "ask", "claude refused what the agent asked to do: Bash curl example.com (the step needs it)"},
		{"grok", "ask", "grok refused what the agent asked to do: run_terminal_cmd curl example.com (the step needs it)"},
		{"agy", "ask", "agy refused what the agent asked to do: tool command(curl example.com) was denied: no one can be asked (the step needs it)"},
		{"claude", "fail", "a test fails; claude refused what the agent asked to do: Bash curl example.com"},
		{"claude", "hang", "claude was stopped: the limit of 3s for one session ran out"},
		{"grok", "hang", "grok was stopped: the limit of 3s for one session ran out"},
		{"agy", "hang", "agy was stopped: the limit of 3s for one session ran out"},
		{"claude", "silent", "claude ended with no verdict that can be read"},
		{"grok", "silent", "grok ended with no verdict that can be read"},
		{"agy", "silent", "agy ended with no verdict that can be read"},
	} {
		t.Run(c.program+" "+c.how, func(t *testing.T) {
			t.Parallel()
			s := session{id: newUUID(), dir: t.TempDir(), prompt: "behave " + c.how + "\n- item: x\n- step: s\n- files that may be written: **\n"}
			limit := 3 * time.Second
			if c.how != "hang" {
				limit = time.Minute
			}
			ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
			defer stop()
			r := w.ask(ctx, Agent{Program: c.program, Family: "f", Limit: engine.Duration(limit)}, s, nil)
			if c.want == "" {
				if r.Verdict != engine.Passed || r.Reason != "s is done" || r.Family != "f" || r.Session == "" {
					t.Fatalf("%+v", r)
				}
				return
			}
			verdict := engine.Cannot
			if c.how == "fail" {
				verdict = engine.Failed
			}
			if r.Verdict != verdict || r.Reason != c.want {
				t.Fatalf("%+v", r)
			}
			if ctx.Err() != nil {
				t.Fatal("the session was not ended")
			}
		})
	}
}

func TestTheReadersTakeWhatTheProgramsReallyPrint(t *testing.T) {
	read := func(program string, out ...string) answer {
		a := answer{calls: map[string]string{}}
		for _, line := range out {
			adapters[program].out([]byte(line), &a)
		}
		return a
	}
	a := read("claude", `{"type":"system","subtype":"init","session_id":"S"}`, `not json`,
		`{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"S","errors":["out of credit"]}`)
	if a.fault != "out of credit" || a.session != "S" || a.verdict != "" {
		t.Errorf("%+v", a)
	}
	if a := read("claude", `{"type":"result","is_error":false,"structured_output":{"verdict":"maybe","reason":"x"}}`); a.verdict != "" {
		t.Errorf("a verdict that is none was read: %+v", a)
	}
	if a := read("grok", `{"type":"error","message":"Not signed in"}`); a.fault != "Not signed in" {
		t.Errorf("%+v", a)
	}
	if a := read("grok", `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t","is_error":true,"content":"no such file"}]}}`); a.refused != "" {
		t.Errorf("a plain error counts as a refusal: %+v", a)
	}
	said := `{"type":"result","is_error":false,"result":"Compared with {\"verdict\":\"failed\",\"reason\":\"old\"}, func f() {} is right.\\n{\"verdict\":\"passed\",\"reason\":\"it has {braces}\"}"}`
	if a := read("grok", said); a.verdict != engine.Passed || a.reason != "it has {braces}" {
		t.Errorf("%+v", a)
	}
	if a := read("grok", `{"type":"result","is_error":true,"errors":["cancelled"],"result":"{\"verdict\":\"passed\",\"reason\":\"x\"}"}`); a.verdict != "" {
		t.Errorf("a session that ended in error has a verdict: %+v", a)
	}
	if a := read("grok", `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t","is_error":true,"content":[{"type":"content","content":{"type":"text","text":"Edit rejected: No one can approve this action in a non-interactive session, so it was not run. Do not retry it."}}]}]}}`); a.refused == "" {
		t.Error("the refusal that Grok really prints was not read")
	}
	for _, reply := range []string{
		`I was shown {\"verdict\":\"passed\",\"reason\":\"old\"} and I am not sure.`,
		`{\"verdict\":\"passed\",\"reason\":\"old\"} {`,
		`{\"answer\":{\"verdict\":\"passed\",\"reason\":\"old\"}}`,
	} {
		if a := read("grok", `{"type":"result","is_error":false,"result":"`+reply+`"}`); a.verdict != "" {
			t.Errorf("a verdict that is only quoted was taken from %s", reply)
		}
	}
	fenced, _ := json.Marshal(map[string]string{"type": "result", "result": "Done.\n```json\n{\"verdict\":\"failed\",\"reason\":\"x\"}\n```\n"})
	if a := read("grok", string(fenced)); a.verdict != engine.Failed {
		t.Errorf("a verdict in a code fence was not read: %+v", a)
	}
	if a := read("grok", `{"type":"error","message":{"code":429,"text":"no quota"}}`); a.fault != `{"code":429,"text":"no quota"}` {
		t.Errorf("an error that is an object was lost: %+v", a)
	}
	if a := read("agy", `{"event":"result","result":{"conversation_id":"C","status":"ERROR","error":"no quota"}}`); a.fault != "no quota" || a.session != "C" {
		t.Errorf("%+v", a)
	}
	if a := read("agy", `{"event":"start"}`, `{"event":"result","result":{"conversation_id":"C","error":null,"structured_output":{"verdict":"failed","reason":"x"}}}`); a.verdict != engine.Failed {
		t.Errorf("%+v", a)
	}
}

func TestAnAgentIsNotToldThatItRunsInsideAnother(t *testing.T) {
	env := withoutMarkers([]string{"CLAUDECODE=1", "HOME=/h", "GROK_SESSION_ID=x"})
	if !slices.Equal(env, []string{"HOME=/h"}) {
		t.Fatal(env)
	}
}

type started struct {
	*exec.Cmd
	file string
	done chan struct{}
}

func (s started) lives() bool {
	select {
	case <-s.done:
		return false
	case <-time.After(300 * time.Millisecond):
		return true
	}
}

func startGroup(t *testing.T) started {
	t.Helper()
	s := started{file: filepath.Join(t.TempDir(), "script-"+newUUID()), done: make(chan struct{})}
	s.Cmd = exec.Command("/bin/sh", "-c", register, s.file, "sleep", "60")
	s.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	must(t, s.Start())
	t.Cleanup(func() { syscall.Kill(-s.Process.Pid, syscall.SIGKILL) })
	for range 500 {
		if exists(s.file) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if g := groupIn(s.file); g.id != s.Process.Pid || g.began == "" {
		t.Fatalf("%+v is registered and not %d", g, s.Process.Pid)
	}
	go func() { s.Wait(); close(s.done) }()
	return s
}

func TestOnlyAGroupThatSatelleStartedIsEnded(t *testing.T) {
	own := startGroup(t)
	if left := end(own.file); left != 0 || own.lives() || exists(own.file) {
		t.Error("a group of Satelle's own is still alive")
	}
	for began, want := range map[string]bool{"Mon Jan  1 00:00:00 2001": false, "": true} {
		stranger := startGroup(t)
		must(t, writeFile(stranger.file, strconv.Itoa(stranger.Process.Pid)+"\n"+began+"\n"))
		if left := end(stranger.file); !stranger.lives() || (left != 0) != want {
			t.Errorf("a group that began at %q: %d is told to be left", began, left)
		}
	}
}

func TestNothingRunsBeforeItIsRegisteredAsAWhole(t *testing.T) {
	bin := t.TempDir()
	write(t, filepath.Join(bin, "ps"), "#!/bin/sh\nexit 1\n")
	must(t, os.Chmod(filepath.Join(bin, "ps"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	file := filepath.Join(bin, "script-x")
	err := exec.Command("/bin/sh", "-c", register, file, "touch", filepath.Join(bin, "ran")).Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 75 || exists(filepath.Join(bin, "ran")) || exists(file) {
		t.Errorf("%v, and it ran or is half registered", err)
	}
	_, err = (&Factory{Root: bin}).Caller(t.Context(), "answer")
	holds(t, err, "who asks for this cannot be told")
	write(t, filepath.Join(bin, "ps"), "#!/bin/sh\necho '1 0 1'\n")
	_, err = (&Factory{Root: bin}).Caller(t.Context(), "answer")
	holds(t, err, "ps does not list this process")
}

func TestAgyIsGivenItsPromptOnOneLineOfItsInput(t *testing.T) {
	prompt := "say \"hello\" <b>\nand go"
	line := agy.stdin(session{prompt: prompt})
	var m struct {
		Event   string
		Message struct{ Content string }
	}
	must(t, json.Unmarshal([]byte(line), &m))
	if m.Event != "user" || m.Message.Content != prompt || strings.Count(line, "\n") != 1 {
		t.Fatalf("%q", line)
	}
	if slices.Contains(agy.args(session{prompt: prompt}), prompt) {
		t.Fatal("the prompt is an argument, which every process can see")
	}
}

func TestTheLastWordsOfAProgramAreReadWithoutANewline(t *testing.T) {
	w := newTrial(t)
	bin := t.TempDir()
	write(t, filepath.Join(bin, "claude"), "#!/bin/sh\necho first >&2\nprintf 'please sign in' >&2\nexit 1\n")
	must(t, os.Chmod(filepath.Join(bin, "claude"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	r := w.ask(t.Context(), Agent{Program: "claude", Limit: engine.Duration(time.Minute)}, session{id: newUUID(), dir: bin}, nil)
	if r.Reason != "claude ended with exit status 1: please sign in" {
		t.Fatal(r.Reason)
	}
}

func TestAC4TrustAddsOneFolderAndLeavesTheOtherSettings(t *testing.T) {
	const dir = "/work/a & b"
	for _, c := range []struct{ name, before, after string }{
		{"no list", "{\n  \"n\": 1.50,\n  \"z\": {\"b\":1, \"a\":2}\n}\n", "{\n  \"KEY\": [\"DIR\"],\n  \"n\": 1.50,\n  \"z\": {\"b\":1, \"a\":2}\n}\n"},
		{"a list", "{\"KEY\": [\n    \"/x\"\n  ], \"n\": 12345678901234567890}", "{\"KEY\": [\n    \"/x\", \"DIR\"\n  ], \"n\": 12345678901234567890}"},
		{"an empty list", "{\"m\": true, \"KEY\": [ ]}", "{\"m\": true, \"KEY\": [\"DIR\"]}"},
		{"nothing", "{}\n", "{\n  \"KEY\": [\"DIR\"]\n}\n"},
		{"it is there", "{\"KEY\": [\"DIR\"]}", "{\"KEY\": [\"DIR\"]}"},
	} {
		home := t.TempDir()
		path := filepath.Join(home, agy.trust.file)
		name, _ := json.Marshal(dir)
		fill := strings.NewReplacer("KEY", agy.trust.key, `"DIR"`, string(name))
		write(t, path, fill.Replace(c.before))
		must(t, os.Chmod(path, 0o640))
		must(t, agy.trust.add(home, dir))
		data, err := os.ReadFile(path)
		must(t, err)
		if string(data) != fill.Replace(c.after) {
			t.Errorf("%s: it is now\n%s", c.name, data)
		}
		if is, err := agy.trust.holds(home, dir); !is || err != nil {
			t.Errorf("%s: the folder is trusted %v, %v", c.name, is, err)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o640 {
			t.Errorf("%s: the mode is %v, %v", c.name, info.Mode(), err)
		}
	}
	home := t.TempDir()
	must(t, agy.trust.add(home, dir))
	if is, err := agy.trust.holds(home, dir); !is || err != nil {
		t.Errorf("with no file it is trusted %v, %v", is, err)
	}
	path := filepath.Join(home, agy.trust.file)
	for _, text := range []string{"{ // a note\n}", "[]", "", "{\"" + agy.trust.key + "\": \"/x\"}"} {
		write(t, path, text)
		holds(t, agy.trust.add(home, dir), "it is left as it is")
		if data, _ := os.ReadFile(path); string(data) != text {
			t.Errorf("%q became %q", text, data)
		}
	}
	must(t, os.Remove(path))
	for _, root := range []string{home, filepath.Dir(home)} {
		var said []Step
		w := &newWorker{handedTo: handedTo{Machine: "nuc", Trust: true}, steps: steps{say: func(s Step) { said = append(said, s) }}, home: home, root: root}
		w.trusted("agy", agy.trust)
		if len(said) != 1 || !strings.Contains(said[0].Fault, "no program is told to trust that") || exists(path) {
			t.Errorf("for %s it does %+v", root, said)
		}
	}
}

func TestAC3AFaultOfAnAgentIsNamedWithWhatMendsIt(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "factory")
	path := filepath.Join(home, agy.trust.file)
	now := time.Now()
	a := Agent{Program: "agy", Model: "one"}
	failing := cloud.Agent{Program: "agy", Model: "one", State: cloud.Failing, Reason: "it stopped", Checked: now}
	expired := cloud.Agent{Program: "agy", Model: "one", State: cloud.AtLimit, Until: now.Add(-time.Minute), Checked: now.Add(-time.Hour)}
	const again = "satelle worker nuc"
	for _, c := range []struct {
		name, settings, root string
		kept                 cloud.Agent
		now                  bool
		fault, fix           string
	}{
		{"not in the list", "{}", root, failing, true, "agy does not trust the folder " + root + ": it stopped", again + " --trust"},
		{"settings that are not plain JSON", "{ // a note\n}", root, failing, true, "agy does not work: it stopped; " + path + " is not plain JSON", "ssh -t nuc 'cd " + root + " && agy'"},
		{"the home folder", "{}", home, failing, true, "the factory is the home folder", "move the factory to a folder of its own"},
		{"a folder that holds the home folder", "{}", filepath.Dir(home), failing, true, "the factory is the home folder", "move the factory to a folder of its own"},
		{"a limit that is over", "{}", root, expired, false, "it is not checked yet: it was at its limit until ", again},
	} {
		write(t, path, c.settings)
		var said []Step
		w := &newWorker{handedTo: handedTo{Machine: "nuc"}, steps: steps{say: func(s Step) { said = append(said, s) }}, home: home, root: c.root}
		w.judge("coder", a, c.kept, c.now)
		if len(said) != 1 || !strings.Contains(said[0].Fault, c.fault) || said[0].Fix != c.fix {
			t.Errorf("%s: it says %+v", c.name, said)
		}
	}
}
