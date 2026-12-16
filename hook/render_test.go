package hook

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

// sto_b1a7c306 AC1: what install writes depends on the policy's rules, not on
// the commit holding them, and rendering it again changes nothing, so a
// process story can commit the files with the policy and apply finds them
// identical.
func TestRenderIsAFixedPointIndependentOfTheRevision(t *testing.T) {
	user := []byte(`{"model": "opus", "permissions": {"allow": ["Bash(ls *)"]}}`)
	p := testPolicy(map[string]string{"test": "go test ./..."}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	first, err := Render(user, nil, p, "")
	if err != nil {
		t.Fatal(err)
	}
	again, err := Render(first.Settings, first.Manifest, p, "")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Settings, again.Settings) || !bytes.Equal(first.Manifest, again.Manifest) {
		t.Fatalf("render is not a fixed point:\n%s\n%s", first.Manifest, again.Manifest)
	}
	other := *p
	other.Revision = "fedcba9876543210fedcba9876543210fedcba98"
	moved, err := Render(first.Settings, first.Manifest, &other, "")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(moved.Manifest, first.Manifest) || strings.Contains(string(first.Manifest), p.Revision) {
		t.Fatalf("the manifest names the revision: %s", first.Manifest)
	}
	if drift, checked, err := Drift(first.Settings, first.Manifest, &other, ""); err != nil || !checked || len(drift) != 0 {
		t.Fatalf("drift of freshly rendered files: %v %t %v", drift, checked, err)
	}
}

// sto_b1a7c306 AC2: Drift names each committed file that differs from what the
// policy generates; a blank install's manifest is not held to a policy.
func TestDriftNamesEachFile(t *testing.T) {
	p := testPolicy(map[string]string{"test": "go test ./..."}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	g, err := Render(nil, nil, p, "")
	if err != nil {
		t.Fatal(err)
	}
	changed := testPolicy(map[string]string{"test": "go test -race ./..."}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	drift, checked, err := Drift(g.Settings, g.Manifest, changed, "")
	if err != nil || !checked || !slices.Equal(drift, []string{SettingsFile, ManifestFile}) {
		t.Fatalf("policy change: %v %t %v", drift, checked, err)
	}
	edited := bytes.Replace(g.Manifest, []byte(`"entries"`), []byte(`"created": false, "entries"`), 1)
	if drift, _, _ := Drift(g.Settings, edited, p, ""); !slices.Equal(drift, []string{ManifestFile}) {
		t.Fatalf("hand-edited manifest: %v", drift)
	}
	if drift, checked, err := Drift(g.Settings, []byte("{oops"), p, ""); err == nil || !checked || !slices.Equal(drift, []string{ManifestFile}) {
		t.Fatalf("unreadable manifest: %v %t %v", drift, checked, err)
	}
	blank, err := Render(nil, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if drift, checked, err := Drift(blank.Settings, blank.Manifest, p, ""); checked || err != nil || len(drift) != 0 {
		t.Fatalf("a blank install is not checked: %v %t %v", drift, checked, err)
	}
	if _, checked, _ := Drift(nil, nil, p, ""); checked {
		t.Fatal("no manifest: not installed, nothing to check")
	}
}

// sto_b1a7c306 AC4: an install from a working-tree policy (no revision, as in
// a story worktree) writes the two files and no runtime launch settings.
func TestInstallFromAWorkingTreePolicyWritesNoLaunchSettings(t *testing.T) {
	r := newRepo(t)
	o := opts(r)
	o.Policy = testPolicy(map[string]string{"test": "go test ./..."}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	o.Policy.Revision = ""
	res, err := Install(o)
	if err != nil {
		t.Fatal(err)
	}
	if res.AutoSettings != "" || !strings.Contains(mustRead(t, res.Settings), "Bash(go test ./...)") {
		t.Fatalf("install: %+v %s", res, mustRead(t, res.Settings))
	}
}
