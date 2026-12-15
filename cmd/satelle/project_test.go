package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A Satelle 1.x-style machine directory above (many entries, no satelle.toml) is
// not an install: init below it works, discovery skips it, and a message that
// does list a directory's contents shows five names and a count.
func TestAncestorWithoutSettingsIsNotAnInstall(t *testing.T) {
	home := t.TempDir()
	old := filepath.Join(home, ".satelle")
	for i := 0; i < 300; i++ {
		if err := os.MkdirAll(filepath.Join(old, fmt.Sprintf("factory-%03d", i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	work := filepath.Join(home, "work", "repo")
	if err := os.MkdirAll(work, 0700); err != nil {
		t.Fatal(err)
	}
	if p, err := findProject(work); err != nil || p != "" {
		t.Fatalf("discovered the 1.x directory as a project: %q %v", p, err)
	}
	if err := initProject(work); err != nil {
		t.Fatalf("init refused below a 1.x directory: %v", err)
	}
	if p, _ := findProject(work); p != filepath.Join(work, ".satelle") {
		t.Fatalf("project %q", p)
	}
	// A real install above still stops init, and refusals list at most five names.
	sub := filepath.Join(work, "sub")
	os.MkdirAll(sub, 0700)
	if err := initProject(sub); err == nil || !strings.Contains(err.Error(), "already initialised") {
		t.Fatalf("a real install above must still refuse: %v", err)
	}
	here := filepath.Join(home, "elsewhere")
	for i := 0; i < 12; i++ {
		os.MkdirAll(filepath.Join(here, ".satelle", fmt.Sprintf("entry-%02d", i)), 0700)
	}
	err := initProject(here)
	if err == nil || strings.Count(err.Error(), "entry-") != 5 || !strings.Contains(err.Error(), "and 7 more (12 entries)") {
		t.Fatalf("listing not capped: %v", err)
	}
}

func TestProjectWithoutRuntimeNeverInheritsOrCreatesState(t *testing.T) {
	root := t.TempDir()
	if err := initProject(root); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(root, "nested")
	project := filepath.Join(nested, ".satelle")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(nested)
	for _, name := range []string{"satelle.toml", "factory.json"} {
		path := filepath.Join(project, name)
		if err := os.WriteFile(path, []byte("untouched"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := initProject(nested); err == nil {
			t.Fatal("reinitialised an existing checkout")
		}
		if _, _, err := projectPaths("report"); err == nil {
			t.Fatal("borrowed parent authority")
		}
		if entries, err := os.ReadDir(project); err != nil || len(entries) != 1 {
			t.Fatalf("unexpected files: %v %v", entries, err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != "untouched" {
			t.Fatalf("changed %s: %s %v", name, got, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWorktreeBoundaryAndLinkedRuntime(t *testing.T) {
	root := t.TempDir()
	if err := initProject(root); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(root, "worktree")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, ".git"), []byte("gitdir: elsewhere"), 0600); err != nil {
		t.Fatal(err)
	}
	if path, err := findProject(child); err != nil || path != "" {
		t.Fatalf("crossed worktree boundary: %s %v", path, err)
	}
	project := filepath.Join(child, ".satelle")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, ".satelle", "runtime"), filepath.Join(project, "runtime")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(child)
	if _, _, err := projectPaths("status"); err == nil {
		t.Fatal("followed linked authority")
	}
}
