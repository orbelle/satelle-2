package integration

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestBlankInstallAndOptInHostHook(t *testing.T) {
	root := testutil.TempDir(t)
	bin := testutil.Executable(root, "satelle")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/satelle").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	repo := filepath.Join(root, "unmanaged")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "Bob's factory")
	run := func(ok bool, input, path string, args ...string) []byte {
		t.Helper()
		cmd := exec.Command(path, args...)
		cmd.Env = append(os.Environ(), "HOME="+repo, "SATELLE_ACTOR=machine")
		cmd.Dir, cmd.Stdin = repo, strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		if (err == nil) != ok {
			t.Fatalf("want success=%t for %s %v: %v %s", ok, path, args, err, out)
		}
		return out
	}
	call := func(ok bool, input string, args ...string) []byte {
		t.Helper()
		return run(ok, input, bin, append([]string{"-dir", dir}, args...)...)
	}
	call(false, "", "-forge", repo, "init")
	call(true, "", "init")
	var s factory.State
	if err := json.Unmarshal(call(true, "", "status"), &s); err != nil || !s.Blank || s.Sequence != 0 ||
		s.Config.Substrate != "" || len(s.Config.Flow.Stations)+len(s.Config.Workflows)+len(s.Authority)+len(s.Config.Repositories) != 0 {
		t.Fatalf("installation supplied policy or authority: %v %+v", err, s)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 || entries[0].Name() != "lock" || entries[1].Name() != "state.json" {
		t.Fatalf("unexpected installation files: %v %v", entries, err)
	}
	call(false, `{"Op":"submit","ID":"job"}`, "-actor", "worker", "do")
	call(true, "", "install-hook")
	call(false, "", "install-hook")
	hook := testutil.Executable(dir, "pre-action")
	event := `{"ID":"job","Repo":"notes","Station":"draft","Epoch":1,"Tool":"write"}`
	run(false, event, hook)
	cfg, auth := filepath.Join(root, "flows.json"), filepath.Join(root, "authority.json")
	if err := os.WriteFile(cfg, []byte(`{"Name":"press","Substrate":"workflows","Workflows":{
		"notes":{"Start":"draft","Stations":{"draft":{"Role":"writer","Next":"ready","Tools":["write"]},"ready":{}}}
	}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(auth, []byte(`{"machine":{"Roles":["writer"]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	call(false, "", "-config", cfg, "commission")
	call(true, "", "-config", cfg, "-authority", auth, "commission")
	call(false, "", "-config", cfg, "-authority", auth, "commission")
	call(false, `{"Op":"submit","ID":"job","Repo":"notes"}`, "-actor", "worker", "do")
	call(true, `{"Op":"submit","ID":"job","Repo":"notes"}`, "-actor", "machine", "do")
	run(false, event, hook)
	call(true, `{"Op":"claim","ID":"job"}`, "-actor", "machine", "do")
	before := call(true, "", "status")
	run(true, event, hook)
	for _, bad := range []string{
		strings.Replace(event, "write", "publish", 1),
		strings.Replace(event, "notes", "other", 1),
		strings.Replace(event, "draft", "ready", 1),
		strings.Replace(event, ":1", ":2", 1),
		`{"Op":"advance"}`, event + event,
	} {
		run(false, bad, hook)
	}
	if !bytes.Equal(before, call(true, "", "status")) {
		t.Fatal("hook unexpectedly changed workflow or ledger")
	}
	call(false, `{"Op":"fault","ID":"job","Epoch":1,"Evidence":"missing input"}`, "-actor", "machine", "do")
	run(false, event, hook)
	if entries, err := os.ReadDir(repo); err != nil || len(entries) != 0 {
		t.Fatalf("touched agent home or repository: %v %v", entries, err)
	}
}
