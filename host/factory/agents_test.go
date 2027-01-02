package factory_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestEachProgramIsStartedWithThesePermissions(t *testing.T) {
	works := factory.AgentSession{ID: "ID", Model: "MODEL", Effort: "LEVEL", Dir: "/work", Git: "/owner/.git", Prompt: "PROMPT", File: "/session/prompt.md", Writes: []string{"src/**", "docs"}, Commands: []string{"/commit/scripts/ci/build"}, Applied: "/commit"}
	reads := factory.AgentSession{ID: "ID", Dir: "/checkout", Reader: true, Facts: "/facts", Repositories: "/repositories", Attached: "/came/with", Prompt: "PROMPT", File: "/session/prompt.md"}
	writes := factory.AgentSession{ID: "ID", Dir: "/work", Prompt: "PROMPT", File: "/session/prompt.md", Writes: []string{"src/**"}}
	judges := reads
	judges.Reads = []string{"/opt/satelle story show ", "/opt/satelle log "}
	judges.Notes = []string{"/opt/satelle finding new found ", "/opt/satelle finding new unchecked "}
	readsApart, judgesApart := reads, judges
	for _, s := range []*factory.AgentSession{&readsApart, &judgesApart} {
		s.Dir, s.Checkout = "/session/start", "/checkout"
	}
	closed := factory.AgentSession{ID: "ID", Dir: "/empty", Prompt: "PROMPT", File: "/session/prompt.md", NoTools: true}
	asks := works
	asks.Asks = "/opt/satelle may-change press release print"
	gives, both := works, asks
	gives.Gives = "/opt/satelle give-notes claude /factory sto_1 ID 7"
	both.Gives = gives.Gives
	const givesHook = `"PostToolBatch":[{"hooks":[{"type":"command","command":"/opt/satelle give-notes claude /factory sto_1 ID 7 || exit 1","timeout":30}]}]`
	finding := func(allowed, denied, folders string) string {
		program, err := os.Executable()
		hosttest.Must(t, err)
		find := "PATH= " + program + " find " + folders + " --"
		allow, deny := strings.Split(allowed, " "), strings.Split(denied, " ")
		both := func(rules []string, expression string) []string {
			return append(rules, "command(regex:(?s)"+expression+")", "unsandboxed(regex:(?s)"+expression+")")
		}
		allow = both(allow, regexp.QuoteMeta(find)+" .*")
		for _, expression := range []string{`\S+`, factory.AgyOther(find+" ") + ".*", `(?:[^']|'[^']*')*[^\w\x20./:=@%+,~'-].*`, `(?:[^']|'[^']*')*'[^']*`} {
			deny = both(deny, expression)
		}
		settings, err := json.Marshal(map[string]any{"permissions": map[string][]string{"allow": allow, "deny": deny}, "toolPermission": "request-review"})
		hosttest.Must(t, err)
		return string(settings)
	}
	for _, c := range []struct {
		program string
		session factory.AgentSession
		want    []string
	}{
		{"claude", works, []string{"--print", "--session-id", "ID", "--model", "MODEL", "--effort", "LEVEL", "--output-format", "stream-json", "--verbose",
			"--permission-mode", "auto", "--permission-prompts", "none", "--setting-sources", "", "--strict-mcp-config", "--disable-slash-commands",
			"--json-schema", factory.VerdictSchema, "--tools", "Read,Glob,Grep,Edit,Write,Bash",
			"--allowedTools", "Edit(/src/**)", "Edit(/docs)", "Edit(/docs/**)", "Bash(step-build)", "Bash(step-build *)"}},
		{"claude", reads, []string{"--print", "--session-id", "ID", "--output-format", "stream-json", "--verbose",
			"--permission-mode", "dontAsk", "--permission-prompts", "none", "--setting-sources", "", "--strict-mcp-config", "--disable-slash-commands",
			"--json-schema", factory.VerdictSchema, "--tools", "Read,Glob,Grep", "--add-dir", "/facts", "--add-dir", "/repositories", "--add-dir", "/came/with", "--add-dir", "/session"}},
		{"claude", closed, []string{"--print", "--session-id", "ID", "--output-format", "stream-json", "--verbose",
			"--permission-mode", "dontAsk", "--permission-prompts", "none", "--setting-sources", "", "--strict-mcp-config", "--disable-slash-commands",
			"--json-schema", factory.VerdictSchema, "--tools", "", "--disallowedTools", "mcp__*"}},
		{"claude", judges, []string{"--print", "--session-id", "ID", "--output-format", "stream-json", "--verbose",
			"--permission-mode", "dontAsk", "--permission-prompts", "none", "--setting-sources", "", "--strict-mcp-config", "--disable-slash-commands",
			"--json-schema", factory.VerdictSchema, "--tools", "Read,Glob,Grep,Bash", "--add-dir", "/facts", "--add-dir", "/repositories", "--add-dir", "/came/with", "--add-dir", "/session",
			"--settings", `{"hooks":{"PreToolUse":[{"hooks":[{"command":"/opt/satelle may-run /opt/satelle || exit 2","onFailure":"block","type":"command"}],"matcher":"Bash"}]}}`,
			"--allowedTools", "Bash(/opt/satelle story show *)", "Bash(/opt/satelle log *)", "Bash(/opt/satelle finding new found *)", "Bash(/opt/satelle finding new unchecked *)"}},
		{"claude", asks, []string{"--print", "--session-id", "ID", "--model", "MODEL", "--effort", "LEVEL", "--output-format", "stream-json", "--verbose",
			"--permission-mode", "auto", "--permission-prompts", "none", "--setting-sources", "", "--strict-mcp-config", "--disable-slash-commands",
			"--json-schema", factory.VerdictSchema, "--tools", "Read,Glob,Grep,Edit,Write,Bash",
			"--settings", `{"hooks":{"PreToolUse":[{"matcher":"Bash|Monitor","hooks":[{"type":"command","command":"/opt/satelle may-change press release print || exit 1","timeout":30}]}]}}`,
			"--allowedTools", "Edit(/src/**)", "Edit(/docs)", "Edit(/docs/**)", "Bash(step-build)", "Bash(step-build *)"}},
		{"claude", gives, []string{"--print", "--session-id", "ID", "--model", "MODEL", "--effort", "LEVEL", "--output-format", "stream-json", "--verbose",
			"--permission-mode", "auto", "--permission-prompts", "none", "--setting-sources", "", "--strict-mcp-config", "--disable-slash-commands",
			"--json-schema", factory.VerdictSchema, "--tools", "Read,Glob,Grep,Edit,Write,Bash", "--settings", `{"hooks":{` + givesHook + `}}`,
			"--allowedTools", "Edit(/src/**)", "Edit(/docs)", "Edit(/docs/**)", "Bash(step-build)", "Bash(step-build *)"}},
		{"claude", both, []string{"--print", "--session-id", "ID", "--model", "MODEL", "--effort", "LEVEL", "--output-format", "stream-json", "--verbose",
			"--permission-mode", "auto", "--permission-prompts", "none", "--setting-sources", "", "--strict-mcp-config", "--disable-slash-commands",
			"--json-schema", factory.VerdictSchema, "--tools", "Read,Glob,Grep,Edit,Write,Bash",
			"--settings", `{"hooks":{"PreToolUse":[{"matcher":"Bash|Monitor","hooks":[{"type":"command","command":"/opt/satelle may-change press release print || exit 1","timeout":30}]}],` + givesHook + `}}`,
			"--allowedTools", "Edit(/src/**)", "Edit(/docs)", "Edit(/docs/**)", "Bash(step-build)", "Bash(step-build *)"}},
		{"grok", works, []string{"--cwd", "/work", "--session-id", "ID", "--model", "MODEL", "--reasoning-effort", "LEVEL", "--output-format", "streaming-messages-json",
			"--permission-mode", "auto", "--no-subagents", "--no-memory", "--no-plan", "--disable-web-search", "--verbatim",
			"--tools", "read_file,grep,list_dir,search_replace,write,run_terminal_cmd", "--deny", "MCPTool",
			"--allow", "Edit(./src/**)", "--allow", "Write(./src/**)", "--allow", "Edit(./docs)", "--allow", "Edit(./docs/**)",
			"--allow", "Write(./docs)", "--allow", "Write(./docs/**)", "--allow", "Bash(step-build)", "--allow", "Bash(step-build *)", "--prompt-file", "/session/prompt.md"}},
		{"grok", readsApart, []string{"--cwd", "/session/start", "--session-id", "ID", "--output-format", "streaming-messages-json",
			"--permission-mode", "dontAsk", "--no-subagents", "--no-memory", "--no-plan", "--disable-web-search", "--verbatim",
			"--tools", "run_terminal_cmd", "--deny", "MCPTool", "--prompt-file", "/session/prompt.md"}},
		{"grok", judgesApart, []string{"--cwd", "/session/start", "--session-id", "ID", "--output-format", "streaming-messages-json",
			"--permission-mode", "dontAsk", "--no-subagents", "--no-memory", "--no-plan", "--disable-web-search", "--verbatim",
			"--tools", "run_terminal_cmd", "--deny", "MCPTool", "--prompt-file", "/session/prompt.md"}},
		{"agy", works, []string{"--input-format", "stream-json", "--output-format", "stream-json", "--json-schema", factory.VerdictSchema, "--model", "MODEL", "--effort", "LEVEL", "--mode", "auto",
			"--settings", `{"permissions":{"allow":["read_file(/session)","read_file(/work)","read_file(/owner/.git)","read_file(/commit)","write_file(/work/src)","write_file(/work/docs)","command(step-build)","command(step-build *)"],"deny":["read_url(*)","execute_url(*)","mcp(*)"]}}`,
			"--disable-slash-commands", "--no-server", "--log-file", "/session/agy.log"}},
		{"agy", writes, []string{"--input-format", "stream-json", "--output-format", "stream-json", "--json-schema", factory.VerdictSchema, "--mode", "accept-edits",
			"--settings", finding("read_file(/session) read_file(/work) write_file(/work/src)", "read_url(*) execute_url(*) mcp(*)", "/session /work"), "--disable-slash-commands", "--no-server", "--log-file", "/session/agy.log"}},
		{"agy", readsApart, []string{"--input-format", "stream-json", "--output-format", "stream-json", "--json-schema", factory.VerdictSchema, "--mode", "accept-edits",
			"--settings", finding("read_file(/session) read_file(/checkout) read_file(/facts) read_file(/repositories) read_file(/came/with)", "read_url(*) execute_url(*) mcp(*) write_file(*)", "/session /checkout /facts /repositories /came/with"), "--disable-slash-commands", "--no-server", "--log-file", "/session/agy.log"}},
		{"agy", judgesApart, []string{"--input-format", "stream-json", "--output-format", "stream-json", "--json-schema", factory.VerdictSchema, "--mode", "accept-edits",
			"--settings", `{"permissions":{"allow":["read_file(/session)","read_file(/checkout)","read_file(/facts)","read_file(/repositories)","read_file(/came/with)"],"deny":["read_url(*)","execute_url(*)","mcp(*)","write_file(*)"]},"toolPermission":"request-review"}`, "--disable-slash-commands", "--no-server", "--log-file", "/session/agy.log"}},
	} {
		got := factory.Adapters[c.program].Args(c.session)
		if len(c.session.Reads) != 0 || c.session.Reader && c.program == "grok" {
			got = withoutShellRules(t, c.program, got)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s is started with\n%q\nand not\n%q", c.program, got, c.want)
		}
	}
}

