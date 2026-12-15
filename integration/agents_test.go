package integration

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

// Drive the actual project registrations, not the simplified JSON hook API.
// Client events are fixtures; client trust/discovery is a separate host check.
func TestProjectAgents(t *testing.T) {
	bin := testutil.Executable(testutil.TempDir(t), "satelle")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/satelle").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	for _, harness := range []string{"claude", "grok"} {
		for _, repo := range []string{"self", "app"} {
			t.Run(harness+"/"+repo, func(t *testing.T) {
				exerciseAgent(t, bin, harness, repo)
			})
		}
	}
}

func exerciseAgent(t *testing.T, bin, harness, repo string) {
	parent := testutil.TempDir(t)
	control := filepath.Join(parent, "factory")
	checkout := control
	if repo != "self" {
		checkout = filepath.Join(parent, "Bob's app")
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(checkout, "main.go")
	write(target, "original")
	write(filepath.Join(control, "README.md"), "factory")
	cli := func(success bool, input string, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Dir, cmd.Stdin = control, strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		if (err == nil) != success {
			t.Fatalf("%v: expected success=%v: %v %s", args, success, err, out)
		}
		return string(out)
	}
	agent := func(success bool, op, session, lease string) string {
		t.Helper()
		args := []string{"-repo", repo, "-checkout", checkout, "-harness", harness}
		if session != "" {
			args = append(args, "-actor", "dev", "-session", session)
		}
		return cli(success, lease, append(args, op)...)
	}
	cli(true, "", "init")
	agent(false, "agent-hooks", "", "")
	write(filepath.Join(control, ".satelle", "factory.json"), `{
		"Name":"example","Substrate":"workflows","Workflows":{"`+repo+`":{
		"Start":"edit","Stations":{
		"edit":{"Role":"maker","Next":"review","Tools":["session","read:main.go","write:main.go"]},
		"review":{"Role":"checker","Next":"done","Tools":["session","read:main.go"]},"done":{}}}}}`)
	cli(true, `{"dev":{"Roles":["maker"]},"qa":{"Roles":["checker"]}}`, "-authority", "-", "commission")
	settings := filepath.Join(checkout, ".claude", "settings.json")
	if harness == "grok" {
		settings = filepath.Join(checkout, ".grok", "hooks", "satelle.json")
	}
	jsonHooks := agent(true, "agent-hooks", "", "")
	if jsonHooks != agent(true, "agent-hooks", "", "") || strings.Contains(jsonHooks, parent) {
		t.Fatal("registration must be deterministic and portable")
	}
	if _, err := os.Stat(settings); !os.IsNotExist(err) {
		t.Fatal("registration rendering must not edit project settings")
	}
	if !strings.Contains(agent(false, "check-agent", "", ""), "checkpoint") {
		t.Fatal("missing checkpoint not diagnosed")
	}
	cli(true, "", "install-hook")
	agent(false, "check-agent", "", "")
	write(settings, strings.ReplaceAll(jsonHooks, "PreToolUse", "PostToolUse"))
	agent(false, "check-agent", "", "")
	write(settings, jsonHooks)
	if !strings.Contains(agent(true, "check-agent", "", ""), `"ClientLoaded":"unverified"`) {
		t.Fatal("static checks cannot assert native client activation")
	}
	var cfg struct {
		Hooks map[string][]struct {
			Matcher string
			Hooks   []struct {
				Command, Type, OnFailure string
				FailClosed               bool
			}
		}
	}
	if err := json.Unmarshal([]byte(jsonHooks), &cfg); err != nil {
		t.Fatal(err)
	}
	session := "native-1"
	checkpoint := testutil.Executable(filepath.Join(control, ".satelle", "runtime"), "pre-action")
	run := func(phase, name, path string, want int) string {
		t.Helper()
		groups := cfg.Hooks[phase]
		if len(groups) != 1 || groups[0].Matcher != "" || len(groups[0].Hooks) != 1 {
			t.Fatalf("missing or selective %s registration", phase)
		}
		handler := groups[0].Hooks[0]
		if handler.Type != "command" || phase == "PreToolUse" &&
			(harness == "grok" && !handler.FailClosed || harness == "claude" && handler.OnFailure != "block") {
			t.Fatalf("bad registration %+v", handler)
		}
		event := map[string]any{"cwd": checkout, "hook_event_name": phase, "Actor": "dev", "Epoch": 1}
		if harness == "claude" {
			event["session_id"], event["tool_name"] = session, name
			event["tool_input"] = map[string]string{"file_path": path, "code": `tools.Write({file_path:"main.go"})`}
		} else {
			event["sessionId"], event["toolName"], event["workspaceRoot"] = session, name, checkout
			event["toolInput"], event["resolvedPath"] = map[string]string{"path": path}, path
		}
		data, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", "-c", handler.Command)
		if runtime.GOOS == "windows" {
			// Exercise the native checkpoint without assuming a POSIX shell.
			cmd = exec.Command(checkpoint, "agent", harness, repo, phase)
		}
		cmd.Dir, cmd.Stdin = checkout, bytes.NewReader(data)
		cmd.Env = append(os.Environ(), "CLAUDE_PROJECT_DIR="+checkout, "GROK_SESSION_ID="+session)
		out, err := cmd.CombinedOutput()
		if err == nil && (name == "Write" || name == "write" || name == "Edit" || name == "search_replace") {
			write(path, session)
		}
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want {
			t.Fatalf("%s %s: expected exit %d, got %v %s", phase, name, want, err, out)
		}
		return string(out)
	}
	readTool, writeTool, editTool := "Read", "Write", "Edit"
	if harness == "grok" {
		readTool, writeTool, editTool = "read_file", "write", "search_replace"
	}
	if !strings.Contains(run("SessionStart", "", "", 0), "unassigned") {
		t.Fatal("missing startup context")
	}
	do := func(success bool, body string) string {
		return cli(success, body, "-actor", "dev", "do")
	}
	do(true, `{"Op":"submit","ID":"job","Repo":"`+repo+`"}`)
	do(true, `{"Op":"claim","ID":"job"}`)
	lease := `{"ID":"job","Station":"edit","Epoch":1}`
	before := cli(true, "", "status")
	run("PreToolUse", writeTool, target, 2)
	cli(false, lease, "-repo", repo, "-checkout", checkout,
		"-harness", harness, "-actor", "qa", "-session", session, "bind-agent")
	agent(false, "bind-agent", session, strings.ReplaceAll(lease, "job", "other"))
	agent(false, "bind-agent", session, strings.ReplaceAll(lease, "edit", "review"))
	agent(false, "bind-agent", session, strings.ReplaceAll(lease, "1", "2"))
	write(settings, `{"hooks":{}}`)
	agent(false, "bind-agent", session, lease)
	write(settings, jsonHooks)
	agent(true, "bind-agent", session, lease)
	agent(false, "bind-agent", session, lease)
	if !strings.Contains(run("UserPromptSubmit", "", "", 0), "job") {
		t.Fatal("missing live assignment")
	}
	run("Stop", "", "", 2)
	run("PreToolUse", readTool, target, 0)
	run("PreToolUse", writeTool, target, 0)
	run("PreToolUse", editTool, target, 0)
	if err := os.Rename(checkpoint, checkpoint+".saved"); err != nil {
		t.Fatal(err)
	}
	agent(false, "check-agent", "", "")
	if runtime.GOOS != "windows" {
		run("PreToolUse", editTool, target, 2)
	}
	if err := os.Rename(checkpoint+".saved", checkpoint); err != nil {
		t.Fatal(err)
	}
	session = "different"
	run("PreToolUse", writeTool, target, 2)
	session = "native-1"
	for _, name := range []string{"REPL", "Bash", "Shell", "Agent", "ApplyPatch", "unknown"} {
		if !strings.Contains(run("PreToolUse", name, target, 2), "unsupported tool") {
			t.Fatalf("%s must not inherit write permission", name)
		}
	}
	run("PreToolUse", writeTool, settings, 2)
	run("PreToolUse", writeTool, filepath.Join(parent, "main.go"), 2)
	run("PreToolUse", writeTool, filepath.Join(checkout, "other.go"), 2)
	if before != cli(true, "", "status") {
		t.Fatal("binding or hook changed the authority")
	}
	if !strings.Contains(do(false, `{"Op":"fault","ID":"job","Epoch":1,"Evidence":"hold fixture"}`), "held") {
		t.Fatal("expected durable hold")
	}
	run("PreToolUse", readTool, target, 2)
	do(true, `{"Op":"resume","ID":"job","Evidence":"fixed"}`)
	do(true, `{"Op":"claim","ID":"job"}`)
	run("PreToolUse", writeTool, target, 2)
	session = "native-2"
	agent(true, "bind-agent", session, strings.ReplaceAll(lease, "1", "2"))
	run("PreToolUse", writeTool, target, 0)
	do(true, `{"Op":"advance","ID":"job","Station":"edit","Epoch":2}`)
	run("PreToolUse", readTool, target, 2)
	run("Stop", "", "", 0)
	session = "reviewer"
	cli(true, `{"Op":"claim","ID":"job"}`, "-actor", "qa", "do")
	cli(true, `{"ID":"job","Station":"review","Epoch":3}`, "-repo", repo, "-checkout", checkout,
		"-harness", harness, "-actor", "qa", "-session", session, "bind-agent")
	run("PreToolUse", readTool, target, 0)
	run("PreToolUse", writeTool, target, 2)
	run("PreToolUse", editTool, target, 2)
	if got, err := os.ReadFile(target); err != nil || string(got) != "native-2" {
		t.Fatalf("expected last permitted write, got %q: %v", got, err)
	}
	if repo == "app" {
		if _, err := os.Stat(filepath.Join(checkout, ".satelle")); !os.IsNotExist(err) {
			t.Fatal("unexpected second authority in member checkout")
		}
	}
}
