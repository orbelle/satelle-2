package factory

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestStripUserinfoAC6(t *testing.T) {
	for in, want := range map[string]string{
		"https://bob:ghp_secret@github.com/orbelle/satelle-2.git": "https://github.com/orbelle/satelle-2.git",
		"https://token@github.com/orbelle/satelle-2":              "https://github.com/orbelle/satelle-2",
		"https://github.com/orbelle/satelle-2.git":                "https://github.com/orbelle/satelle-2.git",
		"ssh://git@github.com/orbelle/satelle-2.git":              "ssh://github.com/orbelle/satelle-2.git",
		"git@github.com:orbelle/satelle-2.git":                    "git@github.com:orbelle/satelle-2.git",
		"bob:secret@github.com:orbelle/satelle-2.git":             "github.com:orbelle/satelle-2.git",
		"/srv/git/satelle-2":                                      "/srv/git/satelle-2",
		"":                                                        "",
	} {
		if got := StripUserinfo(in); got != want {
			t.Errorf("AC6: StripUserinfo(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestApplyRecordsOriginsAC6(t *testing.T) {
	f := ownedLedger(t)
	p := process(storyFlow("delivery", "sto"))
	p.Members = map[string]kernel.Member{"self": {Origin: "https://bob:secret@github.com/orbelle/factory.git"}, "satelle-2": {}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Policy.Origins; len(got) != 1 || got["self"] != "https://github.com/orbelle/factory.git" {
		t.Errorf("AC6: Origins = %v", got)
	}
	if _, ok := s.Policy.Members["satelle-2"]; !ok {
		t.Errorf("AC6: Members lost a member without an origin: %v", s.Policy.Members)
	}
}

func TestSealedBeforeOriginsOpensAndNextApplyFillsThemAC6(t *testing.T) {
	dir := testutil.TempDir(t)
	old, err := os.ReadFile(filepath.Join("testdata", "sealed-before-origins", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), old, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := Open(dir)
	if err != nil {
		t.Fatalf("AC6: a state.json sealed before Origins existed does not open: %v", err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if s.Policy == nil || s.Policy.Origins != nil || s.Integrity == "" {
		t.Fatalf("AC6: the old applied policy reads as %+v (integrity %q)", s.Policy, s.Integrity)
	}
	p := process(storyFlow("delivery", "sto"))
	p.Members = map[string]kernel.Member{
		"self":      {Origin: "https://bob:secret@github.com/orbelle/satelle-2-factory.git"},
		"satelle-2": {Origin: "https://github.com/orbelle/satelle-2.git"},
	}
	if _, err := f.ApplyPolicy("bob", "", source(p, revB, nil)); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err = reopened.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"self": "https://github.com/orbelle/satelle-2-factory.git", "satelle-2": "https://github.com/orbelle/satelle-2.git"}
	if len(s.Policy.Origins) != len(want) || s.Policy.Origins["self"] != want["self"] || s.Policy.Origins["satelle-2"] != want["satelle-2"] {
		t.Errorf("AC6: the next apply recorded Origins %v, want %v", s.Policy.Origins, want)
	}
}