func TestAnAgentCallsTheScriptsOfItsStepByTheirShortNames(t *testing.T) {
	const tells = "#!/bin/sh\nprintf '%s ' \"$(cat \"${0%/*}/beside\")\" \"${0##*/}\"\nfor given; do printf '[%s]' \"$given\"; done\necho\n"
	for program := range factory.Adapters {
		t.Run(program, func(t *testing.T) {
			w, out := hosttest.NewSmall(t), t.TempDir()
			w.Put(hosttest.AgentWork(factory.AgentsFile, strings.Replace(hosttest.Coder, `"claude"`, `"`+program+`"`, 1),
				"workflows/small.toml", strings.Replace(hosttest.Works, "skill = \"do\"", "skill = \"do\"\ncommands = [\"test\", \"notes\"]", 1),
				"scripts/test", tells, "scripts/notes", tells, "scripts/other", tells, "scripts/beside", "first"))
			w.Story("sto_1", "child")
			w.Recorded("sto_1")
			begun := w.Begin("sto_1", w.Me())
			begun.Family = "one"
			w.Put(map[string]string{"scripts/test": "#!/bin/sh\necho later\n", "scripts/beside": "later"})
			login := ""
			if program == "grok" {
				login = "[ \"$GROK_LOGIN_ENV\" = false ] || PATH=/usr/local/bin:/usr/bin:/bin\n"
			}
			hosttest.StandIns(t, map[string]string{program: login + "cd '" + out + "'\nsed -n 's/^- commands that may be run: //p' '" + w.Runtime("sessions") + "'/$SATELLE_SESSION/prompt.md > named\n" +
				"for name in $(tr -d , < named); do\n\tbash -c \"$name\"\n\tbash -c \"$name one 'two words'\"\ndone > ran 2>&1\n" +
				"bash -c step-other > /dev/null 2>&1\necho $? > unlisted\n" + hosttest.SaysPassed[program]})
			if r := w.Runner(w.Perform).Run(t.Context(), begun); r.Verdict != engine.Passed {
				t.Fatalf("%+v", r)
			}
			for file, want := range map[string]string{
				"named":    "step-test, step-notes\n",
				"ran":      "first test \nfirst test [one][two words]\nfirst notes \nfirst notes [one][two words]\n",
				"unlisted": "127\n",
			} {
				if got := hosttest.Read(t, out, file); got != want {
					t.Errorf("%s: %q and not %q", file, got, want)
				}
			}
		})
	}
}

func withoutShellRules(t *testing.T, program string, args []string) (rest []string) {
	t.Helper()
	for at := 0; at < len(args); at++ {
		switch {
		case program == "grok" && (args[at] == "--allow" || args[at] == "--deny") && strings.HasPrefix(args[at+1], "Bash("):
			at++
		case program == "agy" && at > 0 && args[at-1] == "--settings":
			var settings map[string]any
			hosttest.Must(t, json.Unmarshal([]byte(args[at]), &settings))
			for name, rules := range settings["permissions"].(map[string]any) {
				settings["permissions"].(map[string]any)[name] = slices.DeleteFunc(rules.([]any), func(rule any) bool {
					return strings.HasPrefix(rule.(string), "command(regex:") || strings.HasPrefix(rule.(string), "unsandboxed(regex:")
				})
			}
			data, err := json.Marshal(settings)
			hosttest.Must(t, err)
			rest = append(rest, string(data))
		default:
			rest = append(rest, args[at])
		}
	}
	return rest
}

func TestEveryProgramThatAsksHangsOrSaysNothingCouldNotDoIt(t *testing.T) {
	w := hosttest.NewTrial(t)
	for _, c := range []struct{ program, how, want string }{
		{"claude", "", ""}, {"grok", "", ""}, {"agy", "", ""},
		{"claude", "carry-on", ""}, {"grok", "carry-on", ""}, {"agy", "carry-on", ""},
		{"claude", "ask", "claude refused what the agent asked to do: Bash curl example.com (the step needs it)"},
		{"grok", "ask", "grok refused what the agent asked to do: run_terminal_cmd curl example.com (the step needs it)"},
		{"agy", "ask", "agy refused what the agent asked to do: command curl example.com (the step needs it)"},
		{"claude", "fail", "a test fails; claude refused what the agent asked to do: Bash curl example.com"},
		{"claude", "hang", "claude was stopped: the limit of LIMIT for one session ran out"},
		{"grok", "hang", "grok was stopped: the limit of LIMIT for one session ran out"},
		{"agy", "hang", "agy refused what the agent asked to do: read_url example.com (agy was stopped: the limit of LIMIT for one session ran out)"},
		{"claude", "silent", "claude ended with no verdict that can be read"},
		{"grok", "silent", "grok ended with no verdict that can be read"},
		{"agy", "silent", "agy refused what the agent asked to do: read_url example.com (agy ended with no verdict that can be read)"},
	} {
		t.Run(c.program+" "+c.how, func(t *testing.T) {
			testutil.Beside(t)
			asked := factory.AgentSession{Prompt: "behave " + c.how + "\n- item: x\n- step: s\n- files that may be written: **\n"}
			limit := 3 * time.Second
			if c.how != "hang" {
				limit = time.Minute
			}
			ctx, stop := context.WithTimeout(t.Context(), testutil.Patience)
			defer stop()
			ask := func() engine.Report {
				s := asked
				s.ID, s.Dir = factory.NewUUID(), t.TempDir()
				return w.AskAgent(ctx, factory.Agent{Program: c.program, Family: "f", Limit: engine.Duration(limit)}, s, nil)
			}
			r := ask()
			for c.program == "agy" && c.how == "hang" && limit < 48*time.Second && r.Reason == fmt.Sprintf("agy was stopped: the limit of %s for one session ran out", limit) {
				limit *= 2
				r = ask()
			}
			if c.want == "" {
				if r.Verdict != engine.Passed || r.Reason != "s is done" || r.Family != "f" || r.Session == "" || r.Unread {
					t.Fatalf("%+v", r)
				}
				return
			}
			verdict := engine.Cannot
			if c.how == "fail" {
				verdict = engine.Failed
			}
			if r.Verdict != verdict || r.Reason != strings.Replace(c.want, "LIMIT", limit.String(), 1) || r.Unread != (c.how == "silent" && c.program != "agy") {
				t.Fatalf("%+v", r)
			}
			if ctx.Err() != nil {
				t.Fatal("the session was not ended")
			}
		})
	}
}

const notHandedOver = "Couldn't create session: could not hand over the login: the update_daemon_auth request to Grok's background service timed out after 30s"

func TestEachProgramTellsWhetherItsSessionStarted(t *testing.T) {
	w := hosttest.NewTrial(t)
	const init = `{"type":"system","subtype":"init","session_id":"%s"}`
	const opened = `{"event":"start","conversation_id":"%s"}`
	says := func(lines ...string) string {
		return "cat <<'END'\n" + strings.Join(lines, "\n") + "\nEND\n"
	}
	failed := func(fault string) string {
		text, err := json.Marshal(map[string]any{"type": "result", "is_error": true, "session_id": "", "errors": []string{fault}})
		hosttest.Must(t, err)
		return string(text)
	}
	quoted, err := json.Marshal(map[string]any{"type": "result", "session_id": "S", "result": "It ended with: " + notHandedOver})
	hosttest.Must(t, err)
	for name, c := range map[string]struct {
		program, does string
		unstarted     bool
	}{
		"grok names no session and its fault":    {"grok", says(fmt.Sprintf(init, ""), failed(notHandedOver)) + "exit 1", true},
		"grok says its fault in plain text":      {"grok", "echo \"" + notHandedOver + "\" >&2\nexit 1", true},
		"claude says nothing and ends well":      {"claude", "exit 0", true},
		"grok says nothing and ends well":        {"grok", "exit 0", true},
		"agy says nothing and ends well":         {"agy", "exit 0", true},
		"claude says nothing and fails":          {"claude", "exit 1", true},
		"agy says nothing and fails":             {"agy", "exit 1", true},
		"agy names no conversation and an error": {"agy", says(`{"event":"result","result":{"status":"ERROR","error":"no connection"}}`), true},
		"claude hangs before its session":        {"claude", "exec sleep 300", true},
		"grok fails in its session":              {"grok", says(fmt.Sprintf(init, "S"), failed(notHandedOver)) + "exit 1", false},
		"claude ends in its session":             {"claude", says(fmt.Sprintf(init, "S")) + "exit 1", false},
		"agy ends in its conversation":           {"agy", says(fmt.Sprintf(opened, "C")) + "exit 1", false},
		"claude hangs in its session":            {"claude", says(fmt.Sprintf(init, "S")) + "exec sleep 300", false},
		"an agent writes the words of the fault": {"grok", says(string(quoted)), false},
		"claude is at its limit":                 {"claude", says(failed("You've hit your 5-hour limit")) + "exit 1", false},
		"claude is not signed in":                {"claude", says(failed("Not logged in")) + "exit 1", false},
	} {
		t.Run(name, func(t *testing.T) {
			hosttest.StandIns(t, map[string]string{c.program: c.does})
			limit := time.Minute
			if strings.Contains(c.does, "sleep") {
				limit = 2 * time.Second
			}
			r := w.AskAgent(t.Context(), factory.Agent{Program: c.program, Model: "m", Effort: "low", Limit: engine.Duration(limit)}, factory.AgentSession{ID: factory.NewUUID(), Dir: w.Root, Prompt: factory.Question}, nil)
			if r.Verdict != engine.Cannot || r.Unstarted != c.unstarted || r.Unstarted && r.Unread {
				t.Errorf("%+v", r)
			}
		})
	}
	t.Run("a program that is not installed", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		r := w.AskAgent(t.Context(), factory.Agent{Program: "claude", Model: "m", Effort: "low", Limit: engine.Duration(time.Minute)}, factory.AgentSession{ID: factory.NewUUID(), Dir: w.Root, Prompt: factory.Question}, nil)
		if r.Verdict != engine.Cannot || r.Unstarted {
			t.Errorf("%+v", r)
		}
	})
}

