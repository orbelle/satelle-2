package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// AC4: a 1.x satelle.toml ([workflows], [hook], [board], [repo], no name)
// is recognised with the 1.x hook files beside it; a Satelle 2 one is not.
func TestFindLegacy(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, ".satelle")
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".satelle/satelle.toml", "name = \"fac\"\nmode = \"observe\"\n[members.self]\norigin = \"x\"\n")
	write(".claude/settings.json", `{"hooks":{"Stop":[{"hooks":[{"command":"satelle hook stopcheck --harness claude"}]}]}}`)
	if l := findLegacy(project, "init"); l != nil {
		t.Fatalf("a Satelle 2 satelle.toml taken for 1.x: %v", l)
	}
	write(".satelle/satelle.toml", "[workflows]\ndefault = \"delivery\"\n\n[repo]\norigin = \"x\"\n")
	write(".grok/hooks/satelle.json", `"satelle hook context --harness grok"`)
	write(".cursor/hooks.json", `"satelle hook gate --harness cursor"`)
	write(".agents/hooks.json", `"satelle hook prompt --harness agy"`)
	write(".agents/other.json", `"hook-v2 claude Stop"`)
	l := findLegacy(project, "factory setup")
	if l == nil {
		t.Fatal("a 1.x satelle.toml was not recognised")
	}
	want := []string{".satelle/", ".claude/settings.json", ".grok/hooks/satelle.json", ".cursor/hooks.json", ".agents/hooks.json"}
	if strings.Join(l.files, " ") != strings.Join(want, " ") {
		t.Fatalf("files %q, want %q", l.files, want)
	}
	msg := l.Error()
	for _, w := range append(want, "Satelle 1.x install", "factory setup made no changes", "archived or removed") {
		if !strings.Contains(msg, w) {
			t.Errorf("message lacks %q:\n%s", w, msg)
		}
	}
	// init refuses (exit 2) and writes nothing.
	before := listTree(t, root)
	if err := initProject(root); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "Satelle 1.x install") {
		t.Fatalf("init in a 1.x install: %v", err)
	}
	if after := listTree(t, root); after != before {
		t.Fatal("init changed a 1.x install")
	}
	// A TOML file with none of the 1.x tables is not 1.x either.
	write(".satelle/satelle.toml", "mode = \"observe\"\n")
	if findLegacy(project, "init") != nil {
		t.Fatal("a satelle.toml without 1.x tables taken for 1.x")
	}
}

// satelleOnPath puts a satelle on PATH that prints version.
func satelleOnPath(t *testing.T, version string) string {
	t.Helper()
	bin := t.TempDir()
	path := filepath.Join(bin, "satelle")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho '"+version+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	return path
}

// AC5: with a 1.x satelle first on PATH, the binary check warns, naming the
// unpinned hooks and the check gates that run satelle and what pins each;
// pinned hooks drop out; a Satelle 2 binary passes.
func TestBinaryCheck(t *testing.T) {
	control := t.TempDir()
	if err := os.MkdirAll(filepath.Join(control, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(control, ".claude", "settings.json"), []byte(`{"command":"... hook-v2 claude Stop"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p := &policy.Policy{}
	p.Members = map[string]kernel.Member{"self": {Commands: map[string]string{"validate": "satelle validate --rev HEAD", "test": "go test ./..."}}}
	h := &factoryHost{control: control, decl: p}

	old := satelleOnPath(t, "satelle 1.42.0")
	c := h.binaryCheck()
	if c.Check != "binary" || c.Status != statusWarn || !strings.Contains(c.Detail, old) || !strings.Contains(c.Detail, "Satelle 1.x") ||
		!strings.Contains(c.Detail, "harness hooks") || !strings.Contains(c.Detail, "members.self.commands.validate") || strings.Contains(c.Detail, "commands.test") ||
		!strings.Contains(c.Fix, "satelle install --harness claude --binary ") || !strings.Contains(c.Fix, "absolute path") {
		t.Fatalf("1.x on PATH: %+v", c)
	}
	// A pin takes the hooks out of the list.
	pin := hook.PinFile(control)
	if err := os.MkdirAll(filepath.Dir(pin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pin, []byte("/opt/satelle-2/satelle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if c := h.binaryCheck(); c.Status != statusWarn || strings.Contains(c.Detail, "harness hooks") || !strings.Contains(c.Detail, "check gates") {
		t.Fatalf("pinned hooks: %+v", c)
	}
	satelleOnPath(t, "satelle 2.3.0 (schema 3)")
	if c := h.binaryCheck(); c.Status != statusPass {
		t.Fatalf("Satelle 2 on PATH: %+v", c)
	}
}

func TestRunsSatelle(t *testing.T) {
	for cmd, want := range map[string]bool{
		"satelle validate --rev HEAD":         true,
		"make lint && satelle validate":       true,
		"/opt/s2/satelle validate":            false,
		"go test ./... # satelle-free":        false,
		"sh {scripts}/land.sh satelle-server": false,
	} {
		if got := runsSatelle(cmd); got != want {
			t.Errorf("runsSatelle(%q) = %v, want %v", cmd, got, want)
		}
	}
}

// AC6: help start and docs/RUN.md describe the first-host path and the move
// from a 1.x install, with the commands in the order they are run.
func TestFirstHostDocumented(t *testing.T) {
	topic, ok := help.Lookup("start")
	if !ok {
		t.Fatal("no start topic")
	}
	run, err := os.ReadFile(filepath.Join("..", "..", "docs", "RUN.md"))
	if err != nil {
		t.Fatal(err)
	}
	inOrder := func(doc, name, from string, steps ...string) {
		t.Helper()
		start := strings.Index(doc, from)
		if start < 0 {
			t.Fatalf("%s has no %q", name, from)
		}
		at := start
		for _, step := range steps {
			i := strings.Index(doc[at:], step)
			if i < 0 {
				t.Fatalf("%s: %q is missing after %q, or out of order", name, step, doc[start:at])
			}
			at += i + len(step)
		}
	}
	first := []string{"[principals.claude]", "kind = \"agent\"", "roles = [\"developer\"]", "git clone", "satelle validate --rev HEAD", "satelle factory setup", "satelle factory doctor",
		"git identity", "run_by", "pushes to the control branch", "already done", "satelle init --first-ledger"}
	move := []string{"satelle factory doctor", "mv .satelle", ".grok/hooks/satelle.json", ".claude/settings.json", "Satelle 2 substrate", "satelle factory setup"}
	inOrder(topic.Body, "help start", "FIRST HOST", first...)
	inOrder(topic.Body, "help start", "MOVING FROM SATELLE 1.x", move...)
	inOrder(string(run), "docs/RUN.md", "## Start the first host", first...)
	inOrder(string(run), "docs/RUN.md", "## Move from a Satelle 1.x install", move...)
}
