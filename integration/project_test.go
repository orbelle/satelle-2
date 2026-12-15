package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestGlobalCLIAndProjectConfiguration(t *testing.T) {
	clearSatelleEnv(t)
	bin := testutil.TempDir(t)
	if out, err := exec.Command("go", "build", "-o", testutil.Executable(bin, "satelle"), "../cmd/satelle").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	root := testutil.TempDir(t)
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(dir string, ok bool, input, command string, args ...string) string {
		t.Helper()
		cmd := exec.Command(command, args...)
		cmd.Dir, cmd.Stdin = dir, strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		if (err == nil) != ok {
			t.Fatalf("%s %v in %s: want success=%v: %v %s", command, args, dir, ok, err, out)
		}
		return string(out)
	}
	run(root, true, "", "git", "init", "-q")
	sub := filepath.Join(root, "src", "library")
	if err := os.MkdirAll(sub, 0700); err != nil {
		t.Fatal(err)
	}
	run(sub, false, "", "satelle", "report")
	run(root, true, "", "satelle", "init")
	run(sub, false, "", "satelle", "init")
	// init records three events: the hub's creation, the owner principal and
	// the store's seal of the snapshot to the chain (SPEC 9.4).
	if got := run(sub, true, "", "satelle", "report"); strings.TrimSpace(got) != `{"Blank":true,"Sequence":3}` {
		t.Fatal(got)
	}
	project := filepath.Join(root, ".satelle")
	config := filepath.Join(project, "factory.json")
	write(config, `{"Name":"press","Substrate":"workflows","Workflows":{
		"notes":{"Start":"draft","Stations":{"draft":{"Role":"writer","Next":"ready"},"ready":{}}},
		"books":{"Start":"edit","Stations":{"edit":{"Role":"editor","Next":"ready"},"ready":{}}}
	}}`)
	auth := filepath.Join(bin, "principals.json")
	write(auth, `{"machine":{"Roles":["writer","editor"]},"owner":{"Roles":["admin"],"Person":true}}`)
	run(sub, true, "", "satelle", "diagnose")
	run(sub, false, "", "satelle", "commission")
	run(sub, true, "", "satelle", "-authority", auth, "commission")
	run(sub, true, `{"Op":"submit","ID":"one","Repo":"notes"}`, "satelle", "-actor", "machine", "do")
	run(root, true, `{"Op":"submit","ID":"two","Repo":"books"}`, "satelle", "-actor", "machine", "do")
	run(sub, false, "", "satelle", "-actor", "machine", "configure")
	run(sub, true, "", "satelle", "-actor", "owner", "configure")
	var state factory.State
	if err := json.Unmarshal([]byte(run(root, true, "", "satelle", "status", "--raw")), &state); err != nil ||
		len(state.Items) != 2 || state.Items["one"].Station != "draft" || state.Items["two"].Station != "edit" {
		t.Fatalf("wrong project ledger: %v %+v", err, state.Items)
	}
	write(filepath.Join(project, "site.local.toml"), "private")
	write(filepath.Join(project, ".env"), "private")
	if got := run(root, true, "", "git", "ls-files", "--others", "--exclude-standard"); got != ".satelle/.gitignore\n.satelle/factory.json\n.satelle/satelle.toml\n" {
		t.Fatalf("expected only shared configuration in Git: %s", got)
	}

	// An independent nested checkout must not borrow parent authority.
	run(sub, true, "", "git", "init", "-q")
	run(sub, false, "", "satelle", "report")
	run(sub, true, "", "satelle", "init")
	if got := run(sub, true, "", "satelle", "report"); !strings.Contains(got, `"Blank":true`) {
		t.Fatal(got)
	}
	if got := run(sub, true, "", "satelle", "-dir", filepath.Join(project, "runtime"), "report"); !strings.Contains(got, `"Factory":"press"`) {
		t.Fatal(got)
	}
}
