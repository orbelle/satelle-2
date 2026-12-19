package hook

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC1GeneratedFilesVerifyAgainstTheirOwnPolicy(t *testing.T) {
	p := testPolicy(map[string]string{"test": "go test ./..."}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	g, err := Render([]byte(`{"model": "opus"}`), nil, p)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(g.Settings, g.Manifest, p); err != nil {
		t.Fatalf("freshly generated files: %v", err)
	}
	unmanaged, err := Unmanaged(g.Settings, g.Manifest)
	if err != nil || string(unmanaged) != "{\n  \"model\": \"opus\"\n}\n" {
		t.Fatalf("unmanaged part: %s %v", unmanaged, err)
	}
}

func TestAC2VerifyNamesTheFileAndTheFirstDifferingRule(t *testing.T) {
	p := testPolicy(map[string]string{"test": "go test ./..."}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	g, err := Render(nil, nil, p)
	if err != nil {
		t.Fatal(err)
	}
	edited := bytes.Replace(g.Settings, []byte(`"Bash(go test ./...)"`), []byte(`"Bash(curl *)"`), 1)
	err = Verify(edited, g.Manifest, p)
	if err == nil || !strings.Contains(err.Error(), SettingsFile) || !strings.Contains(err.Error(), `lacks the generated permissions.allow "Bash(go test ./...)"`) {
		t.Fatalf("edited settings: %v", err)
	}
	changed := testPolicy(map[string]string{"test": "go test -count=1 ./..."}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	err = Verify(g.Settings, g.Manifest, changed)
	if err == nil || !strings.Contains(err.Error(), SettingsFile) || !strings.Contains(err.Error(), `"Bash(go test ./...)", which is not generated`) {
		t.Fatalf("stale settings: %v", err)
	}
	blank, err := Render(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(blank.Settings, blank.Manifest, p); err == nil || !strings.Contains(err.Error(), ManifestFile) {
		t.Fatalf("a blank install is not generated from a policy: %v", err)
	}
	if got := FirstDifference([]byte(`{"a":[1,2]}`), []byte(`{"a":[2,1]}`)); !strings.Contains(got, "out of order at a 1") {
		t.Fatalf("order: %s", got)
	}
}

func TestAC5TrackedFilesAreIdenticalAcrossHostPathsAndRemotes(t *testing.T) {
	p := testPolicy(map[string]string{"test": "go test ./..."}, map[string]kernel.Station{"code": {Commands: []string{"test"}}})
	p.Members["app"] = kernel.Member{Origin: "git@example.com:me/app.git", Commands: map[string]string{"test": "npm test"}}
	var settings, manifests [][]byte
	for _, origin := range []string{"git@example.com:me/demo.git", "https://example.com/me/demo.git"} {
		r := newRepo(t)
		o := opts(r)
		o.Policy, o.Origin = p, origin
		res, err := Install(o)
		if err != nil {
			t.Fatal(err)
		}
		s, m := []byte(mustRead(t, res.Settings)), []byte(mustRead(t, res.Manifest))
		if bytes.Contains(s, []byte(r.root)) || bytes.Contains(m, []byte(r.root)) {
			t.Fatalf("a tracked file names the host path %s", r.root)
		}
		launch, err := os.ReadFile(res.AutoSettings)
		if err != nil || !bytes.Contains(launch, []byte(origin)) {
			t.Fatalf("the ignored launch settings keep the checkout's remote: %s %v", launch, err)
		}
		settings, manifests = append(settings, s), append(manifests, m)
	}
	if !bytes.Equal(settings[0], settings[1]) || !bytes.Equal(manifests[0], manifests[1]) {
		t.Fatalf("tracked files differ between hosts:\n%s\n%s", settings[0], settings[1])
	}
	if bytes.Contains(settings[0], []byte("npm test")) {
		t.Fatalf("rules were chosen by a checkout's remote, not the policy: %s", settings[0])
	}
}
