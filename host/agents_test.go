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

	"github.com/orbelle/satelle/v2/engine"
)

func TestEachProgramIsStartedWithThesePermissions(t *testing.T) {
	works := session{id: "ID", model: "MODEL", dir: "/work", prompt: "PROMPT", file: "/session/prompt.md", writes: []string{"src/**", "docs"}, commands: []string{"/s/build"}}
	reads := session{id: "ID", dir: "/checkout", facts: "/facts", prompt: "PROMPT", file: "/session/prompt.md"}
	writes := session{id: "ID", dir: "/work", prompt: "PROMPT", file: "/session/prompt.md", writes: []string{"src/**"}}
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
			"--allow", "Write(./docs)", "--allow", "Write(./docs/**)", "--allow", "Bash(/s/build)", "--allow", "Bash(/s/build *)", "--prompt-file", "/session/prompt.md"}},
		{"grok", reads, []string{"--cwd", "/checkout", "--session-id", "ID", "--output-format", "streaming-messages-json",
			"--permission-mode", "dontAsk", "--no-subagents", "--no-memory", "--no-plan", "--disable-web-search", "--verbatim",
			"--tools", "read_file,grep,list_dir", "--allow", "Read(/facts/**)", "--prompt-file", "/session/prompt.md"}},
		{"agy", works, []string{"--input-format", "stream-json", "--output-format", "stream-json", "--json-schema", verdictSchema, "--model", "MODEL", "--mode", "auto",
			"--settings", `{"permissions":{"allow":["read_file(/session)","read_file(/work)","write_file(/work/src)","write_file(/work/docs)","command(/s/build)","command(/s/build *)"],"deny":["read_url(*)","execute_url(*)","mcp(*)"]}}`,
			"--disable-slash-commands", "--no-server"}},
		{"agy", writes, []string{"--input-format", "stream-json", "--output-format", "stream-json", "--json-schema", verdictSchema, "--mode", "accept-edits",
			"--settings", `{"permissions":{"allow":["read_file(/session)","read_file(/work)","write_file(/work/src)"],"deny":["read_url(*)","execute_url(*)","mcp(*)","command(*)"]}}`, "--disable-slash-commands", "--no-server"}},
		{"agy", reads, []string{"--input-format", "stream-json", "--output-format", "stream-json", "--json-schema", verdictSchema, "--mode", "accept-edits",
			"--settings", `{"permissions":{"allow":["read_file(/session)","read_file(/checkout)"],"deny":["read_url(*)","execute_url(*)","mcp(*)","command(*)","write_file(*)"]}}`, "--disable-slash-commands", "--no-server", "--add-dir", "/facts"}},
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

func TestAgyMayWriteInTheFolderThatAPatternBeginsWith(t *testing.T) {
	for pattern, want := range map[string]string{"**": "/work", "*.md": "/work", "a/b*/c": "/work/a", "a/b/**": "/work/a/b", "a/b.go": "/work/a/b.go"} {
		got := strings.Join(agy.args(session{dir: "/work", file: "/session/prompt.md", writes: []string{pattern}}), " ")
		if !strings.Contains(got, `"write_file(`+want+`)"`) {
			t.Errorf("%s does not give %s: %s", pattern, want, got)
		}
	}
}

const refusedBefore = "- refused in the session before this one: "

