package policy

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

const compatFixtures = "testdata/compat"

func previousReleases(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(compatFixtures)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			if _, err := kernel.ParseRelease(e.Name()); err != nil {
				t.Fatalf("%s/%s does not name a release: %v", compatFixtures, e.Name(), err)
			}
			out = append(out, e.Name())
		}
	}
	if len(out) == 0 {
		t.Fatal("no fixtures of a previous release")
	}
	return out
}

func TestAC2ReferencePacksReportNoErrorThePreviousReleaseDidNot(t *testing.T) {
	for _, release := range previousReleases(t) {
		data, err := os.ReadFile(filepath.Join(compatFixtures, release, "packs.txt"))
		if err != nil {
			t.Fatal(err)
		}
		known := map[string]bool{}
		for line := range strings.Lines(string(data)) {
			if line = strings.TrimSpace(line); line != "" {
				known[line] = true
			}
		}
		packs, err := fs.ReadDir(Packs, "packs")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range packs {
			dir, err := fs.Sub(Packs, "packs/"+e.Name())
			if err != nil {
				t.Fatal(err)
			}
			p, err := LoadFS(dir)
			if err != nil {
				t.Fatalf("pack %s no longer loads: %v", e.Name(), err)
			}
			for _, d := range p.Diagnose(nil).Errors() {
				if !known[e.Name()+" "+d.Key()] {
					t.Errorf("pack %s: an error release %s did not report: %v", e.Name(), release, d)
				}
			}
		}
	}
}

func TestAC2PolicyFixturesOfThePreviousReleaseStillValidate(t *testing.T) {
	for _, release := range previousReleases(t) {
		entries, err := os.ReadDir(filepath.Join(compatFixtures, release))
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			n++
			t.Run(release+"/"+e.Name(), func(t *testing.T) {
				p, err := LoadFS(os.DirFS(filepath.Join(compatFixtures, release, e.Name())))
				if err != nil {
					t.Fatal(err)
				}
				ds := p.Diagnose(nil)
				if errs := ds.Errors(); len(errs) != 0 {
					t.Fatalf("a policy release %s accepted is rejected: %v", release, errs)
				}
				for _, d := range ds.Warnings() {
					if d.ErrorIn != "" && !slices.ContainsFunc(kernel.Tightenings, func(tg kernel.Tightening) bool { return tg.Code == d.Code() }) {
						t.Fatalf("an advisory names release %s but is no listed tightening: %v", d.ErrorIn, d)
					}
				}
			})
		}
		if n == 0 {
			t.Fatalf("release %s has no policy fixture", release)
		}
	}
}

func TestAC2TheFactoryShapedFixtureReportsTheAmbiguousSelectionAsAnAdvisory(t *testing.T) {
	p, err := LoadFS(os.DirFS(filepath.Join(compatFixtures, "2.2.0", "train-select-without-workflow")))
	if err != nil {
		t.Fatal(err)
	}
	ds := p.Diagnose(nil)
	if !slices.ContainsFunc(ds.Warnings(), func(d kernel.Diagnostic) bool {
		return d.Code() == kernel.AmbiguousSelection.Code && d.ErrorIn == kernel.AmbiguousSelection.ErrorIn
	}) {
		t.Fatalf("no ambiguous-selection advisory naming release %s: %v", kernel.AmbiguousSelection.ErrorIn, ds)
	}
}
