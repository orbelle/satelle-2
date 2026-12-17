package integration

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

var signInAda = oidctest.Identity{Subject: "sub-ada", Email: "ada@example.com", EmailVerified: true}

var inviteCode = regexp.MustCompile(`(?m)^\s*(sdiv_[0-9a-f]{64})\s*$`)

func withConfig(c *cli, config string) *cli {
	other := *c
	other.env = nil
	for _, kv := range c.env {
		if !strings.HasPrefix(kv, "XDG_CONFIG_HOME=") {
			other.env = append(other.env, kv)
		}
	}
	other.env = append(other.env, "XDG_CONFIG_HOME="+config)
	return &other
}

func holdsNone(t *testing.T, dir string, secrets ...string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		for _, s := range secrets {
			if bytes.Contains(b, []byte(s)) {
				t.Errorf("AC7: %s holds %q", path, s)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInviteCLI(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	bobConfig := testutil.TempDir(t)
	bob := withConfig(c, bobConfig)
	ada := withConfig(c, testutil.TempDir(t))
	d := startDevHub(t)
	base := d.ts.URL

	bobRepo := controlCheckout(t, bob)
	if code, out, errOut := d.login(bob, bobRepo, &signInBob); code != 0 {
		t.Fatalf("login as bob: %d %s%s", code, out, errOut)
	}

	out := bob.expect(0, bobRepo, "hub", "invite", "ada", "--person", "--roles", "operator,intake")
	m := inviteCode.FindStringSubmatch(out)
	if m == nil || !strings.Contains(out, base+"/invite") || !strings.Contains(out, "satelle login "+base+" --invite CODE") {
		t.Fatalf("AC1: hub invite printed %q", out)
	}
	code := m[1]
	if strings.Contains(out, "/invite?") || strings.Contains(out, "="+code) {
		t.Errorf("AC1: the code is part of a URL: %q", out)
	}
	bob.expect(0, bobRepo, "sync")
	if listed := bob.expect(0, bobRepo, "whoami"); !strings.Contains(listed, "principal:  bob") {
		t.Errorf("whoami: %q", listed)
	}

	for _, args := range [][]string{
		{"hub", "invite", "robot", "--agent", "--roles", "worker"},
	} {
		if exit, _, msg := bob.exec(bobRepo, "", nil, args...); exit == 0 || !strings.Contains(msg, "device") {
			t.Errorf("AC5: %v: %d %s", args, exit, msg)
		}
	}
	for _, args := range [][]string{
		{"hub", "invite", "ada", "--roles", "operator"},
		{"hub", "invite", "ada", "--person", "--agent", "--roles", "operator"},
		{"login", base, "--invite", code, "--device"},
	} {
		if exit, _, msg := bob.exec(bobRepo, "", nil, args...); exit == 0 || !strings.Contains(msg, "usage") {
			t.Errorf("%v: %d %s", args, exit, msg)
		}
	}

	adaRepo := controlCheckout(t, ada)
	exit, stdout, stderr := d.login(ada, adaRepo, &signInAda, "login", base, "--invite", code, "--no-browser", "--ca", d.ca)
	if exit != 0 || !strings.Contains(stdout, "Signed in to "+base+" as ada\n") {
		t.Fatalf("AC2: login --invite: %d %s%s\n%s", exit, stdout, stderr, d.logs.String())
	}
	if strings.Contains(stderr, code) || strings.Contains(stdout, code) || strings.Contains(d.logs.String(), code) {
		t.Errorf("AC2: the code appears in the --no-browser output or the server log")
	}
	if synced := ada.expect(0, adaRepo, "sync"); !strings.Contains(synced, d.head()) {
		t.Errorf("AC2: ada's sync: %q", synced)
	}
	if who := ada.expect(0, adaRepo, "whoami"); !strings.Contains(who, "principal:  ada") || !strings.Contains(who, "intake") {
		t.Errorf("AC2: ada's whoami: %q", who)
	}

	eve := withConfig(c, testutil.TempDir(t))
	exit, stdout, stderr = d.login(eve, testutil.TempDir(t), &oidctest.Identity{Subject: "sub-eve", Email: "eve@example.com", EmailVerified: true},
		"login", base, "--invite", code, "--no-browser", "--ca", d.ca)
	if exit == 0 || !strings.Contains(stderr, "invitation is not valid") {
		t.Errorf("AC3: a spent code: %d %s%s", exit, stdout, stderr)
	}

	if listed := bob.expect(0, bobRepo, "hub", "members", "ls"); !strings.Contains(listed, "ada") || !strings.Contains(listed, "owner") {
		t.Errorf("AC6: members ls: %q", listed)
	}
	if exit, _, msg := ada.exec(adaRepo, "", nil, "hub", "members", "ls"); exit == 0 || !strings.Contains(msg, "owner") {
		t.Errorf("AC5: ada lists members: %d %s", exit, msg)
	}
	if removed := bob.expect(0, bobRepo, "hub", "members", "rm", "ada"); !strings.Contains(removed, "removed ada's binding") {
		t.Errorf("AC6: members rm: %q", removed)
	}
	if exit, _, msg := ada.exec(adaRepo, "", nil, "sync"); exit == 0 {
		t.Errorf("AC6: ada syncs after rm: %s", msg)
	}
	if listed := bob.expect(0, bobRepo, "hub", "members", "ls"); strings.Contains(listed, "ada") {
		t.Errorf("AC6: members ls after rm: %q", listed)
	}
	bob.expect(0, bobRepo, "sync")
	if s, err := d.srv.Factory.Snapshot(); err != nil || !s.Authority["ada"].Person {
		t.Errorf("AC6: ada left the ledger: %v", err)
	}

	var secrets []string
	for _, id := range []oidctest.Identity{signInBob, signInAda} {
		secrets = append(secrets, id.Subject, id.Email, strings.ToLower(id.Email), auth.AccountKey("fixture", id.Subject))
	}
	holdsNone(t, filepath.Join(bobRepo, ".satelle"), secrets...)
	holdsNone(t, filepath.Join(adaRepo, ".satelle"), secrets...)
	s, err := d.srv.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range s.Events {
		for _, secret := range secrets {
			if strings.Contains(e.Evidence, secret) || strings.Contains(e.Subject, secret) {
				t.Errorf("AC7: ledger event %d holds %q", e.Sequence, secret)
			}
		}
	}
}
