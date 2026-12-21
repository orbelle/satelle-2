package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var raceSetting = regexp.MustCompile(`(^|[^-\w])-race\b|GORACE|GOFLAGS=[^\n]*race`)

func raceFreeScanned(path string) bool {
	slash := filepath.ToSlash(path)
	switch {
	case strings.HasPrefix(slash, ".github/workflows/"), slash == "Makefile", slash == "README.md":
		return true
	case strings.HasSuffix(slash, ".sh"), strings.HasSuffix(slash, ".toml"):
		return true
	case strings.HasPrefix(slash, "docs/") && strings.HasSuffix(slash, ".md"):
		return true
	case strings.HasPrefix(slash, "help/topics/"):
		return true
	case strings.HasPrefix(slash, "internal/testutil/"):
		return true
	case strings.HasPrefix(slash, "integration/") && strings.HasSuffix(slash, ".go") && !strings.Contains(slash, "/testdata/"):
		return regexp.MustCompile(`(env|helpers?|fixture_env)_test\.go$`).MatchString(slash)
	}
	return false
}

func TestAC1NoWorkflowScriptTestHelperOrBuildConstraintUsesTheRaceDetector(t *testing.T) {
	root := filepath.Join("..", "..")
	scanned := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			if name := d.Name(); rel != "." && (strings.HasPrefix(name, ".") && name != ".github" || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		isGo := strings.HasSuffix(rel, ".go")
		if !isGo && !raceFreeScanned(rel) {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if raceFreeScanned(rel) {
			scanned++
			for i, line := range strings.Split(string(raw), "\n") {
				if raceSetting.MatchString(line) {
					t.Errorf("AC1: %s:%d sets the race detector: %s", rel, i+1, strings.TrimSpace(line))
				}
			}
		}
		if isGo {
			for i, line := range strings.Split(string(raw), "\n") {
				if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "//go:build") && strings.Contains(trimmed, "race") {
					t.Errorf("AC1: %s:%d has a race build constraint: %s", rel, i+1, trimmed)
				}
				if strings.HasPrefix(line, "package ") {
					break
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned < 5 {
		t.Fatalf("AC1: only %d workflows, scripts and test helpers were searched", scanned)
	}
}

func TestAC1RaceSettingMatchesEveryFormItIsSearchedFor(t *testing.T) {
	for _, line := range []string{"go test -race ./...", "GOFLAGS=-race", "GOFLAGS='-count=1 -race'", `os.Setenv("GORACE", "x")`, "-race"} {
		if !raceSetting.MatchString(line) {
			t.Errorf("AC1: %q is not found", line)
		}
	}
	for _, line := range []string{"go test -count=1 ./...", "the race run took 96 seconds", "a data race was reported", "--trace"} {
		if raceSetting.MatchString(line) {
			t.Errorf("AC1: %q is found", line)
		}
	}
}