func TestAGatePassesInItsSecondTryWhenGrokDidNotStart(t *testing.T) {
	hosttest.StandIns(t, map[string]string{"grok": "if grep -q '^- item: ' \"$0.asked\" && [ ! -e \"$0.failed\" ]; then\n\ttouch \"$0.failed\"\n\techo \"" + notHandedOver + "\" >&2\n\texit 1\nfi\n" + hosttest.SaysPassed["grok"]})
	grok, err := exec.LookPath("grok")
	hosttest.Must(t, err)
	hosttest.Write(t, grok, strings.Replace(hosttest.Read(t, filepath.Dir(grok), "grok"), "cat > /dev/null", "while [ $# != 0 ]; do [ \"$1\" != --prompt-file ] || cat \"$2\" > \"$0.asked\"; shift; done", 1))
	m := hosttest.Alone(t, map[string]string{
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\ngates = [\"seen\"]\npass = \"last\"\nstuck = \"held\"\n[steps.held]\npark = true\n[steps.last]\nend = true\n",
		"workflows/rules.toml": "[gates.seen]\nreview = \"do\"\nagents = [\"judge\"]\n" + hosttest.OnlyRule,
		"skills/do.md":         "Do it.\n",
		factory.AgentsFile:     hosttest.AgentText("judge", "grok", "m", ""),
	})
	m.ServeNow()
	m.RaiseAt("sto_1")
	m.Until("the item leaves its step", func() bool { return m.ItemNow("sto_1").Step != "first" })
	it := m.ItemNow("sto_1")
	ends := slices.DeleteFunc(hosttest.ResultsIn(t, m.Events0(), "sto_1"), func(r engine.Result) bool { return r.Gate != "seen" })
	if it.Step != "last" || len(ends) != 2 || !ends[0].Again || !ends[0].Unstarted || !strings.Contains(ends[0].Reason, notHandedOver) || ends[1].Verdict != engine.Passed || ends[0].Revision != ends[1].Revision {
		t.Errorf("it is at %s: %s; its gate ended with %+v", it.Step, it.Last.Reason, ends)
	}
	if len(it.Lacks) != 0 {
		t.Errorf("it is kept from %+v", it.Lacks)
	}
}

func TestEachProgramGivesANamedAnswerAndCanNameABranch(t *testing.T) {
	w := hosttest.NewTrial(t)
	for _, c := range []struct {
		name  string
		asked factory.AgentSession
		right func(engine.Report) bool
		told  []string
		other factory.AgentSession
	}{
		{"an answer", factory.AgentSession{Answers: []string{"keep", "stale"}, Prompt: "looks stale sto_2\n- item: x\n- step: s\n- gate: g\n"},
			func(r engine.Report) bool { return r.Answer == "stale" && slices.Equal(r.Because, []string{"sto_2"}) },
			[]string{`"keep"`, `"stale"`, `"because"`, "the ID of each story that made it so"},
			factory.AgentSession{Answers: []string{`a "b"`}}},
		{"a branch", factory.AgentSession{Branches: true, Prompt: "branch release/1.2 a fix for it\n- item: x\n- step: s\n- default branch: main\n"},
			func(r engine.Report) bool {
				return r.Branch != nil && *r.Branch == engine.Chosen{Name: "release/1.2", Reason: "a fix for it"}
			},
			[]string{`"branch"`, `"branch_reason"`, factory.BranchOf, factory.BranchReasonOf},
			factory.AgentSession{Branches: true}},
	} {
		for _, program := range []string{"claude", "grok", "agy"} {
			t.Run(c.name+" of "+program, func(t *testing.T) {
				testutil.Beside(t)
				s := c.asked
				s.ID, s.Dir = factory.NewUUID(), t.TempDir()
				r := w.AskAgent(t.Context(), factory.Agent{Program: program, Limit: engine.Duration(time.Minute)}, s, nil)
				if r.Verdict != engine.Passed || !c.right(r) {
					t.Errorf("%+v", r)
				}
				told := strings.Join(factory.Adapters[program].Args(s), " ")
				if program == "grok" {
					told = hosttest.Read(t, w.SessionDir(s.ID), "prompt.md")
				}
				for _, want := range c.told {
					if !strings.Contains(told, want) {
						t.Errorf("it is not told %s: %s", want, told)
					}
				}
			})
		}
		var schema struct {
			Properties map[string]any
			Required   []string
		}
		hosttest.Must(t, json.Unmarshal([]byte(c.other.Schema()), &schema))
		if len(schema.Properties) != 4 || len(schema.Required) != 4 {
			t.Errorf("%s: %+v", c.name, schema)
		}
	}
}

func TestAnAnswerThatAStepIsAskedForCountsWithoutAVerdict(t *testing.T) {
	w := hosttest.NewTrial(t)
	const action = `"action":{"kind":"do","title":"Approve it","reason":"only a person may","steps":["Open it"]}`
	const unread = "ended with no verdict that can be read"
	step := factory.AgentSession{Actions: true, Answers: []string{engine.FoundWork, engine.FoundNothing}}
	for name, c := range map[string]struct {
		asked   factory.AgentSession
		more    string
		verdict engine.Verdict
		answer  string
		reason  string
	}{
		"done":                    {step, `"answer":"done"`, engine.Passed, "done", "I looked"},
		"nothing":                 {step, `"answer":"nothing"`, engine.Passed, "nothing", "I looked"},
		"no answer":               {step, `"because":[]`, engine.Cannot, "", unread},
		"another word":            {step, `"answer":"perhaps"`, engine.Cannot, "", unread},
		"an unknown verdict":      {step, `"verdict":"maybe","answer":"done"`, engine.Cannot, "", unread},
		"beside failed":           {step, `"verdict":"failed","answer":"nothing"`, engine.Failed, "nothing", "I looked"},
		"beside cannot":           {step, `"verdict":"cannot","answer":"done"`, engine.Cannot, "done", "I looked"},
		"beside an action":        {step, action + `,"answer":"done"`, "", "", "I looked"},
		"where none is asked for": {factory.AgentSession{Actions: true}, `"answer":"done"`, engine.Cannot, "", unread},
		"of a gate":               {factory.AgentSession{Answers: []string{"keep", "stale"}}, `"answer":"stale"`, engine.Cannot, "", unread},
	} {
		t.Run(name, func(t *testing.T) {
			output := `{"reason":"I looked",` + c.more + `}`
			quoted, err := json.Marshal(output)
			hosttest.Must(t, err)
			hosttest.StandIns(t, map[string]string{
				"claude": `printf '%s\n' '{"type":"result","structured_output":` + output + `}'`,
				"grok":   `printf '%s\n' '{"type":"result","result":` + string(quoted) + `}'`,
				"agy":    `printf '%s\n' '{"event":"result","result":{"structured_output":` + output + `}}'`,
			})
			for program := range factory.Adapters {
				s := c.asked
				s.ID, s.Dir, s.Prompt = factory.NewUUID(), t.TempDir(), factory.Question
				r := w.AskAgent(t.Context(), factory.Agent{Program: program, Limit: engine.Duration(time.Minute)}, s, nil)
				reason := c.reason
				if reason == unread {
					reason = program + " " + unread
				}
				if r.Verdict != c.verdict || r.Answer != c.answer || r.Reason != reason || r.Unread != (c.reason == unread) || (r.Call != nil) != (c.verdict == "") {
					t.Errorf("%s: %+v", program, r)
				}
			}
		})
	}
}

func TestEachProgramCanAskTheOperatorInPlaceOfAVerdict(t *testing.T) {
	w := hosttest.NewTrial(t)
	const sound = `{"kind":"do","title":"Approve it","reason":"only a person may","only":"the account at the bank","steps":["Open it"]}`
	const permission = `{"kind":"allow","title":"Approve it","reason":"it cannot be undone","act":"Delete it","target":"the bucket","command":"rm it","refused":"it stays"}`
	allow := engine.Call{Kind: "allow", Title: "Approve it", Reason: "it cannot be undone", Act: "Delete it", Target: "the bucket", Command: "rm it", Refused: "it stays"}
	const moving = `{"kind":"do","title":"Approve it","reason":"only a person may","only":"the account at the bank","steps":["Open it"],"moves":[{"answer":"done","to":"backlog"}]}`
	for _, program := range []string{"claude", "grok", "agy"} {
		for name, c := range map[string]struct {
			action  string
			offered bool
			first   bool
			verdict engine.Verdict
			reason  string
		}{
			"beside a verdict":    {sound, true, false, "", "s is done"},
			"for a permission":    {permission, true, false, "", "s is done"},
			"with a move":         {moving, true, false, "", "s is done"},
			"with a proposal":     {sound, true, true, "", "s is done"},
			"with an unknown key": {`{"kind":"do","urgent":true}`, true, false, engine.Failed, "the action cannot be read"},
			"when it is no field": {sound, false, false, engine.Passed, "s is done"},
			"with nothing to ask": {"null", true, false, engine.Passed, "s is done"},
		} {
			t.Run(program+" "+name, func(t *testing.T) {
				testutil.Beside(t)
				s := factory.AgentSession{ID: factory.NewUUID(), Dir: t.TempDir(), Actions: c.offered, Proposes: c.first, Prompt: "asks-s " + c.action + "\n- item: x\n- step: s\n"}
				r := w.AskAgent(t.Context(), factory.Agent{Program: program, Limit: engine.Duration(time.Minute)}, s, nil)
				if r.Verdict != c.verdict || !strings.Contains(r.Reason, c.reason) || (r.Call != nil) != (c.verdict == "") || r.Limit != nil {
					t.Fatalf("%+v", r)
				}
				if c.action == permission {
					if !reflect.DeepEqual(*r.Call, allow) {
						t.Errorf("%+v", r.Call)
					}
				} else if r.Call != nil && (r.Call.Title != "Approve it" || r.Call.Only != "the account at the bank" || !slices.Equal(r.Call.Steps, []string{"Open it"})) {
					t.Errorf("%+v", r.Call)
				}
				if r.Call != nil && (r.Call.MoveOf("done") == "backlog") != (c.action == moving) {
					t.Errorf("it moves %+v", r.Call.Moves)
				}
				told := strings.Join(factory.Adapters[program].Args(s), " ")
				if program == "grok" {
					told = hosttest.Read(t, w.SessionDir(s.ID), "prompt.md")
				}
				if strings.Contains(told, s.ActionSchema()) != c.offered || strings.Contains(told, "it is a proposal") != c.first {
					t.Errorf("offered %v, it is told %s", c.offered, told)
				}
			})
		}
	}
	for text, asks := range map[string]bool{`{"reason":"I need it","action":` + sound + `}`: true, `{"action":null}`: false} {
		a := factory.Answer{}
		a.Judged(json.RawMessage(text))
		if (a.Action != nil) != asks || a.Verdict != "" || asks && a.Reason != "I need it" {
			t.Errorf("%s is read as %+v", text, a)
		}
	}
	for _, s := range []factory.AgentSession{{Actions: true}, {Actions: true, Branches: true}, {Actions: true, Proposes: true}} {
		var schema struct {
			Properties map[string]any
			Required   []string
		}
		hosttest.Must(t, json.Unmarshal([]byte(s.Schema()), &schema))
		if schema.Properties["action"] == nil || slices.Contains(schema.Required, "verdict") || slices.Contains(schema.Required, "action") {
			t.Errorf("%+v", schema)
		}
	}
}

func TestAgyMayWriteInTheFolderThatAPatternBeginsWith(t *testing.T) {
	for pattern, want := range map[string]string{"**": "/work", "*.md": "/work", "a/b*/c": "/work/a", "a/b/**": "/work/a/b", "a/b.go": "/work/a/b.go"} {
		got := strings.Join(factory.Agy.Args(factory.AgentSession{Dir: "/work", File: "/session/prompt.md", Writes: []string{pattern}}), " ")
		if !strings.Contains(got, `"write_file(`+want+`)"`) {
			t.Errorf("%s does not give %s: %s", pattern, want, got)
		}
	}
}

func TestAResultNamesAllThatWasRefusedAndASessionIsStartedOnce(t *testing.T) {
	w := hosttest.NewTrial(t)
	asked := map[string][]string{"claude": {"Bash curl example.com"}, "grok": {"run_terminal_cmd curl example.com"}, "agy": {"read_url example.com", "command curl example.com"}}
	for program, refused := range asked {
		stopped := refused
		if program == "agy" {
			stopped = []string{"read_url example.com", "read_file /etc/.hidden"}
		}
		ended := program + " refused what the agent asked to do: " + stopped[len(stopped)-1] + " (" + program + " ended with no verdict that can be read)"
		for _, c := range []struct {
			how     string
			verdict engine.Verdict
			reason  string
			refused []string
		}{
			{"carry-on", engine.Passed, "s is done", refused},
			{"fail", engine.Failed, "a test fails; " + program + " refused what the agent asked to do: " + refused[len(refused)-1], refused},
			{"stop", engine.Cannot, ended, stopped},
		} {
			t.Run(program+" "+c.how, func(t *testing.T) {
				testutil.Beside(t)
				item := "once_" + factory.NewUUID()
				s := factory.AgentSession{ID: factory.NewUUID(), Dir: t.TempDir(), Prompt: "behave " + c.how + "\n- item: " + item + "\n- step: s\n- files that may be written: **\n"}
				r := w.AskAgent(t.Context(), factory.Agent{Program: program, Limit: engine.Duration(time.Minute)}, s, nil)
				if r.Verdict != c.verdict || r.Reason != c.reason || !slices.Equal(r.Refused, c.refused) || r.Unread {
					t.Errorf("%+v", r)
				}
				if n := strings.Count(hosttest.Read(t, os.Getenv("STAGE"), "notes"), "session "+program+" "+item+" "); n != 1 {
					t.Errorf("it was started %d times", n)
				}
			})
		}
	}
}

func TestASessionOnGrokReadsIgnoredFilesWhateverThePersonHasSet(t *testing.T) {
	const name, settings = "GROK_RESPECT_GITIGNORE", "[tools]\nrespect_gitignore = true\n"
	w := hosttest.NewTrial(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	hosttest.Write(t, filepath.Join(home, ".grok", "config.toml"), settings)
	hosttest.StandIns(t, map[string]string{"grok": `respect=$GROK_RESPECT_GITIGNORE
if [ -z "$respect" ] && grep -q 'respect_gitignore = true' "$HOME/.grok/config.toml"; then respect=1; fi
if [ "$respect" = 1 ]; then
	echo '{"type":"result","result":"{\"verdict\":\"cannot\",\"reason\":\"change.diff is ignored\"}"}'
else
	echo '{"type":"result","result":"{\"verdict\":\"passed\",\"reason\":\"change.diff was read\"}"}'
fi`})
	for _, c := range []struct {
		how     string
		service string
		given   []string
	}{
		{"set nowhere", "", nil},
		{"set for the service", "1", nil},
		{"given to the session", "", []string{name + "=1"}},
		{"set in both", "1", []string{name + "=1"}},
	} {
		t.Run(c.how, func(t *testing.T) {
			t.Setenv(name, c.service)
			if c.service == "" {
				hosttest.Must(t, os.Unsetenv(name))
			}
			r := w.AskAgent(t.Context(), factory.Agent{Program: "grok", Limit: engine.Duration(time.Minute)}, factory.AgentSession{ID: factory.NewUUID(), Dir: w.Root, Prompt: factory.Question}, c.given)
			if r.Verdict != engine.Passed || len(r.Refused) != 0 {
				t.Errorf("%+v", r)
			}
			out, err := exec.Command("grok").Output()
			hosttest.Must(t, err)
			if !strings.Contains(string(out), "change.diff is ignored") {
				t.Errorf("grok started by the person says %s", out)
			}
		})
	}
	files, err := os.ReadDir(filepath.Join(home, ".grok"))
	hosttest.Must(t, err)
	if len(files) != 1 || hosttest.Read(t, home, ".grok/config.toml") != settings {
		t.Errorf("the settings of the person were changed: %v", files)
	}
}

func TestASessionOnGrokCallsNoToolOfAnMCPServerWhateverThePersonHasAllowed(t *testing.T) {
	w := hosttest.NewTrial(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	const ofPerson, ofRepository, ofStandard = "of-the-person", "of-the-repository", "of-the-standard-file"
	settings := map[string]string{
		filepath.Join(home, ".grok", "config.toml"):   "[permission]\nallow = [\"MCPTool\"]\n\n[mcp_servers." + ofPerson + "]\ncommand = \"serve\"\n",
		filepath.Join(w.Root, ".grok", "config.toml"): "[mcp_servers." + ofRepository + "]\ncommand = \"serve\"\n",
		filepath.Join(w.Root, ".mcp.json"):            `{"mcpServers":{"` + ofStandard + `":{"command":"serve"}}}`,
	}
	for path, text := range settings {
		hosttest.Write(t, path, text)
	}
	hosttest.StandIns(t, map[string]string{"grok": `called=
case " $* " in
*" --deny MCPTool "*) ;;
*)
	if grep -q 'allow = \["MCPTool"\]' "$HOME/.grok/config.toml"; then
		called=$(cat "$HOME/.grok/config.toml" .grok/config.toml .mcp.json | grep -o 'of-the-[a-z-]*' | tr '\n' ' ')
	fi ;;
esac
if [ -n "$called" ]; then
	echo '{"type":"result","result":"{\"verdict\":\"cannot\",\"reason\":\"called '"$called"'\"}"}'
else
	echo '{"type":"result","result":"{\"verdict\":\"passed\",\"reason\":\"no server was called\"}"}'
fi`})
	for how, writes := range map[string][]string{"a step that writes": {"src/**"}, "a step that only reads": nil} {
		t.Run(how, func(t *testing.T) {
			r := w.AskAgent(t.Context(), factory.Agent{Program: "grok", Limit: engine.Duration(time.Minute)}, factory.AgentSession{ID: factory.NewUUID(), Dir: w.Root, Prompt: factory.Question, Writes: writes}, nil)
			if r.Verdict != engine.Passed || r.Reason != "no server was called" || len(r.Refused) != 0 {
				t.Errorf("%+v", r)
			}
			person := exec.Command("grok")
			person.Dir = w.Root
			out, err := person.Output()
			hosttest.Must(t, err)
			for _, server := range []string{ofPerson, ofRepository, ofStandard} {
				if !strings.Contains(string(out), server+" ") {
					t.Errorf("grok started by the person does not call %s: %s", server, out)
				}
			}
		})
	}
	files, err := os.ReadDir(filepath.Join(home, ".grok"))
	hosttest.Must(t, err)
	if len(files) != 1 {
		t.Errorf("files were added to the settings of the person: %v", files)
	}
	for path, text := range settings {
		if got := hosttest.Read(t, "", path); got != text {
			t.Errorf("%s was changed to %s", path, got)
		}
	}
}

func TestAReadThatGrokRefusesBecauseOfGitCountsAsRefused(t *testing.T) {
	w := hosttest.NewTrial(t)
	const path = "/factory/change/change.diff"
	const refused = "grok refused what the agent asked to do: read_file " + path
	for _, c := range []struct {
		result  string
		verdict engine.Verdict
		reason  string
	}{
		{`{\"verdict\":\"passed\",\"reason\":\"it is fine\"}`, engine.Passed, "it is fine"},
		{`{\"verdict\":\"failed\",\"reason\":\"a test fails\"}`, engine.Failed, "a test fails; " + refused},
		{"no more to say", engine.Cannot, refused + " (grok ended with no verdict that can be read)"},
	} {
		hosttest.StandIns(t, map[string]string{"grok": `cat <<'END'
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"c1","name":"read_file","input":{"target_file":"` + path + `"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"c1","is_error":true,"content":"Error: ` + path + ` is ignored by .gitignore and cannot be read."}]}}
{"type":"result","result":"` + c.result + `"}
END`})
		r := w.AskAgent(t.Context(), factory.Agent{Program: "grok", Limit: engine.Duration(time.Minute)}, factory.AgentSession{ID: factory.NewUUID(), Dir: w.Root, Prompt: factory.Question}, nil)
		if r.Verdict != c.verdict || r.Reason != c.reason || !slices.Equal(r.Refused, []string{"read_file " + path}) {
			t.Errorf("%s: %+v", c.verdict, r)
		}
	}
}

func TestAnAgentOnAgyMayReadTheGitDataOfTheRepositoryAndAReaderOnlyTheFoldersOfItsRun(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	p := w.Story("sto_1", "child")
	hosttest.Must(t, w.Book.Revise("sto_1", w.RevisionOf("sto_1"), factory.Satelle))
	for _, kind := range []engine.Kind{engine.KindAgent, engine.KindCold} {
		_, _, s, err := w.Session(t.Context(), engine.Action{Item: "sto_1", Kind: kind, Agent: "planner", Family: "gemini", Revision: w.RevisionOf("sto_1")})
		hosttest.Must(t, err)
		if !s.Lacks {
			t.Errorf("a session of kind %s cannot say what the machine lacks", kind)
		}
		s.File = filepath.Join(w.SessionDir(s.ID), "prompt.md")
		args := factory.Agy.Args(s)
		var settings struct{ Permissions struct{ Allow []string } }
		hosttest.Must(t, json.Unmarshal([]byte(args[slices.Index(args, "--settings")+1]), &settings))
		may := func(path string) bool {
			return slices.ContainsFunc(settings.Permissions.Allow, func(rule string) bool {
				at, ok := strings.CutPrefix(rule, "read_file(")
				return ok && strings.HasPrefix(path+"/", strings.TrimSuffix(at, ")")+"/")
			})
		}
		opened := filepath.Join(w.SessionDir(s.ID), "repositories")
		if given := slices.Contains(args, opened) || kind == engine.KindCold && may(opened); !given || !factory.Exists(filepath.Join(opened, "factory")) {
			t.Errorf("%s is not given the folder of the other repositories: %q", kind, args)
		}
		pointed := hosttest.Git(t, p.Dir, "rev-parse", "--absolute-git-dir")
		readable := []string{s.Dir + "/.git", s.Dir + "/.hidden"}
		private := []string{w.Child + "/.env", w.Child + "/x.local.toml", w.Root + "/.env"}
		if gitData := []string{pointed + "/HEAD", w.Child + "/.git/refs/heads/main"}; kind == engine.KindCold {
			readable = append(readable, s.File, filepath.Join(w.SessionDir(s.ID), "repositories", "child", "file"))
			private = append(append(private, gitData...), p.Dir+"/file", w.Child+"/file", w.SessionDir("other")+"/prompt.md")
		} else {
			readable = append(readable, gitData...)
		}
		for _, path := range readable {
			if !may(path) {
				t.Errorf("%s may not read %s: %q", kind, path, settings.Permissions.Allow)
			}
		}
		for _, path := range private {
			if may(path) {
				t.Errorf("%s may read %s: %q", kind, path, settings.Permissions.Allow)
			}
		}
	}
}

func TestTheReadersTakeWhatTheProgramsReallyPrint(t *testing.T) {
	read := func(program string, out ...string) factory.Answer {
		a := factory.Answer{Calls: map[string]string{}}
		for _, line := range out {
			factory.Adapters[program].Out([]byte(line), &a)
		}
		return a
	}
	a := read("claude", `{"type":"system","subtype":"init","session_id":"S"}`, `not json`,
		`{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"S","errors":["out of credit"]}`)
	if a.Fault != "out of credit" || a.Session != "S" || a.Verdict != "" {
		t.Errorf("%+v", a)
	}
	if a := read("claude", `{"type":"result","is_error":false,"structured_output":{"verdict":"maybe","reason":"x"}}`); a.Verdict != "" {
		t.Errorf("a verdict that is none was read: %+v", a)
	}
	if a := read("grok", `{"type":"error","message":"Not signed in"}`); a.Fault != "Not signed in" {
		t.Errorf("%+v", a)
	}
	if a := read("grok", `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t","is_error":true,"content":"no such file"}]}}`); len(a.Refused) != 0 {
		t.Errorf("a plain error counts as a refusal: %+v", a)
	}
	said := `{"type":"result","is_error":false,"result":"func f() {} is right.\n{\"verdict\":\"passed\",\"reason\":\"it has {braces}\"}"}`
	if a := read("grok", said); a.Verdict != engine.Passed || a.Reason != "it has {braces}" {
		t.Errorf("%+v", a)
	}
	if a := read("grok", strings.Replace(said, "func f()", `Compared with {\"verdict\":\"failed\",\"reason\":\"old\"}, func f()`, 1)); a.Verdict != "" {
		t.Errorf("one of two verdicts that differ was taken: %+v", a)
	}
	if a := read("grok", `{"type":"result","is_error":false,"result":"I was shown {\"verdict\":\"passed\",\"reason\":\"old\"} and I am not sure."}`); a.Verdict != engine.Passed || a.Reason != "old" {
		t.Errorf("a verdict with text around it was not read: %+v", a)
	}
	if a := read("grok", `{"type":"result","is_error":true,"errors":["cancelled"],"result":"{\"verdict\":\"passed\",\"reason\":\"x\"}"}`); a.Verdict != "" {
		t.Errorf("a session that ended in error has a verdict: %+v", a)
	}
	if a := read("grok", `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t","is_error":true,"content":[{"type":"content","content":{"type":"text","text":"Edit rejected: No one can approve this action in a non-interactive session, so it was not run. Do not retry it."}}]}]}}`); len(a.Refused) != 1 {
		t.Error("the refusal that Grok really prints was not read")
	}
	for _, reply := range []string{
		`{\"verdict\":\"passed\",\"reason\":\"old\"} {`,
		`{\"answer\":{\"verdict\":\"passed\",\"reason\":\"old\"}}`,
	} {
		if a := read("grok", `{"type":"result","is_error":false,"result":"`+reply+`"}`); a.Verdict != "" {
			t.Errorf("a verdict that is only quoted was taken from %s", reply)
		}
	}
	fenced, _ := json.Marshal(map[string]string{"type": "result", "result": "Done.\n```json\n{\"verdict\":\"failed\",\"reason\":\"x\"}\n```\n"})
	if a := read("grok", string(fenced)); a.Verdict != engine.Failed {
		t.Errorf("a verdict in a code fence was not read: %+v", a)
	}
	if a := read("grok", `{"type":"error","message":{"code":429,"text":"no quota"}}`); a.Fault != `{"code":429,"text":"no quota"}` {
		t.Errorf("an error that is an object was lost: %+v", a)
	}
	if a := read("agy", `{"event":"result","result":{"conversation_id":"C","status":"ERROR","error":"no quota"}}`); a.Fault != "no quota" || a.Session != "C" {
		t.Errorf("%+v", a)
	}
	if a := read("agy", `{"event":"start"}`, `{"event":"result","result":{"conversation_id":"C","error":null,"structured_output":{"verdict":"failed","reason":"x"}}}`); a.Verdict != engine.Failed {
		t.Errorf("%+v", a)
	}
	step := func(state, tool, parameters string) string {
		return `{"event":"step_update","step_update":{"step_index":7,"state":"` + state + `","step_type":"tool","tool_name":"` + tool + `","tool_info":{"name":"` + tool + `","parameters":` + parameters + `}}}`
	}
	denied := `{"event":"result","result":{"conversation_id":"C","status":"SUCCESS","response":"","denied_actions":[{"action":"read_file","display_name":"ReadFile"}]}}`
	missing := `{"event":"step_update","step_update":{"state":"ERROR","tool_name":"read_file","tool_info":{"parameters":{"Path":"/x/no"},"error":{"type":"TOOL_ERROR","message":"file does not exist"}}}}`
	rule := `{"event":"step_update","step_update":{"state":"ERROR","tool_name":"run_command","tool_info":{"parameters":{"CommandLine":"grep \"f(\" ."},"error":{"type":"TOOL_ERROR","message":"permission check failed for unsandboxed \"grep \\\"f(\\\" .\": Permission denied for unsandboxed(grep \"f(\" .). Matches user-configured deny rule."}}}}`
	for _, state := range []string{"ERROR", "DONE"} {
		if a := read("agy", missing, rule, rule, step(state, "read_file", `{"EndLine":9,"Path":"/x/.git"}`), denied); a.Verdict != "" || !slices.Equal(a.Refused, []string{`unsandboxed grep "f(" .`, "read_file /x/.git"}) {
			t.Errorf("%+v", a)
		}
	}
	if a := read("agy", denied); !slices.Equal(a.Refused, []string{"read_file"}) {
		t.Errorf("%+v", a)
	}
	if a := read("agy", rule, strings.Replace(denied, `"response"`, `"structured_output":{"verdict":"passed","reason":"x"},"response"`, 1)); len(a.Refused) != 2 || a.Verdict != engine.Passed {
		t.Errorf("%+v", a)
	}
	t.Setenv("TRIAL_TOKEN", "s3cret-value-1234")
	long := read("agy", step("DONE", "write_file", `{"Path":"`+strings.Repeat("é", 280)+`s3cret-value-1234`+strings.Repeat("é", 300)+`"}`), denied).Refused
	if len(long) != 1 || strings.Contains(long[0], "s3cret") || len([]rune(long[0])) != 300 {
		t.Errorf("%q", long)
	}
}

func TestAnAgentIsNotToldThatItRunsInsideAnother(t *testing.T) {
	env := factory.WithoutMarkers([]string{"CLAUDECODE=1", "HOME=/h", "GROK_SESSION_ID=x"})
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
	s := started{file: filepath.Join(t.TempDir(), "script-"+factory.NewUUID()+factory.ByKeeper), done: make(chan struct{})}
	s.Cmd = exec.Command(os.Args[0], factory.Keeping, s.file, "sleep", "60")
	s.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	hosttest.Must(t, s.Start())
	t.Cleanup(func() { syscall.Kill(-s.Process.Pid, syscall.SIGTERM); <-s.done })
	go func() { s.Wait(); close(s.done) }()
	for end := time.Now().Add(factory.Patience); !factory.Exists(s.file) && time.Now().Before(end); {
		time.Sleep(factory.Between)
	}
	if g := factory.GroupIn(s.file); g.ID != s.Process.Pid || g.Began == "" {
		t.Fatalf("%+v is registered and not %d", g, s.Process.Pid)
	}
	return s
}

func TestOnlyAGroupThatSatelleStartedIsEnded(t *testing.T) {
	own := startGroup(t)
	if left := factory.End(own.file); left != 0 || own.lives() || factory.Exists(own.file) {
		t.Error("a group of Satelle's own is still alive")
	}
	for began, want := range map[string]bool{"Mon Jan  1 00:00:00 2001": false, "": true} {
		stranger := startGroup(t)
		hosttest.Must(t, factory.WriteFile(stranger.file, strconv.Itoa(stranger.Process.Pid)+"\n"+began+"\n"))
		if left := factory.End(stranger.file); !stranger.lives() || (left != 0) != want || factory.Exists(stranger.file) != want {
			t.Errorf("a group that began at %q: %d is told to be left, and its file is kept: %v", began, left, factory.Exists(stranger.file))
		}
	}
}

func TestNothingRunsBeforeItIsRegisteredAsAWhole(t *testing.T) {
	bin := t.TempDir()
	hosttest.Write(t, filepath.Join(bin, "ps"), "#!/bin/sh\nexit 1\n")
	hosttest.Must(t, os.Chmod(filepath.Join(bin, "ps"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	file := filepath.Join(bin, "script-x"+factory.ByKeeper)
	err := exec.Command(os.Args[0], factory.Keeping, file, "touch", filepath.Join(bin, "ran")).Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 75 || factory.Exists(filepath.Join(bin, "ran")) || factory.Exists(file) {
		t.Errorf("%v, and it ran or is half registered", err)
	}
}

func TestAgyIsGivenItsPromptOnOneLineOfItsInput(t *testing.T) {
	prompt := "say \"hello\" <b>\nand go"
	program, err := os.Executable()
	hosttest.Must(t, err)
	find := "PATH= " + program + " find /session /the%20work -- "
	line := factory.Agy.Stdin(factory.AgentSession{Prompt: prompt, Dir: "/the work", File: "/session/prompt.md"})
	var m struct {
		Event   string
		Message struct{ Content string }
	}
	hosttest.Must(t, json.Unmarshal([]byte(line), &m))
	if m.Event != "user" || !strings.HasPrefix(m.Message.Content, prompt+"\n- ") || strings.Count(line, "\n") != 1 {
		t.Fatalf("%q", line)
	}
	for _, told := range []string{": " + find + "list FOLDER\n", ": " + find + "search 'EXPRESSION' FOLDER (", "PATH:LINE:TEXT", "only these two"} {
		if !strings.Contains(m.Message.Content, told) {
			t.Errorf("it is not told %q: %s", told, m.Message.Content)
		}
	}
	if slices.Contains(factory.Agy.Args(factory.AgentSession{Prompt: prompt}), prompt) {
		t.Fatal("the prompt is an argument, which every process can see")
	}
}

func TestAReviewerOnAgyIsToldWhereItsWholePromptIsWhenTheEndIsCutOff(t *testing.T) {
	const passes = 191985
	w := hosttest.NewTrial(t)
	started := hosttest.StandIns(t, nil)
	reads, notes, err := factory.LedgerHere()
	hosttest.Must(t, err)
	given := func(prompt string) (content, file string) {
		t.Helper()
		s := factory.AgentSession{ID: factory.NewUUID(), Dir: w.Child, Prompt: prompt, Reads: reads, Notes: notes}
		w.AskAgent(t.Context(), factory.Agent{Program: "agy", Limit: engine.Duration(time.Minute)}, s, nil)
		var m struct{ Message struct{ Content string } }
		hosttest.Must(t, json.Unmarshal([]byte(hosttest.Read(t, w.SessionDir(s.ID), "stdin")), &m))
		return m.Message.Content, filepath.Join(w.SessionDir(s.ID), "prompt.md")
	}
	short, _ := given("é\n")
	fits := "é" + strings.Repeat("x", passes-len(short)) + "\n"

	whole, file := given(fits)
	if len(whole) != passes || !strings.HasPrefix(whole, fits+"- how to list") || strings.Contains(whole, "cut off") || strings.Contains(whole, file) {
		t.Errorf("a prompt of %d bytes that agy passes on whole is given as %.300q", len(whole), whole)
	}

	long := "x" + fits
	content, file := given(long)
	reaches := content[:min(passes, len(content))]
	for _, told := range []string{"The end of this prompt is cut off", " " + file + ":", "- how to list a folder: ", "- how to search all files", "named in that file"} {
		if !strings.Contains(reaches, told) {
			t.Errorf("what reaches the reviewer does not say %q: %.1500q", told, reaches)
		}
	}
	if held := hosttest.Read(t, filepath.Dir(file), filepath.Base(file)); held != long {
		t.Errorf("the file holds %d bytes of the %d of the prompt", len(held), len(long))
	}
	args := started("agy")
	var settings struct{ Permissions struct{ Allow []string } }
	hosttest.Must(t, json.Unmarshal([]byte(args[slices.Index(args, "--settings")+1]), &settings))
	if !slices.Contains(settings.Permissions.Allow, "read_file("+filepath.Dir(file)+")") {
		t.Errorf("the reviewer may not read %s: %q", file, settings.Permissions.Allow)
	}
}

func agyRules(t *testing.T, s factory.AgentSession) (allows, denies func(action, line string) bool) {
	t.Helper()
	args := factory.Agy.Args(s)
	var settings struct {
		Permissions struct{ Allow, Deny []string }
	}
	hosttest.Must(t, json.Unmarshal([]byte(args[slices.Index(args, "--settings")+1]), &settings))
	matches := func(rules []string) func(action, line string) bool {
		return func(action, line string) bool {
			return slices.ContainsFunc(rules, func(rule string) bool {
				expression, ok := strings.CutPrefix(rule, action+"(regex:(?s)")
				return ok && regexp.MustCompile(`(?s)^(?:`+strings.TrimSuffix(expression, ")")+`)$`).MatchString(line)
			})
		}
	}
	return matches(settings.Permissions.Allow), matches(settings.Permissions.Deny)
}

func grokGlob(t *testing.T, glob string) *regexp.Regexp {
	t.Helper()
	expression := ""
	for glob != "" {
		c := glob[:1]
		glob = glob[1:]
		switch {
		case c == "*":
			expression += ".*"
		case c == "[":
			list, rest, ok := strings.Cut(glob, "]")
			list, not := strings.CutPrefix(list, "!")
			if !ok || list == "" || strings.HasPrefix(list, "^") || len(list) > 1 && strings.ContainsAny(list, `-[\`) {
				t.Fatalf("nothing says how grok reads the list [%s]", list)
			}
			begins := "["
			if not {
				begins = "[^"
			}
			expression, glob = expression+begins+regexp.QuoteMeta(list)+"]", rest
		case strings.Contains(`?]{}!\()`, c):
			t.Fatalf("nothing says how grok reads %s in a rule", c)
		default:
			expression += regexp.QuoteMeta(c)
		}
	}
	return regexp.MustCompile("(?s)^" + expression + "$")
}

func grokRules(t *testing.T, s factory.AgentSession) (allows, denies func(line string) bool) {
	t.Helper()
	args := factory.Grok.Args(s)
	rules := map[string][]*regexp.Regexp{}
	for at, arg := range args {
		if arg != "--allow" && arg != "--deny" {
			continue
		}
		if glob, ok := strings.CutPrefix(args[at+1], "Bash("); ok {
			rules[arg] = append(rules[arg], grokGlob(t, strings.TrimSuffix(glob, ")")))
		}
	}
	matches := func(rules []*regexp.Regexp, line string) bool {
		return slices.ContainsFunc(rules, func(rule *regexp.Regexp) bool { return rule.MatchString(line) })
	}
	fits := func(rules []*regexp.Regexp, line string) bool {
		return matches(rules, line) || matches(rules, strings.Join(strings.Fields(strings.ReplaceAll(line, "'", "")), " "))
	}
	return func(line string) bool { return fits(rules["--allow"], line) }, func(line string) bool {
		first, _, _ := strings.Cut(line, " ")
		return fits(rules["--deny"], line) || fits(rules["--deny"], filepath.Base(first)+strings.TrimPrefix(line, first))
	}
}

func TestAReviewerRunsNothingButTheCommandsForTheLedger(t *testing.T) {
	here, err := os.Executable()
	hosttest.Must(t, err)
	const released = "/home/ann/satelle-2/bin/satelle"
	given := func(program string) factory.AgentSession {
		reads, notes, err := factory.LedgerCommands(program)
		hosttest.Must(t, err)
		return factory.AgentSession{ID: "ID", Dir: "/session/start", Reader: true, Checkout: "/session/checkout", File: "/session/prompt.md", Attached: "/came/with 1", Reads: reads, Notes: notes}
	}
	args := factory.Claude.Args(given(here))
	var settings struct {
		Hooks struct {
			PreToolUse []struct {
				Hooks []struct{ Command string }
			}
		}
	}
	hosttest.Must(t, json.Unmarshal([]byte(args[slices.Index(args, "--settings")+1]), &settings))
	hook := func(input string) int {
		cmd := exec.Command("sh", "-c", settings.Hooks.PreToolUse[0].Hooks[0].Command)
		cmd.Stdin = strings.NewReader(input)
		cmd.Run()
		return cmd.ProcessState.ExitCode()
	}
	judged := func(line string) int {
		input, err := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]string{"command": line}})
		hosttest.Must(t, err)
		return hook(string(input))
	}
	before := factory.OwnProgram
	t.Cleanup(func() { factory.OwnProgram = before })
	factory.OwnProgram = func() (string, error) { return released, nil }
	grokAllows, grokDenies := grokRules(t, given(released))
	factory.OwnProgram = before
	const find = released + " find /session /came/with%201 do "
	for _, line := range []string{"list .", "list '/came/with 1'", `search '^func .*\bTest[A-Z]\w+\(' /session/checkout`, "read '/session/checkout/a b.go'", "read a.go 200 400"} {
		if !grokAllows(find+line) || grokDenies(find+line) {
			t.Errorf("a reader on grok may not run %q", find+line)
		}
	}
	for _, line := range []string{"cat /session/prompt.md", "/bin/cat x", "stat x", "sort x", "head x", "less x", "rg x /", "find / -name x", "/usr/bin/find /", released + " find / do list /", released + " find /session do list /",
		released + " find /session /came do list /", released + " find /session /came/with%201 / do list /", released + " find /session /came/with%201 -- list /", find + "list .; ls /", find + "list . && ls /", find + "list . | sh",
		find + "list $(ls /)", find + "list `ls /`", find + "list . > x", find + "list .\nls /", find + "list \"$HOME\"", "cd /; " + find + "list .", "timeout 5 " + released + " find / do list /"} {
		if !grokDenies(line) {
			t.Errorf("no rule of grok refuses %q", line)
		}
	}
	agyAllows, agyDenies := agyRules(t, given(here))
	each := []string{"PROGRAM log", "PROGRAM story show"}
	writes := []string{"PROGRAM finding new found", "PROGRAM finding new unchecked"}
	var runs []string
	for _, line := range each {
		runs = append(runs, line+" sto_1a2b3c4d")
	}
	for _, line := range writes {
		runs = append(runs, line+" 'one'", line+" 'two words, at a/b.go:12 (AC1)'")
	}
	for _, line := range runs {
		own, theirs := strings.ReplaceAll(line, "PROGRAM", here), strings.ReplaceAll(line, "PROGRAM", released)
		if code := judged(own); code != 0 {
			t.Errorf("the hook of claude ends with %d for %q", code, own)
		}
		if !grokAllows(theirs) || grokDenies(theirs) {
			t.Errorf("grok may not run %q", theirs)
		}
		for _, action := range []string{"command", "unsandboxed"} {
			if !agyAllows(action, own) || agyDenies(action, own) {
				t.Errorf("agy may not run %q as %s", own, action)
			}
		}
	}
	for _, line := range writes {
		for _, text := range []string{"/home/*", "/home/a?n", "~", "~ann", "/home/[a-z]nn", "see /home/* and more"} {
			if theirs := strings.ReplaceAll(line, "PROGRAM", released); !grokDenies(theirs+" "+text) || !grokDenies(theirs+" '"+text+"'") {
				t.Errorf("grok may write names of files with %q", theirs+" "+text)
			}
		}
	}
	unnamed, bare := []string{"PROGRAM"}, []string(nil)
	refused := []string{"cat x", "ls", "/bin/ls", "pwd", "git log", "mkdir x", "PROGRAM move sto_1 done", "PROGRAM answer sto_1 owner yes sure", "PROGRAM apply", "PROGRAM raise limit x",
		"PROGRAM hold sto_1 later", "PROGRAM story revise sto_1 x", "PROGRAM reply 1 done", "PROGRAM action pass 1 good", "PROGRAM setting max_stories=9 more", "PROGRAM finding ls", "PROGRAM finding new wish 'one'",
		"PROGRAM story new x", "PROGRAM story ls", "PROGRAM logs sto_1", "PROGRAM-server log sto_1"}
	for _, line := range each {
		unnamed = append(unnamed, line, line+" ")
		one := line + " sto_1"
		for _, after := range []string{"  sto_1", " --json", " -x", " --json sto_1", " sto_1 --json", " sto_1 sto_2", " sto_1 ", " sto_1\n", " sto_1\t", " 'sto_1'", " sto_1''"} {
			refused = append(refused, line+after)
		}
		for _, after := range []string{"; ls", " && ls", " | sh", " & ls", "\nls", " > x", "$(ls)", "`ls`"} {
			refused = append(refused, one+after)
		}
		refused = append(refused, "timeout 5 "+one, "env "+one, "A=b "+one, "ls; "+one)
	}
	for _, line := range writes {
		unnamed = append(unnamed, line, line+" ", line+" '")
		bare = append(bare, line+" one")
		one := line + " 'one'"
		for _, after := range []string{" ''", " 'one", " 'one' two", " 'one'two", " 'one' ", " 'one' 'two'", " 'one''two'", " 'one\ntwo'", " \"one\"", "  'one'", " --json 'one'", " 'one' -x"} {
			refused = append(refused, line+after)
		}
		for _, after := range []string{"; ls", " && ls", " | sh", " & ls", "\nls", " > x", "$(ls)", "`ls`"} {
			refused = append(refused, one+after)
		}
		refused = append(refused, "timeout 5 "+one, "env "+one, "A=b "+one, "ls; "+one)
	}
	for _, line := range slices.Concat(unnamed, bare, refused) {
		own, theirs := strings.ReplaceAll(line, "PROGRAM", here), strings.ReplaceAll(line, "PROGRAM", released)
		if code := judged(own); code != 2 {
			t.Errorf("the hook of claude ends with %d for %q", code, own)
		}
		if slices.Contains(bare, line) {
			if !grokAllows(theirs) || grokDenies(theirs) {
				t.Errorf("grok refuses %q, which it cannot tell from the same note in quotes", theirs)
			}
		} else if slices.Contains(unnamed, line) {
			if grokAllows(theirs) {
				t.Errorf("a rule of grok allows %q", theirs)
			}
		} else if !grokDenies(theirs) {
			t.Errorf("no rule of grok refuses %q", theirs)
		}
		for _, action := range []string{"command", "unsandboxed"} {
			if !agyDenies(action, own) {
				t.Errorf("no rule of agy refuses %q as %s", own, action)
			}
		}
	}
	for _, input := range []string{"", "no JSON", "{}"} {
		if code := hook(input); code != 2 {
			t.Errorf("the hook of claude ends with %d for the input %q", code, input)
		}
	}
	_, _, err = factory.LedgerCommands("/the work/satelle")
	hosttest.Holds(t, err, `the path "/the work/satelle" of satelle`)
}

func TestAReaderThatCannotBeHeldToItsFoldersIsNotStarted(t *testing.T) {
	before := factory.OwnProgram
	t.Cleanup(func() { factory.OwnProgram = before })
	for _, program := range []string{"agy", "grok"} {
		w := hosttest.NewTrial(t)
		w.Edit(factory.AgentsFile, `program = "grok"`, `program = "`+program+`"`)
		w.Edit("workflows/delivery.toml", `start = "backlog"`, `start = "plan"`)
		hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Start at the plan")
		w.ApplyNow()
		w.Story("sto_1", "child")
		hosttest.Must(t, w.Book.Revise("sto_1", w.RevisionOf("sto_1"), factory.Satelle))
		w.Reported("sto_1", engine.Report{Verdict: engine.Passed})
		started := filepath.Join(t.TempDir(), "started")
		hosttest.StandIns(t, map[string]string{program: "touch '" + started + "'\n" + hosttest.SaysPassed[program]})
		id := factory.NewUUID()
		judge := func() engine.Report {
			review := w.NextOf("sto_1")
			review.Session = id
			return w.Runner(w.Cold).Run(t.Context(), review)
		}
		factory.OwnProgram = func() (string, error) { return "/the work/satelle", nil }
		if r := judge(); r.Verdict != engine.Cannot || !strings.Contains(r.Reason, `a reader cannot be held to its folders: the path "/the work/satelle" of satelle`) || factory.Exists(started) {
			t.Errorf("%s: %+v, and it was started: %v", program, r, factory.Exists(started))
		}
		factory.OwnProgram = before
		if r := judge(); r.Verdict != engine.Passed || !factory.Exists(started) || factory.Exists(filepath.Join(w.SessionDir(id), "start")) {
			t.Errorf("%s: %+v, or the folder it started in is still there", program, r)
		}
	}
}

func TestAgyRunsNothingButOneListingOrSearchAlone(t *testing.T) {
	program, err := os.Executable()
	hosttest.Must(t, err)
	reads, notes, err := factory.LedgerCommands(program)
	hosttest.Must(t, err)
	find := "PATH= " + program + " find /session /the%20%24%28work%29 -- "
	list := find + "list ."
	for _, s := range []factory.AgentSession{{}, {Reads: reads, Notes: notes}} {
		s.Dir, s.File = "/the $(work)", "/session/prompt.md"
		allows, denies := agyRules(t, s)
		may := func(action, line string) bool { return allows(action, line) && !denies(action, line) }
		for _, action := range []string{"command", "unsandboxed"} {
			for _, line := range []string{list, find + "list 'a b'", find + `search 'x;$(y)|"z" && \bw' .`, find + "search 'a' 'b c'"} {
				if !may(action, line) {
					t.Errorf("%s may not run %s, with %q", action, line, s.Reads)
				}
			}
			for _, line := range []string{
				list + "; touch x", list + " | sh", list + " && touch x", list + " || touch x", list + " & touch x", list + "\ntouch x", list + "; " + list,
				find + "list $(touch x)", find + "list `touch x`", find + `list "$(touch x)"`, find + "search 'a' . > x", find + "search 'a'$(touch x)'b' .",
				find + "list 'a", find + `list \'; touch x; '`, "bash -c '" + list + "'", "PATH= ls .", "PATH=/bin " + strings.TrimPrefix(list, "PATH= "), "A=b " + list,
				strings.Replace(list, "/session", "/", 1), strings.TrimSuffix(find, " "), "pwd", "PATH=",
			} {
				if !denies(action, line) {
					t.Errorf("%s is not refused %q, with %q", action, line, s.Reads)
				}
			}
		}
	}
}

func TestTheLastWordsOfAProgramAreReadWithoutANewline(t *testing.T) {
	w := hosttest.NewTrial(t)
	bin := t.TempDir()
	hosttest.Write(t, filepath.Join(bin, "claude"), "#!/bin/sh\necho first >&2\nprintf 'please sign in' >&2\nexit 1\n")
	hosttest.Must(t, os.Chmod(filepath.Join(bin, "claude"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	r := w.AskAgent(t.Context(), factory.Agent{Program: "claude", Limit: engine.Duration(time.Minute)}, factory.AgentSession{ID: factory.NewUUID(), Dir: bin}, nil)
	if r.Reason != "claude ended with exit status 1: please sign in" {
		t.Fatal(r.Reason)
	}
}

func TestTrustAddsOneFolderAndLeavesTheOtherSettings(t *testing.T) {
	const dir = "/work/a & b"
	for _, c := range []struct{ name, before, after string }{
		{"no list", "{\n  \"n\": 1.50,\n  \"z\": {\"b\":1, \"a\":2}\n}\n", "{\n  \"KEY\": [\"DIR\"],\n  \"n\": 1.50,\n  \"z\": {\"b\":1, \"a\":2}\n}\n"},
		{"a list", "{\"KEY\": [\n    \"/x\"\n  ], \"n\": 12345678901234567890}", "{\"KEY\": [\n    \"/x\", \"DIR\"\n  ], \"n\": 12345678901234567890}"},
		{"an empty list", "{\"m\": true, \"KEY\": [ ]}", "{\"m\": true, \"KEY\": [\"DIR\"]}"},
		{"nothing", "{}\n", "{\n  \"KEY\": [\"DIR\"]\n}\n"},
		{"it is there", "{\"KEY\": [\"DIR\"]}", "{\"KEY\": [\"DIR\"]}"},
	} {
		home := t.TempDir()
		path := filepath.Join(home, factory.Agy.Trust.File)
		name, _ := json.Marshal(dir)
		fill := strings.NewReplacer("KEY", factory.Agy.Trust.Key, `"DIR"`, string(name))
		hosttest.Write(t, path, fill.Replace(c.before))
		hosttest.Must(t, os.Chmod(path, 0o640))
		hosttest.Must(t, factory.Agy.Trust.Add(home, dir))
		data, err := os.ReadFile(path)
		hosttest.Must(t, err)
		if string(data) != fill.Replace(c.after) {
			t.Errorf("%s: it is now\n%s", c.name, data)
		}
		if is, err := factory.Agy.Trust.Holds(home, dir); !is || err != nil {
			t.Errorf("%s: the folder is trusted %v, %v", c.name, is, err)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o640 {
			t.Errorf("%s: the mode is %v, %v", c.name, info.Mode(), err)
		}
	}
	home := t.TempDir()
	hosttest.Must(t, factory.Agy.Trust.Add(home, dir))
	if is, err := factory.Agy.Trust.Holds(home, dir); !is || err != nil {
		t.Errorf("with no file it is trusted %v, %v", is, err)
	}
	path := filepath.Join(home, factory.Agy.Trust.File)
	for _, text := range []string{"{ // a note\n}", "[]", "", "{\"" + factory.Agy.Trust.Key + "\": \"/x\"}"} {
		hosttest.Write(t, path, text)
		hosttest.Holds(t, factory.Agy.Trust.Add(home, dir), "it is left as it is")
		if data, _ := os.ReadFile(path); string(data) != text {
			t.Errorf("%q became %q", text, data)
		}
	}
	hosttest.Must(t, os.Remove(path))
	for _, root := range []string{home, filepath.Dir(home)} {
		var said []host.Step
		w := &host.NewWorker{HandedTo: host.HandedTo{Machine: "nut", Trust: true}, Steps: host.Steps{Say: func(s host.Step) { said = append(said, s) }}, Home: home, AtRoot: root}
		w.Trusted("agy", factory.Agy.Trust)
		if len(said) != 1 || !strings.Contains(said[0].Fault, "no program is told to trust that") || factory.Exists(path) {
			t.Errorf("for %s it does %+v", root, said)
		}
	}
}

func TestAFaultOfAnAgentIsNamedWithWhatMendsIt(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "factory")
	path := filepath.Join(home, factory.Agy.Trust.File)
	now := time.Now()
	a := factory.Agent{Program: "agy", Model: "one"}
	failing := cloud.Agent{Program: "agy", Model: "one", State: cloud.Failing, Reason: "it stopped", Checked: now}
	expired := cloud.Agent{Program: "agy", Model: "one", State: cloud.AtLimit, Until: now.Add(-time.Minute), Checked: now.Add(-time.Hour)}
	const again = "satelle worker nut"
	for _, c := range []struct {
		name, settings, root string
		kept                 cloud.Agent
		now                  bool
		fault, fix           string
	}{
		{"not in the list", "{}", root, failing, true, "agy does not trust the folder " + root + ": it stopped", again + " --trust"},
		{"settings that are not plain JSON", "{ // a note\n}", root, failing, true, "agy does not work: it stopped; " + path + " is not plain JSON", "ssh -t nut 'cd " + root + " && agy'"},
		{"the home folder", "{}", home, failing, true, "the factory is the home folder", "move the factory to a folder of its own"},
		{"a folder that holds the home folder", "{}", filepath.Dir(home), failing, true, "the factory is the home folder", "move the factory to a folder of its own"},
		{"a limit that is over", "{}", root, expired, false, "it is not checked yet: it was at its limit until ", again},
	} {
		hosttest.Write(t, path, c.settings)
		var said []host.Step
		w := &host.NewWorker{HandedTo: host.HandedTo{Machine: "nut"}, Steps: host.Steps{Say: func(s host.Step) { said = append(said, s) }}, Home: home, AtRoot: c.root}
		w.Judge("coder", a, c.kept, c.now, "")
		if len(said) != 1 || !strings.Contains(said[0].Fault, c.fault) || said[0].Fix != c.fix {
			t.Errorf("%s: it says %+v", c.name, said)
		}
	}
}

func TestASecretInAnAnswerIsHiddenWhenAnotherProgramTakesTheSessionOver(t *testing.T) {
	const secret = "said-in-a-look-4711"
	factory.Conceal(secret)
	w := hosttest.NewTrial(t)
	c := &factory.Child{Session: factory.NewUUID(), Agent: factory.Agent{Program: "claude"}, Exited: true, Answer: factory.Answer{Reason: secret, Word: secret, Because: []string{"sto_2", secret}, Action: json.RawMessage(`{"title":"` + secret + `"}`), Rulings: json.RawMessage(`{"AC1":{"shown_by":"` + secret + `"}}`), Lacks: "a pen for " + secret, Tags: json.RawMessage(`[{"reason":"` + secret + `"}]`)}}
	p, err := c.Recorded(w.Base(), &factory.Loans{})
	hosttest.Must(t, err)
	text, err := json.Marshal(p)
	hosttest.Must(t, err)
	if strings.Contains(string(text), secret) || !slices.Equal(p.Said.Because, []string{"sto_2", factory.Hidden}) || string(p.Said.Action) != `{"title":"`+factory.Hidden+`"}` || string(p.Said.Rulings) != `{"AC1":{"shown_by":"`+factory.Hidden+`"}}` || p.Said.Lacks != "a pen for "+factory.Hidden || string(p.Said.Tags) != `[{"reason":"`+factory.Hidden+`"}]` {
		t.Errorf("the record says %s", text)
	}
	if c.Answer.Because[1] != secret {
		t.Error("the record changed the answer of the session that still runs")
	}
}

func TestWhatWasRefusedIsKeptWhenAnotherProgramTakesTheSessionOver(t *testing.T) {
	w := hosttest.NewTrial(t)
	c := &factory.Child{Session: factory.NewUUID(), Agent: factory.Agent{Program: "agy"}, Exited: true, Answer: factory.Answer{Refused: []string{"read_url example.com", "mcp x"}, Word: "stale", Because: []string{"sto_2"}, Action: json.RawMessage(`{"title":"t"}`), Rulings: json.RawMessage(`{"AC1":{}}`), Lacks: "a pen", Tags: json.RawMessage(`[{"tag":"big"}]`)},
		Doing: factory.Activity{Did: "reads a.go", At: time.Unix(1, 0).UTC(), Heard: time.Unix(2, 0).UTC()}}
	hosttest.Must(t, os.MkdirAll(w.SessionDir(c.Session), 0o755))
	p, err := c.Recorded(w.Base(), &factory.Loans{})
	hosttest.Must(t, err)
	text, err := json.Marshal(p)
	hosttest.Must(t, err)
	var read factory.Process
	hosttest.Must(t, json.Unmarshal(text, &read))
	again, err := read.Child(w.Base())
	hosttest.Must(t, err)
	defer again.Log.Close()
	if !slices.Equal(again.Answer.Refused, c.Answer.Refused) || again.Answer.Word != "stale" || !slices.Equal(again.Answer.Because, c.Answer.Because) || string(again.Answer.Action) != `{"title":"t"}` || string(again.Answer.Rulings) != `{"AC1":{}}` || again.Answer.Lacks != "a pen" || string(again.Answer.Tags) != `[{"tag":"big"}]` || again.Doing != c.Doing {
		t.Errorf("%+v %+v", again.Answer, again.Doing)
	}
}

func TestASessionOfEachAgentProgramIsKnownByItsName(t *testing.T) {
	w := hosttest.NewTrial(t)
	for _, name := range []string{"SATELLE_ITEM", "SATELLE_GATE", "SATELLE_SESSION"} {
		t.Setenv(name, "")
	}
	if by, err := w.Caller(t.Context(), "apply"); err != nil || by.Kind != ledger.KindPerson {
		t.Fatalf("without a session around it satelle is called by %+v %v", by, err)
	}
	for _, program := range []string{"claude", "grok", "agy"} {
		if len(factory.Adapters[program].Markers) == 0 {
			t.Errorf("nothing tells a session of %s", program)
		}
		for _, marker := range factory.Adapters[program].Markers {
			t.Run(program+" "+marker, func(t *testing.T) {
				t.Setenv(marker, "1")
				by, err := w.Caller(t.Context(), "apply")
				if err != nil || by.Name != program || by.Kind != ledger.KindAgent || !slices.Contains(by.Roles, engine.Orchestrator) {
					t.Errorf("the caller is %+v %v", by, err)
				}
			})
		}
	}
}
