package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

const sessionWithoutSandbox = `#!/bin/sh
out=$CAPTURE
while [ $# -gt 0 ]; do
	case "$1" in --settings) cp "$2" "$out/settings.json"; shift ;; esac
	shift
done
printf '%s\n' "$SATELLE_SETTINGS" > "$out/settings-env"
step() {
	name=$1; shift
	"$@" > "$out/$name.out" 2>&1
	echo $? > "$out/$name.rc"
}
echo work > work.txt
git add work.txt
step commit "$SATELLE_BIN" commit -m "work under the generated settings"
step test "$UNIT"
step push "$SATELLE_BIN" push
step done "$SATELLE_BIN" done
`

func TestAC3ASessionUnderTheGeneratedSettingsCommitsTestsPushesAndPresents(t *testing.T) {
	t.Parallel()
	x := driverRepo(t, false)
	id := x.story(t, "worked under the generated settings", "")
	x.toCode(t)
	capture := testutil.TempDir(t)
	fake := filepath.Join(testutil.TempDir(t), "bin")
	writeFile(t, filepath.Join(fake, "claude"), sessionWithoutSandbox)
	if err := os.Chmod(filepath.Join(fake, "claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := x.c.exec(x.repo, "", []string{"PATH=" + fake + string(os.PathListSeparator) + os.Getenv("PATH"), "CAPTURE=" + capture,
		"UNIT=" + filepath.Join(x.agentDir, "unit.sh")}, "open", id, "--", "claude")
	if code != 0 {
		t.Fatalf("satelle open: exit %d\n%s%s", code, out, errOut)
	}
	for _, step := range []string{"commit", "test", "push", "done"} {
		rc, err := os.ReadFile(filepath.Join(capture, step+".rc"))
		if err != nil || strings.TrimSpace(string(rc)) != "0" {
			log, _ := os.ReadFile(filepath.Join(capture, step+".out"))
			t.Fatalf("%s under the generated settings: exit %q %v\n%s", step, rc, err, log)
		}
	}
	settings := map[string]any{}
	data, err := os.ReadFile(filepath.Join(capture, "settings.json"))
	if err != nil || json.Unmarshal(data, &settings) != nil {
		t.Fatalf("the session was given no settings: %v", err)
	}
	if _, ok := settings["sandbox"]; ok {
		t.Fatalf("the launch settings hold a sandbox key: %v", settings["sandbox"])
	}
	if named, _ := os.ReadFile(filepath.Join(capture, "settings-env")); strings.TrimSpace(string(named)) == "" {
		t.Fatal("the session's environment names no launch settings")
	}
	s := snapshotOf(t, x.project)
	p, ok := s.PresentedRevision(id)
	if !ok || p.Station != "code" {
		t.Fatalf("the session's revision was not presented: %+v %t", p, ok)
	}
	branch := strings.TrimSpace(git(t, x.repo, "ls-remote", "origin", "refs/heads/story/"+id))
	if !strings.HasPrefix(branch, p.Revision) {
		t.Fatalf("the presented revision %s is not the pushed branch %q", p.Revision, branch)
	}
}

func TestAC4DoctorAndInstallStateTheBoundaryAndTheTripwireAndNoSandboxRemedy(t *testing.T) {
	t.Parallel()
	c := newClaudeRepo(t)
	c.commitPolicy("name = \"demo\"\nmode = \"observe\"\n[members.self]\norigin = \"git@example.com:me/demo.git\"\n[members.self.commands]\ntest = \"go test ./...\"\n[orchestrator]\nharness = \"claude\"\n")
	c.satelle(nil, "policy", "apply", "main")
	installed := c.satelle(nil, "install", "--harness", "claude")
	_, doctor := c.satelleExit("doctor")
	root, _ := filepath.EvalSymlinks(c.root)
	for name, text := range map[string]string{"install": installed, "doctor": doctor} {
		for _, want := range []string{"Containment is the factory boundary: ", root, "shell writes are watched by the tripwire", "Satelle configures no OS sandbox"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q:\n%s", name, want, text)
			}
		}
		for _, banned := range []string{"Shell containment", "bubblewrap", "socat", "sandbox settings", "sandbox.enabled"} {
			if strings.Contains(text, banned) {
				t.Errorf("%s reports a missing sandbox or names a sandbox remedy (%q):\n%s", name, banned, text)
			}
		}
	}
}
