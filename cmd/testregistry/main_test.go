package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func generateIn(t *testing.T, root string) string {
	t.Helper()
	var out bytes.Buffer
	if err := run([]string{"-root", root}, &out); err != nil {
		t.Fatalf("generator: %v\n%s", err, out.String())
	}
	return readFile(t, filepath.Join(root, registryFile))
}

const fixtureModule = "module example.com/fixture\n\ngo 1.25\n"

func fixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"go.mod": fixtureModule,
		"root_test.go": `package fixture

import "testing"

func TestRoot(t *testing.T) {}
func TestMain(m *testing.M) {}
func Testing(t *testing.T) {}
func helper(t *testing.T) {}
func BenchmarkRoot(b *testing.B) {}
`,
		"alpha/a_test.go": `package alpha

import "testing"

func TestAC1AlphaDoesItsThing(t *testing.T) {}
func TestAlphaImplementation(t *testing.T) {}
func Test(t *testing.T) {}
`,
		"alpha/a_external_test.go": `package alpha_test

import "testing"

func TestAlphaFromOutside(t *testing.T) {}
`,
		"alpha/testdata/ignored_test.go": "package ignored\n\nimport \"testing\"\n\nfunc TestIgnored(t *testing.T) {}\n",
		"nested/go.mod":                  "module example.com/nested\n\ngo 1.25\n",
		"nested/n_test.go":               "package nested\n\nimport \"testing\"\n\nfunc TestOtherModule(t *testing.T) {}\n",
		"docs/SPEC.md": `# Spec

## Kernel

- Given one, then one.
- Given two, then two.

## Durable workers

- Given a worker, then it works.
`,
	})
	return root
}

func TestAC1TheRegistryListsEveryTestOnceWithPackageNameClassAndReference(t *testing.T) {
	root := fixture(t)
	writeFiles(t, root, map[string]string{registryFile: header + "\n" +
		"./alpha\tTestAC1AlphaDoesItsThing\trequirement\tsto_5085d2e0 AC1\n" +
		"./alpha\tTestAlphaImplementation\timplementation\t\n" +
		".\tTestRoot\trequirement\tSPEC Durable workers 1\n"})
	got := generateIn(t, root)
	want := header + "\n" +
		".\tTestRoot\trequirement\tSPEC Durable workers 1\n" +
		"./alpha\tTest\tunclassified\t\n" +
		"./alpha\tTestAC1AlphaDoesItsThing\trequirement\tsto_5085d2e0 AC1\n" +
		"./alpha\tTestAlphaFromOutside\tunclassified\t\n" +
		"./alpha\tTestAlphaImplementation\timplementation\t\n"
	if got != want {
		t.Fatalf("registry:\n%s\nwant:\n%s", got, want)
	}
	if again := generateIn(t, root); again != got {
		t.Fatalf("a second run changed the registry:\n%s", again)
	}
}

func TestAC1TheGeneratorRefusesARowWithoutAValidClassOrReference(t *testing.T) {
	for _, bad := range []string{
		"./alpha\tTest\trequired\t\n",
		"./alpha\tTest\trequirement\t\n",
		"./alpha\tTest\trequirement\tstory 12 criterion 1\n",
		"./alpha\tTest\timplementation\tSPEC Kernel 1\n",
		"./alpha\tTest\tunclassified\n",
		"./alpha\tTest\tunclassified\t\n./alpha\tTest\timplementation\t\n",
	} {
		root := fixture(t)
		writeFiles(t, root, map[string]string{registryFile: header + "\n" + bad})
		var out bytes.Buffer
		err := run([]string{"-root", root}, &out)
		if err == nil || !strings.Contains(err.Error(), "line ") {
			t.Fatalf("row %q: err = %v, want a refusal naming the line", bad, err)
		}
	}
}

func TestAC2NewTestsAreUnclassifiedRemovedTestsLoseTheirRowsAndOthersKeepTheirs(t *testing.T) {
	root := fixture(t)
	generateIn(t, root)
	writeFiles(t, root, map[string]string{registryFile: header + "\n" +
		".\tTestRoot\trequirement\tSPEC Kernel 2\n" +
		"./alpha\tTest\timplementation\t\n" +
		"./alpha\tTestAC1AlphaDoesItsThing\trequirement\tsto_5085d2e0 AC1\n" +
		"./alpha\tTestAlphaFromOutside\tunclassified\t\n" +
		"./alpha\tTestAlphaImplementation\timplementation\t\n"})
	if err := os.Remove(filepath.Join(root, "alpha", "a_external_test.go")); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, root, map[string]string{
		"alpha/a_test.go": `package alpha

import "testing"

func TestAC1AlphaDoesItsThing(t *testing.T) {}
func TestAlphaImplementation(t *testing.T) {}
func Test(t *testing.T) {}
func TestAlphaNew(t *testing.T) {}
`,
		"beta/b_test.go": "package beta\n\nimport \"testing\"\n\nfunc TestBeta(t *testing.T) {}\n",
	})
	got := generateIn(t, root)
	want := header + "\n" +
		".\tTestRoot\trequirement\tSPEC Kernel 2\n" +
		"./alpha\tTest\timplementation\t\n" +
		"./alpha\tTestAC1AlphaDoesItsThing\trequirement\tsto_5085d2e0 AC1\n" +
		"./alpha\tTestAlphaImplementation\timplementation\t\n" +
		"./alpha\tTestAlphaNew\tunclassified\t\n" +
		"./beta\tTestBeta\tunclassified\t\n"
	if got != want {
		t.Fatalf("registry:\n%s\nwant:\n%s", got, want)
	}
}

