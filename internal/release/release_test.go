package release

import (
	"slices"
	"strings"
	"testing"
)

// AC1: a release ships linux and darwin, amd64 and arm64, under the names
// install.sh asks for, and stamps version, commit and "release".
func TestPlatformsAndStamps(t *testing.T) {
	var got []string
	for _, p := range Platforms {
		got = append(got, Asset(p))
	}
	want := []string{"satelle-linux-amd64", "satelle-linux-arm64", "satelle-darwin-amd64", "satelle-darwin-arm64"}
	if !slices.Equal(got, want) {
		t.Fatalf("AC1: assets %v, want %v", got, want)
	}
	flags := LDFlags("2.3.4", "abc123")
	for _, w := range []string{"-X main.Version=2.3.4", "-X main.Commit=abc123", "-X main.Build=release"} {
		if !strings.Contains(flags, w) {
			t.Errorf("AC1: ldflags %q lack %q", flags, w)
		}
	}
	if Tag("2.3.4") != "v2.3.4" {
		t.Errorf("AC1: tag %q", Tag("2.3.4"))
	}
}

func TestAC1ReadLineTakesMajorAndMinor(t *testing.T) {
	l, err := ReadLine([]byte("# comment\nsatelle-hub.version: 2.1\nsatelle-server.version: 0.1.0-dev\n"))
	if err != nil || l != (Line{2, 1}) || l.Tag() != "v2.1.0" || l.String() != "2.1" {
		t.Fatalf("AC1: got %+v %v", l, err)
	}
	for _, bad := range []string{"satelle-hub.version: 2.0.0-dev\n", "satelle-hub.version: 2.1.0\n", "satelle-server.version: 1.0\n", "satelle-hub.version: 2.1\nsatelle-hub.version: 2.2\n"} {
		if _, err := ReadLine([]byte(bad)); err == nil {
			t.Errorf("AC1: %q accepted", bad)
		}
	}
	if _, err := ReadLine([]byte("satelle-hub.version: 2.1.0\n")); err == nil || !strings.Contains(err.Error(), "MAJOR.MINOR") {
		t.Errorf("AC1: a full version should name MAJOR.MINOR: %v", err)
	}
}

func TestAC1CheckTagRefusesATagOnAnotherCommit(t *testing.T) {
	r := newRepo(t)
	first := r.commit("x")
	second := r.commit("y")
	r.git("tag", "v2.1.0", first)
	if err := CheckTag(r.dir, "v2.1.0", second); err == nil || !strings.Contains(err.Error(), "already published from another commit") {
		t.Fatalf("AC1: a tag on another commit: %v", err)
	}
	if err := CheckTag(r.dir, "v2.1.0", first); err != nil {
		t.Fatalf("AC1: a tag on this commit, as a person tags the first version of a line: %v", err)
	}
	if err := CheckTag(r.dir, "v2.2.0", second); err != nil {
		t.Fatalf("AC1: a new tag: %v", err)
	}
}

func TestAC1EachPlatformHasAGuardAsset(t *testing.T) {
	var got []string
	for _, p := range Platforms {
		got = append(got, GuardAsset(p))
	}
	want := []string{"satelle-upgrade-guard-linux-amd64", "satelle-upgrade-guard-linux-arm64", "satelle-upgrade-guard-darwin-amd64", "satelle-upgrade-guard-darwin-arm64"}
	if !slices.Equal(got, want) {
		t.Fatalf("AC1: guard assets %v, want %v", got, want)
	}
	for _, p := range Platforms {
		if GuardAsset(p) == Asset(p) {
			t.Fatalf("AC1: the guard asset of %s is the satelle asset", p)
		}
	}
}

func TestSto_6eb5ac00AC3AssetsNameEveryCLIBinaryAndSHA256SUMS(t *testing.T) {
	got := Assets()
	want := map[string]bool{Sums: true, Installer: true}
	for _, p := range Platforms {
		want[Asset(p)] = true
		want[GuardAsset(p)] = true
	}
	if len(got) != len(want) {
		t.Fatalf("AC3: Assets() is %q", got)
	}
	for _, name := range got {
		if !want[name] {
			t.Errorf("AC3: Assets() names %q", name)
		}
	}
	if got[len(got)-1] != Sums {
		t.Errorf("AC3: Assets() ends with %q, not %s", got[len(got)-1], Sums)
	}
}
