package main

import (
	"os"
	"path/filepath"
	"testing"
)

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
