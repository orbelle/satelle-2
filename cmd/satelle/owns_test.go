package main

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const pressOwns = "[[owns]]\nrepositories = [\"child\", \"factory\"]\ncommands = [\"press\"]\nreads = [\"press show\"]\nsteps = { delivery = [\"code\"] }\n"

type hookSaid struct {
	out, fault string
	code       int
}

var installedAt = map[string]struct{ file, key, matcher, marker string }{
	"claude": {".claude/settings.json", "hooks", "Bash|Monitor", "CLAUDECODE=1"},
	"grok":   {".grok/hooks/satelle.json", "hooks", "Bash|Monitor", "GROK_SESSION_ID=one"},
	"agy":    {".agents/hooks.json", "satelle-owns", "run_command", "GEMINI_SESSION_ID=one"},
	"pi":     {file: ".pi/extensions/satelle-owns.ts", marker: "PI_CODING_AGENT=true"},
}

const asPi = `import extension from "./extension.mjs";
import { text } from "node:stream/consumers";

const event = JSON.parse(await text(process.stdin));
extension({
  on: async (name, asks) => {
    const said = name === "tool_call" && await asks(event, { cwd: process.cwd(), hasUI: true, ui: { notify: (words) => console.error(words) } });
    if (said) {
      console.log(JSON.stringify(said));
    }
  },
});
`

type guard struct{ program, line string }

func (w *world) hooked(program string) guard {
	w.t.Helper()
	at := installedAt[program]
	w.contains(w.ok(program, "install", "owns"), filepath.Join(w.factory, at.file), "commit that file")
	w.contains(w.ok(program, "install", "owns"), "nothing to change")
	data, err := os.ReadFile(filepath.Join(w.factory, at.file))
	w.must(err)
	if program == "pi" {
		node, err := exec.LookPath("node")
		if err != nil {
			w.t.Skip("the extension of pi runs in node, which is not here")
		}
		dir := w.t.TempDir()
		w.write(filepath.Join(dir, "extension.mjs"), string(data))
		w.write(filepath.Join(dir, "asks.mjs"), asPi)
		return guard{program, "exec '" + node + "' '" + dir + "/asks.mjs'"}
	}
	var held map[string]json.RawMessage
	w.must(json.Unmarshal(data, &held))
	var h harness
	w.must(json.Unmarshal(held[at.key], &h.Hooks))
	groups := h.Hooks["PreToolUse"]
	if len(groups) != 1 || groups[0].Matcher == nil || *groups[0].Matcher != at.matcher || len(groups[0].Hooks) != 1 || groups[0].Hooks[0].Type != "command" {
		w.t.Fatalf("before a command run %+v", groups)
	}
	return guard{program, groups[0].Hooks[0].Command}
}

func (w *world) hook(on guard, dir, bin, input string) hookSaid {
	w.t.Helper()
	env := append(slices.Clone(w.env), installedAt[on.program].marker)
	switch on.program {
	case "claude", "grok":
		env = append(env, "CLAUDE_PROJECT_DIR="+w.factory)
	case "agy":
		dir = filepath.Join(w.factory, ".agents")
		w.must(os.MkdirAll(dir, 0o755))
	case "pi":
		dir = w.factory
	}
	i := slices.IndexFunc(env, func(e string) bool { return strings.HasPrefix(e, "PATH=") })
	if bin == "" {
		env[i] = "PATH=" + w.t.TempDir()
	} else {
		env[i] = "PATH=" + bin + ":" + strings.TrimPrefix(env[i], "PATH=")
	}
	cmd := exec.Command("sh", "-c", on.line)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, env, strings.NewReader(input)
	var out, fault strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &fault
	if err := cmd.Run(); err != nil && !errors.As(err, new(*exec.ExitError)) {
		w.t.Fatal(err)
	}
	return hookSaid{out.String(), fault.String(), cmd.ProcessState.ExitCode()}
}

func (on guard) toRun(command string) string {
	call := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": map[string]string{"command": command}}
	switch on.program {
	case "agy":
		call = map[string]any{"hookEventName": "PreToolUse", "toolCall": map[string]any{"name": "run_command", "args": map[string]string{"CommandLine": command}}}
	case "pi":
		call = map[string]any{"toolName": "bash", "input": map[string]string{"command": command}}
	}
	input, _ := json.Marshal(call)
	return string(input)
}

func (w *world) passes(on guard, dir, command string) {
	w.t.Helper()
	if got := w.hook(on, dir, filepath.Dir(w.program), on.toRun(command)); got != (hookSaid{}) {
		w.t.Errorf("on %s %q is answered with %+v", on.program, command, got)
	}
}

