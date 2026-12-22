package host

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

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
			began := time.Now()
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
			if time.Since(began) > 20*time.Second {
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

func TestOnlyAGroupThatSatelleStartedIsEnded(t *testing.T) {
	dir := t.TempDir()
	start := func(began func(string) string) (alive bool) {
		file := filepath.Join(dir, "script-"+newUUID())
		cmd := exec.Command("/bin/sh", "-c", register, file, "sleep", "60")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		must(t, cmd.Start())
		defer syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		var g group
		for range 200 {
			if g = groupIn(file); g.began != "" {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if g.id != cmd.Process.Pid {
			t.Fatalf("group %d is registered and not %d", g.id, cmd.Process.Pid)
		}
		must(t, os.WriteFile(file, []byte(strconv.Itoa(g.id)+"\n"+began(g.began)+"\n"), 0o644))
		ended := make(chan struct{})
		go func() { cmd.Wait(); close(ended) }()
		end(file)
		if exists(file) {
			t.Error("the group is still registered")
		}
		select {
		case <-ended:
			return false
		case <-time.After(300 * time.Millisecond):
			return true
		}
	}
	if start(func(s string) string { return s }) {
		t.Error("a group of Satelle's own is still alive")
	}
	if !start(func(s string) string { return strings.Replace(s, s[len(s)-4:], "2001", 1) }) {
		t.Error("a stranger with the same number was killed")
	}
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
