package main

import (
	"bytes"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func TestTheListSaysEachBehaviourInWordsUnderItsArea(t *testing.T) {
	t.Parallel()
	tree := fstest.MapFS{
		"engine/a_test.go":            {Data: []byte("package engine\nfunc TestAC1AC3AStoryWaitsForAnAIClient(t int) {}\nfunc TestMain(m int) {}\nfunc helper() {}\n")},
		"ledger/a_test.go":            {Data: []byte("package ledger\nfunc TestReleaseAC5SatelleExitsWith75(t int) {}\n")},
		"engine/testdata/a_test.go":   {Data: []byte("package x\nfunc TestNothingOfThis(t int) {}\n")},
		"internal/testutil/a_test.go": {Data: []byte("package testutil\nfunc TestTheHelperOfATest(t int) {}\n")},
		"integration/env_test.go":     {Data: []byte("package integration\nfunc TestTheHarnessItself(t int) {}\n")},
		"integration/story_test.go":   {Data: []byte("package integration\nfunc TestAPersonRaisesAStoryAC6(t int) {}\n")},
		"host/a_test.go":              {Data: []byte("package host_test\nfunc TestAMachineServesItsFactory(t int) {}\n")},
		"host/factory/a_test.go":      {Data: []byte("package factory_test\nfunc TestAFactoryIsFoundFromBelow(t int) {}\n")},
		"host/lead/a_test.go":         {Data: []byte("package lead_test\nfunc TestAnotherMachineTakesTheLead(t int) {}\n")},
		"host/share/a_test.go":        {Data: []byte("package share_test\nfunc TestAMachineGetsItsShare(t int) {}\n")},
		"host/work/a_test.go":         {Data: []byte("package work_test\nfunc TestAStepRunsInItsWorktree(t int) {}\n")},
		"engine/main.go":              {Data: []byte("package engine\nfunc TestIsNoTest() {}\n")},
	}
	var out bytes.Buffer
	if err := list(&out, tree); err != nil {
		t.Fatal(err)
	}
	var full []string
	for _, block := range strings.Split(strings.TrimSpace(out.String()), "\n\n") {
		if strings.Contains(block, "\n") {
			full = append(full, block)
		}
	}
	want := []string{"Workflows and stories\n  A story waits for an AI client", "Machines and agents\n  A factory is found from below\n  A machine gets its share\n  A machine serves its factory\n  A step runs in its worktree\n  Another machine takes the lead", "The ledger\n  Release Satelle exits with 75", "Whole paths, from the first command to the result\n  A person raises a story"}
	if !slices.Equal(full, want) {
		t.Errorf("the list is\n%s", out.String())
	}
}

func TestEveryPackageWithTestsHasAnArea(t *testing.T) {
	t.Parallel()
	if err := list(io.Discard, os.DirFS("../..")); err != nil {
		t.Error(err)
	}
	if err := list(io.Discard, fstest.MapFS{"paint/a_test.go": {Data: []byte("package paint\nfunc TestARoomIsPainted(t int) {}\n")}}); err == nil {
		t.Error("a package in no area is not reported")
	}
	for _, name := range slices.Concat(apart, func() (dirs []string) {
		for _, a := range areas {
			dirs = append(dirs, a.dirs...)
		}
		return dirs
	}()) {
		if _, err := os.Stat(path.Join("../..", name)); err != nil {
			t.Error(err)
		}
	}
}

func TestEveryBehaviourIsSaidInAtLeastFourWords(t *testing.T) {
	t.Parallel()
	found, err := behaviours(os.DirFS("../.."))
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range areas {
		if len(found[a.name]) == 0 {
			t.Errorf("%s has no behaviour", a.name)
		}
		for _, said := range found[a.name] {
			if len(strings.Fields(said)) < 4 {
				t.Errorf("%s: %q is no statement of a behaviour", a.name, said)
			}
		}
	}
}
