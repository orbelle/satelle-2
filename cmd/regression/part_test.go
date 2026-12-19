package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func writeModule(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestAC2PartsSplitTheIntegrationTestsSoEachRunsOnceAndPartOneHoldsEveryOtherPackage(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod":             "module example.com/m\n\ngo 1.22\n",
		"a/a.go":             "package a\n",
		"b/c/c.go":           "package c\n",
		"integration/doc.go": "package integration\n",
		"integration/one_test.go": `package integration

import "testing"

func TestMain(m *testing.M) { m.Run() }

func TestAlpha(t *testing.T) {}

func TestBeta(tt *testing.T) {}

func Testhelper(t *testing.T) {}

func Test(t *testing.T) {}

func TestBench(b *testing.B) {}
`,
		"integration/two_test.go": `package integration_test

import "testing"

type suite struct{}

func (suite) TestMethod(t *testing.T) {}

func TestGamma(t *testing.T) {}

func TestDelta_Two(t *testing.T) {}
`,
	})
	names, err := IntegrationTests(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(names, " "); got != "Test TestAlpha TestBeta TestDelta_Two TestGamma" {
		t.Fatalf("AC2: the integration tests are %q", got)
	}
	first, err := PartArgs(root, 1, 3)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(first, " ") != "example.com/m/a example.com/m/b/c" {
		t.Errorf("AC2: part 1 is %q, want every package but the integration package", first)
	}
	runs := map[string]int{}
	for part := 2; part <= 3; part++ {
		args, err := PartArgs(root, part, 3)
		if err != nil {
			t.Fatal(err)
		}
		if len(args) != 3 || args[0] != "-run" || args[2] != "./integration" {
			t.Fatalf("AC2: part %d is %q", part, args)
		}
		pattern := regexp.MustCompile(args[1])
		for _, name := range append(names, "TestAlphaBeta", "XTestAlpha") {
			if pattern.MatchString(name) {
				runs[name]++
			}
		}
	}
	for _, name := range names {
		if runs[name] != 1 {
			t.Errorf("AC2: %s runs in %d parts, want 1", name, runs[name])
		}
	}
	if runs["TestAlphaBeta"] != 0 || runs["XTestAlpha"] != 0 {
		t.Errorf("AC2: a part's pattern matches a test it does not name: %v", runs)
	}
}

func TestAC2PartRefusesAPartOutsideItsCountAndAnEmptyIntegrationPackage(t *testing.T) {
	root := writeModule(t, map[string]string{
		"go.mod":                "module example.com/m\n\ngo 1.22\n",
		"a/a.go":                "package a\n",
		"integration/x_test.go": "package integration\n",
	})
	for _, c := range [][2]int{{0, 4}, {5, 4}, {1, 1}, {2, 4}} {
		if _, err := PartArgs(root, c[0], c[1]); err == nil {
			t.Errorf("AC2: part %d of %d was not refused", c[0], c[1])
		}
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"part", "-root", root, "-part", "1", "-of", "4"}, &stdout, &stderr); code != 0 || stdout.String() != "example.com/m/a\n" {
		t.Errorf("AC2: regression part printed %q and exited %d: %s", stdout.String(), code, stderr.String())
	}
}

func TestAC4TheNightlyRunsVetAndTheSuitesPartsAtOnceWithTheIntegrationPackageInThree(t *testing.T) {
	wf := workflow(t, "regression.yml")
	for _, job := range []string{"  vet:", "  suite:"} {
		if needs := regexp.MustCompile(`(?m)^    needs: (.*)$`).FindStringSubmatch(section(t, wf, job)); needs == nil || needs[1] != "commit" {
			t.Errorf("AC4: the %s job waits on %v, want only the commit check", strings.TrimSpace(job), needs)
		}
	}
	requireAll(t, "AC4", "the suite job", section(t, wf, "  suite:"), "fail-fast: false", "part: [1, 2, 3, 4]", "-of 4")
	parts := map[string]bool{}
	for part := 2; part <= 4; part++ {
		args, err := PartArgs(filepath.Join("..", ".."), part, 4)
		if err != nil {
			t.Fatal(err)
		}
		parts[args[1]] = true
	}
	if len(parts) != 3 {
		t.Errorf("AC4: the integration package is not split in three distinct parts: %d", len(parts))
	}
}