func driftIn(t *testing.T, root string) []string {
	t.Helper()
	d, err := drift(root)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestAC1ATestAddedAfterTheRegistryWasGeneratedPassesTheCheckAndIsAddedUnclassified(t *testing.T) {
	root := fixture(t)
	generateIn(t, root)
	writeFiles(t, root, map[string]string{
		"beta/b_test.go": "package beta\n\nimport \"testing\"\n\nfunc TestBetaNew(t *testing.T) {}\n",
	})
	if d := driftIn(t, root); len(d) != 0 {
		t.Fatalf("a new test fails the check:\n%s", strings.Join(d, "\n"))
	}
	if got := generateIn(t, root); !strings.Contains(got, "./beta\tTestBetaNew\tunclassified\t\n") {
		t.Fatalf("the generator did not add the new test as unclassified:\n%s", got)
	}
}

func TestAC2ARowForARemovedTestPassesTheCheckAndTheStaleListingReportsIt(t *testing.T) {
	root := fixture(t)
	generateIn(t, root)
	if err := os.Remove(filepath.Join(root, "alpha", "a_external_test.go")); err != nil {
		t.Fatal(err)
	}
	if d := driftIn(t, root); len(d) != 0 {
		t.Fatalf("a removed test fails the check:\n%s", strings.Join(d, "\n"))
	}
	var out bytes.Buffer
	err := run([]string{"-root", root, "-stale"}, &out)
	if !errors.Is(err, errStale) {
		t.Fatalf("err = %v, want the stale listing to fail", err)
	}
	if got := out.String(); got != "./alpha TestAlphaFromOutside unclassified : no test TestAlphaFromOutside in ./alpha\n" {
		t.Fatalf("stale listing:\n%s", got)
	}
}

func TestAC3ARowWhoseClassOrReferenceWasEditedByHandFailsTheCheckNamingTheRow(t *testing.T) {
	for _, edited := range []string{
		"./alpha\tTestAlphaFromOutside\trequired\t",
		"./alpha\tTestAlphaFromOutside\trequirement\t",
		"./alpha\tTestAlphaFromOutside\trequirement\tsto_5085d2e0 criterion 1",
		"./alpha\tTestAlphaFromOutside\timplementation\tSPEC Kernel 1",
		"./alpha\tTestAlphaFromOutside\tunclassified",
	} {
		root := fixture(t)
		generated := generateIn(t, root)
		writeFiles(t, root, map[string]string{registryFile: strings.Replace(generated, "./alpha\tTestAlphaFromOutside\tunclassified\t\n", edited+"\n", 1)})
		d := strings.Join(driftIn(t, root), "\n")
		if !strings.Contains(d, fmt.Sprintf("line 5: %q", edited)) {
			t.Fatalf("row %q: the check does not name the row:\n%s", edited, d)
		}
	}
	root := fixture(t)
	generated := generateIn(t, root)
	lines := strings.Split(generated, "\n")
	writeFiles(t, root, map[string]string{registryFile: generated + lines[3] + "\n"})
	if d := strings.Join(driftIn(t, root), "\n"); !strings.Contains(d, fmt.Sprintf("line 7: %q repeats line 4", lines[3])) {
		t.Fatalf("a repeated row is not named:\n%s", d)
	}
	writeFiles(t, root, map[string]string{registryFile: strings.Replace(generated, "\tunclassified\t\n", "\timplementation\t\n", 1)})
	if d := driftIn(t, root); len(d) != 0 {
		t.Fatalf("a row classified by hand fails the check:\n%s", strings.Join(d, "\n"))
	}
}

func TestAC4TheMembersRegistryKeepsEveryRowAsTheGeneratorKeepsIt(t *testing.T) {
	d, err := drift(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if len(d) != 0 {
		t.Fatalf("%s has rows the generator would not keep:\n%s", registryFile, strings.Join(d, "\n"))
	}
}

func TestAC4TheStaleListingPrintsEveryRequirementRowWhoseReferenceDoesNotExist(t *testing.T) {
	root := fixture(t)
	stories := t.TempDir()
	writeFiles(t, stories, map[string]string{
		"sto_5085d2e0.md": "+++\nid = 'sto_5085d2e0'\ntitle = 'x'\n+++\n## Description\n1. not a criterion\n\n## Acceptance criteria\n1. Given one.\n2. Given two.\n\n## Out of scope\n3. Nothing.\n",
		"sto_aaaa0001.md": "+++\nid = \"sto_aaaa0001\"\ntitle = 'y'\n+++\n## Acceptance criteria\n- AC1: Given one.\n",
		"sto_cccc0003.md": "+++\nid = 'sto_cccc0003'\ntitle = 'z'\n+++\nid = 'sto_dddd0004'\n## Acceptance criteria\n1. Given one.\n1. Given two.\n  * Given three.\n 4) Given four.\n```\n## Not a heading\n```\n- Given five.\n\n## Notes\n- Not a criterion.\n",
	})
	writeFiles(t, root, map[string]string{
		"beta/b_test.go":  "package beta\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\nfunc TestB(t *testing.T) {}\nfunc TestC(t *testing.T) {}\nfunc TestD(t *testing.T) {}\n",
		"gamma/g_test.go": "package gamma\n\nimport \"testing\"\n\nfunc TestE(t *testing.T) {}\nfunc TestF(t *testing.T) {}\nfunc TestG(t *testing.T) {}\nfunc TestH(t *testing.T) {}\n",
	})
	writeFiles(t, root, map[string]string{registryFile: header + "\n" +
		".\tTestRoot\trequirement\tSPEC Kernel 2\n" +
		"./alpha\tTest\trequirement\tSPEC Kernel 3\n" +
		"./alpha\tTestAC1AlphaDoesItsThing\trequirement\tsto_5085d2e0 AC2\n" +
		"./alpha\tTestAlphaFromOutside\trequirement\tsto_5085d2e0 AC3\n" +
		"./alpha\tTestAlphaImplementation\trequirement\tsto_beef0002 AC1\n" +
		"./beta\tTestA\trequirement\tSPEC Durable workers 1\n" +
		"./beta\tTestB\trequirement\tSPEC Delivery 1\n" +
		"./beta\tTestC\trequirement\tsto_aaaa0001 AC1\n" +
		"./beta\tTestD\timplementation\t\n" +
		"./gamma\tTestE\trequirement\tsto_cccc0003 AC2\n" +
		"./gamma\tTestF\trequirement\tsto_cccc0003 AC5\n" +
		"./gamma\tTestG\trequirement\tsto_cccc0003 AC6\n" +
		"./gamma\tTestH\trequirement\tsto_dddd0004 AC1\n"})
	var out bytes.Buffer
	err := run([]string{"-root", root, "-stale", "-stories", stories}, &out)
	if !errors.Is(err, errStale) {
		t.Fatalf("err = %v, want the stale listing to fail", err)
	}
	got := out.String()
	for _, want := range []string{
		"./alpha Test requirement SPEC Kernel 3: docs/SPEC.md has no statement 3 under ## Kernel\n",
		"./alpha TestAlphaFromOutside requirement sto_5085d2e0 AC3: story sto_5085d2e0 has no criterion AC3\n",
		"./alpha TestAlphaImplementation requirement sto_beef0002 AC1: no story sto_beef0002\n",
		"./beta TestB requirement SPEC Delivery 1: docs/SPEC.md has no statement 1 under ## Delivery\n",
		"./gamma TestG requirement sto_cccc0003 AC6: story sto_cccc0003 has no criterion AC6\n",
		"./gamma TestH requirement sto_dddd0004 AC1: no story sto_dddd0004\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("listing lacks %q:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "\n"); n != 6 {
		t.Errorf("listing has %d rows, want 6:\n%s", n, got)
	}

	out.Reset()
	err = run([]string{"-root", root, "-stale"}, &out)
	if !errors.Is(err, errStale) || !strings.Contains(out.String(), "./beta TestC requirement sto_aaaa0001 AC1: no story source") {
		t.Fatalf("without a story source: err = %v\n%s", err, out.String())
	}

	writeFiles(t, root, map[string]string{registryFile: header + "\n" +
		".\tTestRoot\trequirement\tSPEC Kernel 2\n" +
		"./beta\tTestC\trequirement\tsto_aaaa0001 AC1\n"})
	out.Reset()
	if err := run([]string{"-root", root, "-stale", "-stories", stories}, &out); err != nil || out.Len() != 0 {
		t.Fatalf("every reference exists: err = %v\n%s", err, out.String())
	}
}

func TestAC5TheFirstGenerationWritesEveryTestUnclassified(t *testing.T) {
	root := fixture(t)
	if _, err := os.Stat(filepath.Join(root, registryFile)); !os.IsNotExist(err) {
		t.Fatalf("the fixture already has a registry: %v", err)
	}
	got := generateIn(t, root)
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if lines[0] != header || len(lines) != 6 {
		t.Fatalf("registry:\n%s", got)
	}
	for _, l := range lines[1:] {
		if !strings.HasSuffix(l, "\tunclassified\t") {
			t.Errorf("row %q is not unclassified", l)
		}
	}
}
