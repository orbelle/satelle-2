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

func (w *world) hooked() (line string) {
	w.t.Helper()
	w.contains(w.ok("claude", "install", "owns"), filepath.Join(w.factory, ".claude/settings.json"), "commit that file")
	w.contains(w.ok("claude", "install", "owns"), "nothing to change")
	groups := w.harness(w.factory).Hooks["PreToolUse"]
	if len(groups) != 1 || groups[0].Matcher == nil || *groups[0].Matcher != "Bash|Monitor" || len(groups[0].Hooks) != 1 || groups[0].Hooks[0].Type != "command" {
		w.t.Fatalf("before a command run %+v", groups)
	}
	return groups[0].Hooks[0].Command
}

func (w *world) hook(line, dir, bin, input string) hookSaid {
	w.t.Helper()
	env := append(slices.Clone(w.env), "CLAUDECODE=1", "CLAUDE_PROJECT_DIR="+w.factory)
	i := slices.IndexFunc(env, func(e string) bool { return strings.HasPrefix(e, "PATH=") })
	env[i] = "PATH=" + bin + ":" + strings.TrimPrefix(env[i], "PATH=")
	cmd := exec.Command("sh", "-c", line)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, env, strings.NewReader(input)
	var out, fault strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &fault
	if err := cmd.Run(); err != nil && !errors.As(err, new(*exec.ExitError)) {
		w.t.Fatal(err)
	}
	return hookSaid{out.String(), fault.String(), cmd.ProcessState.ExitCode()}
}

func toRun(command string) string {
	input, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": map[string]string{"command": command}})
	return string(input)
}

func (w *world) passes(line, dir, command string) {
	w.t.Helper()
	if got := w.hook(line, dir, filepath.Dir(w.program), toRun(command)); got != (hookSaid{}) {
		w.t.Errorf("%q is answered with %+v", command, got)
	}
}

func (w *world) denies(line, dir, command string) {
	w.t.Helper()
	got := w.hook(line, dir, filepath.Dir(w.program), toRun(command))
	var said struct {
		HookSpecificOutput struct{ HookEventName, PermissionDecision, PermissionDecisionReason string }
	}
	if err := json.Unmarshal([]byte(got.out), &said); err != nil || got.code != 0 || got.fault != "" {
		w.t.Fatalf("%q is answered with %+v: %v", command, got, err)
	}
	if s := said.HookSpecificOutput; s.HookEventName != "PreToolUse" || s.PermissionDecision != "deny" {
		w.t.Errorf("%q is not refused: %+v", command, s)
	}
	w.contains(said.HookSpecificOutput.PermissionDecisionReason, "press is not run", "the repositories child, factory",
		"at step code of workflow delivery", `satelle request --title "TITLE" "TEXT"`)
}

func TestASessionWithTheInstalledHookIsRefusedWhatAnotherRepositoryOwns(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	line := w.hooked()
	const owned = "cd x && press print"
	applied := w.factory
	w.factory = filepath.Join(w.stage, "fresh")
	w.must(os.Mkdir(w.factory, 0o755))
	w.git(w.factory, "init", "--quiet")
	w.ok("init")
	w.write(w.path("owns.toml"), pressOwns)
	w.passes(line, w.factory, owned)
	w.factory = applied
	w.passes(line, w.factory, owned)
	w.write(w.path("owns.toml"), pressOwns)
	w.passes(line, w.factory, owned)
	w.commit(w.factory, "Who owns what")
	w.passes(line, w.factory, owned)
	w.ok("apply")
	w.denies(line, w.factory, owned)
	w.denies(line, w.stage, owned)
	w.passes(line, w.factory, "press show")
	w.passes(line, w.factory, "echo press print")
	w.write(w.path("owns.toml"), "")
	w.denies(line, w.factory, owned)
}

func TestOwnedCommandsAreRefusedWhileTheServerDoesNotAnswer(t *testing.T) {
	t.Parallel()
	w, server := newWorld(t), newCloud(t)
	w.write(w.path("owns.toml"), pressOwns)
	w.commit(w.factory, "Who owns what")
	w.ok("apply")
	line := w.hooked()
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
	w := newWorld(t)
	w.write(w.path("owns.toml"), pressOwns)
	w.commit(w.factory, "Who owns what")
	w.ok("apply")
	line := w.hooked()
	w.denies(line, w.factory, "press print")
	goesOn := func(bin, input, why string) {
		t.Helper()
		got := w.hook(line, w.factory, bin, input)
		if got.code != 1 || got.out != "" || !strings.Contains(got.fault, why) || strings.Count(got.fault, "\n") != 1 {
			t.Errorf("%s: it is answered with %+v", why, got)
		}
	}
	goesOn(filepath.Dir(w.program), "no call", "the call cannot be read")
	goesOn(filepath.Dir(w.program), toRun("if"), "was not judged, and it goes on")

	older := filepath.Join(w.stage, "older")
	w.write(filepath.Join(older, "satelle"), "#!/bin/sh\necho 'satelle COMMAND' >&2\nexit 2\n")
	w.must(os.Chmod(filepath.Join(older, "satelle"), 0o755))
	goesOn(older, toRun("press print"), "satelle COMMAND")

	kept, err := filepath.Glob(w.path("runtime/commits/*/owns.toml"))
	w.must(err)
	if len(kept) != 1 {
		t.Fatalf("the applied file is kept at %q", kept)
	}
	w.must(os.Remove(kept[0]))
	w.must(os.Mkdir(kept[0], 0o755))
	goesOn(filepath.Dir(w.program), toRun("press print"), "owns.toml")
}