func (w *world) denies(on guard, dir, command string) (reason string) {
	w.t.Helper()
	got := w.hook(on, dir, filepath.Dir(w.program), on.toRun(command))
	var said struct {
		HookSpecificOutput struct{ HookEventName, PermissionDecision, PermissionDecisionReason string }
		Decision, Reason   string
		Block              bool
	}
	if err := json.Unmarshal([]byte(got.out), &said); err != nil || got.code != 0 || got.fault != "" {
		w.t.Fatalf("on %s %q is answered with %+v: %v", on.program, command, got, err)
	}
	refused := false
	switch reason = said.Reason; on.program {
	case "agy":
		refused = said.Decision == "deny"
	case "pi":
		refused = said.Block
	default:
		s := said.HookSpecificOutput
		refused, reason = s.HookEventName == "PreToolUse" && s.PermissionDecision == "deny", s.PermissionDecisionReason
	}
	if !refused {
		w.t.Errorf("on %s %q is not refused: %s", on.program, command, got.out)
	}
	w.contains(reason, "press is not run", "the repositories child, factory",
		"at step code of workflow delivery", `satelle request --title "TITLE" "TEXT"`)
	return reason
}

func TestASessionWithTheInstalledHookIsRefusedWhatAnotherRepositoryOwns(t *testing.T) {
	t.Parallel()
	for program := range installedAt {
		t.Run(program, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			on := w.hooked(program)
			const owned = "cd x && press print"
			applied := w.factory
			w.factory = filepath.Join(w.stage, "fresh")
			w.must(os.Mkdir(w.factory, 0o755))
			w.git(w.factory, "init", "--quiet")
			w.ok("init")
			w.write(w.path("owns.toml"), pressOwns)
			w.passes(on, w.factory, owned)
			w.factory = applied
			w.passes(on, w.factory, owned)
			w.write(w.path("owns.toml"), pressOwns)
			w.passes(on, w.factory, owned)
			w.commit(w.factory, "Who owns what")
			w.passes(on, w.factory, owned)
			w.ok("apply")
			reason := w.denies(on, w.factory, owned)
			w.denies(on, w.stage, owned)
			w.passes(on, w.factory, "press show")
			w.passes(on, w.factory, "echo press print")
			w.write(w.path("owns.toml"), "")
			w.denies(on, w.factory, owned)
			if program != "claude" {
				if words := w.denies(w.hooked("claude"), w.factory, owned); words != reason {
					t.Errorf("a session of %s reads\n%s\nand one of claude\n%s", program, reason, words)
				}
			}
		})
	}
}

func TestGrokAsksOnceWhereTheHookOfClaudeIsThereToo(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	if of, own := w.hooked("claude"), w.hooked("grok"); of.line != own.line {
		t.Errorf("grok runs both, since they differ:\n%s\n%s", of.line, own.line)
	}
}

func TestOwnedCommandsAreRefusedWhileTheServerDoesNotAnswer(t *testing.T) {
	t.Parallel()
	w, server := newWorld(t), newCloud(t)
	w.write(w.path("owns.toml"), pressOwns)
	w.commit(w.factory, "Who owns what")
	w.ok("apply")
	line := w.hooked("claude")
	front := httptest.NewServer(server.answers)
	t.Cleanup(front.Close)
	server.names(front.URL)
	w.ok("login", front.URL)
	w.ok("join", "--as", "lead", "--no-service")
	judges := func() {
		t.Helper()
		w.denies(line, w.factory, "press print")
		w.passes(line, w.factory, "press show")
		w.passes(line, w.factory, "ls")
	}
	judges()
	front.CloseClientConnections()
	front.Close()
	judges()
}

func TestACommandGoesThroughWithTheReasonWhenItCannotBeJudged(t *testing.T) {
	t.Parallel()
	for program, code := range map[string]int{"claude": 1, "pi": 0} {
		t.Run(program, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.write(w.path("owns.toml"), pressOwns)
			w.commit(w.factory, "Who owns what")
			w.ok("apply")
			on := w.hooked(program)
			w.denies(on, w.factory, "press print")
			goesOn := func(bin, input, why string) {
				t.Helper()
				got := w.hook(on, w.factory, bin, input)
				if got.code != code || got.out != "" || !strings.Contains(got.fault, why) || strings.Count(got.fault, "\n") != 1 {
					t.Errorf("%s: it is answered with %+v", why, got)
				}
			}
			if program == "claude" {
				goesOn(filepath.Dir(w.program), "no call", "the call cannot be read")
			}
			goesOn(filepath.Dir(w.program), on.toRun("if"), "was not judged, and it goes on")
			goesOn("", on.toRun("press print"), "satelle")

			older := filepath.Join(w.stage, "older")
			w.write(filepath.Join(older, "satelle"), "#!/bin/sh\necho 'satelle COMMAND' >&2\nexit 2\n")
			w.must(os.Chmod(filepath.Join(older, "satelle"), 0o755))
			goesOn(older, on.toRun("press print"), "satelle COMMAND")

			kept, err := filepath.Glob(w.path("runtime/commits/*/owns.toml"))
			w.must(err)
			if len(kept) != 1 {
				t.Fatalf("the applied file is kept at %q", kept)
			}
			w.must(os.Remove(kept[0]))
			w.must(os.Mkdir(kept[0], 0o755))
			goesOn(filepath.Dir(w.program), on.toRun("press print"), "owns.toml")
		})
	}
}
