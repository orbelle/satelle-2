package policy

import (
	"os"
	"path/filepath"
	"slices"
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
