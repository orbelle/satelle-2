package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestIndividualFileTools(t *testing.T) {
	root := testutil.TempDir(t)
	target := filepath.Join(root, "main.go")
	if err := os.WriteFile(target, []byte("package main"), 0600); err != nil {
		t.Fatal(err)
	}
	event := agentEvent{Cwd: root, GrokTool: "StrReplace", GrokInput: fileInput{Path: "main.go"}, Resolved: target}
	if got, err := event.fileTool("grok"); err != nil || got != "write:main.go" {
		t.Fatalf("single-file edit: %q, %v", got, err)
	}
	deny := func(e agentEvent) {
		t.Helper()
		if got, err := e.fileTool("grok"); err == nil {
			t.Fatalf("unexpected grant %q for %+v", got, e)
		}
	}
	bad := event
	bad.GrokInput.FilePath = "other.go"
	deny(bad)
	bad = event
	bad.Resolved = filepath.Join(root, "other.go")
	deny(bad)
	bad = event
	bad.Truncated = true
	deny(bad)
	bad = event
	bad.Resolved = ""
	for _, path := range []string{"", ".", "../other", "x/../main.go", ".git/config", ".satelle/runtime/state.json",
		".grok/hooks/satelle.json", ".claude/settings.json", "main.go:extra", "main.go/other"} {
		bad.GrokInput.Path = filepath.FromSlash(path)
		deny(bad)
	}
	bad.GrokInput.Path = "missing"
	bad.GrokTool = "read_file"
	deny(bad)
	if err := os.Link(target, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	deny(event)
	if runtime.GOOS != "windows" {
		// Windows developer mode is not a prerequisite for these tests.
		if err := os.Symlink(testutil.TempDir(t), filepath.Join(root, "linked")); err != nil {
			t.Fatal(err)
		}
		bad.GrokTool, bad.GrokInput.Path = "write", "linked/new.go"
		deny(bad)
	}
}