func TestASessionThatARefusalEndedIsStartedOnceMore(t *testing.T) {
	w := newTrial(t)
	refusals := map[string]string{"claude": "Bash curl example.com", "grok": "run_terminal_cmd curl example.com",
		"agy": `read_file; the last thing it asked for: read_file {"Path":"/etc/.hidden"}`}
	for program, refusal := range refusals {
		for _, c := range []struct {
			how, more string
			limit     time.Duration
			verdict   engine.Verdict
			reason    string
			starts    int
		}{
			{"stop-once", "", time.Minute, engine.Passed, "s is done", 2},
			{"stop", "", time.Minute, engine.Cannot, program + " refused what the agent asked to do: " + refusal, 2},
			{"stop", "pause 3\n", 4 * time.Second, engine.Cannot, program + " was stopped: the limit of 4s for one session ran out", 2},
			{"refuse-hang", "", 3 * time.Second, engine.Cannot, program + " was stopped: the limit of 3s for one session ran out", 1},
			{"ask", "", time.Minute, engine.Cannot, "the step needs it", 1},
			{"fail", "", time.Minute, engine.Failed, "a test fails", 1},
			{"silent", "", time.Minute, engine.Cannot, program + " ended with no verdict that can be read", 1},
		} {
			t.Run(program+" "+c.how+" "+c.limit.String(), func(t *testing.T) {
				t.Parallel()
				item := "again_" + newUUID()
				s := session{id: newUUID(), dir: t.TempDir(), prompt: "behave " + c.how + "\n" + c.more + "- item: " + item + "\n- step: s\n- files that may be written: **\n"}
				r := w.ask(t.Context(), Agent{Program: program, Limit: engine.Duration(c.limit)}, s, nil)
				if r.Verdict != c.verdict || !strings.Contains(r.Reason, c.reason) {
					t.Errorf("%+v", r)
				}
				if c.how == "refuse-hang" && !strings.Contains(r.Reason, program+" refused what the agent asked to do: ") {
					t.Errorf("the refusal is lost: %s", r.Reason)
				}
				if n := strings.Count(read(t, os.Getenv("STAGE"), "notes"), "session "+program+" "+item+" "); n != c.starts {
					t.Errorf("it was started %d times and not %d", n, c.starts)
				}
				told := read(t, w.sessionDir(s.id), "prompt.md")
				if c.starts == 1 {
					if strings.Contains(told, refusedBefore) {
						t.Errorf("a session that is not started again is told\n%s", told)
					}
					return
				}
				want := s.prompt + refusedBefore + refusal + "\n"
				if program == "grok" {
					want += verdictInWords
				}
				if told != want {
					t.Errorf("the second session was told\n%s\nand not\n%s", told, want)
				}
			})
		}
	}
}

func TestAReviewByAgyThatLooksForWhatIsNotThereEndsWithAVerdict(t *testing.T) {
	w := newTrial(t)
	w.edit("agents.toml", `program = "grok"`, `program = "agy"`)
	git(t, w.Root, "commit", "--quiet", "-am", "Review with another program")
	w.apply()
	w.story("sto_1", "child")
	must(t, w.Book.Revise("sto_1", w.revision("sto_1"), satelle))
	must(t, w.Book.Move("sto_1", "cancelled", "", "another does it", ann))
	due, err := w.Book.Due()
	must(t, err)
	if len(due) != 1 || due[0].Kind != engine.KindCold {
		t.Fatalf("%+v is due", due)
	}
	due[0].Session = newUUID()
	if r := w.runner(w.cold).Run(t.Context(), due[0]); r.Verdict != engine.Passed {
		t.Errorf("%+v", r)
	}
	log := read(t, w.sessionDir(due[0].Session), "output.log")
	checkout := filepath.Join(w.sessionDir(due[0].Session), "checkout")
	for asked, tool := range map[string]string{checkout + "/.git": "read_file", checkout + "/missing": "read_file", "example.com": "read_url"} {
		if n := strings.Count(log, `"name":"`+tool+`","parameters":{"Path":"`+asked+`"}`); n != 1 {
			t.Errorf("%s was asked for %d times:\n%s", asked, n, log)
		}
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
	step := func(state, tool, parameters string) string {
		return `{"event":"step_update","step_update":{"step_index":7,"state":"` + state + `","step_type":"tool","tool_name":"` + tool + `","tool_info":{"name":"` + tool + `","parameters":` + parameters + `}}}`
	}
	denied := `{"event":"result","result":{"conversation_id":"C","status":"SUCCESS","response":"","denied_actions":[{"action":"read_file","display_name":"ReadFile"}]}}`
	for _, state := range []string{"ERROR", "DONE"} {
		if a := read("agy", step("ERROR", "run_command", `{"CommandLine":"ls"}`), step(state, "read_file", `{"Path":"/x/.git"}`), denied); a.refused != `read_file; the last thing it asked for: read_file {"Path":"/x/.git"}` {
			t.Errorf("%+v", a)
		}
	}
	if a := read("agy", denied); a.refused != "read_file" || a.verdict != "" {
		t.Errorf("%+v", a)
	}
	t.Setenv("TRIAL_TOKEN", "s3cret-value-1234")
	long := read("agy", step("DONE", "write_file", `{"Text":"`+strings.Repeat("é", 270)+`s3cret-value-1234`+strings.Repeat("é", 300)+`"}`), denied)
	if strings.Contains(long.refused, "s3cret") || strings.Count(long.refused, "é") >= 300 || !strings.HasSuffix(long.refused, "é") {
		t.Errorf("%q", long.refused)
	}
	if a := read("agy", strings.Replace(denied, `"response"`, `"structured_output":{"verdict":"passed","reason":"x"},"response"`, 1)); a.refused != "" || a.verdict != engine.Passed {
		t.Errorf("a session that gave a verdict was refused something: %+v", a)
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
