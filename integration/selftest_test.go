package integration

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/replica"
)

// treeDigest is every file under dir with its content's digest: a ledger
// (or a replica) that is unchanged has the same.
func treeDigest(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		lines = append(lines, fmt.Sprintf("%s %x", rel, sha256.Sum256(b)))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// AC1 (story 13): satelle serve --self-test, in a local and in a joined
// control checkout, loads the applied policy at the applied revision, opens
// the ledger (the replica) read-only and verifies its chain and sealed
// snapshot, makes one dry sweep that selects and plans without sending a
// command or launching anything, checks the hub's /v1 protocol version,
// prints what it checked and exits 0; a failure exits 1 naming it. The
// ledger is unchanged in every case.
func TestServeSelfTestChecksTheBuildReadOnly_AC1(t *testing.T) {
	c := newCLI(t)
	x := trainRepo(t, 2, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	runtime := filepath.Join(x.repo, ".satelle", "runtime")
	before := treeDigest(t, runtime)
	out := c.expect(0, x.repo, "serve", "--self-test")
	for _, want := range []string{"ok ledger: the local ledger (this host is the hub) opened read-only", "verified to head", "sealed snapshot matches",
		"ok applied policy: revision " + x.rev[:12], "ok dry sweep", "train release/self: no candidate yet (1 of min 2 waiting",
		a + " at approved: waits for candidate", "no command sent, nothing launched",
		fmt.Sprintf("ok hub protocol: this host is the hub; /v1 protocol %d", hub.Protocol), "self-test: passed"} {
		if !strings.Contains(out, want) {
			t.Errorf("self-test output lacks %q:\n%s", want, out)
		}
	}
	if after := treeDigest(t, runtime); after != before {
		t.Fatalf("the self-test changed the ledger:\n%s\n---\n%s", before, after)
	}

	// Joined: a machine whose replica follows the hub over /v1.
	if err := x.f.AddPrincipal("bob", "m1", kernel.Principal{Roles: []string{factory.DriverRole}}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(hub.NewHandler(x.f))
	t.Cleanup(srv.Close)
	m1 := filepath.Join(x.root, "m1")
	git(t, x.root, "clone", "-q", x.origin, m1)
	token, err := hub.AddToken(x.f, "bob", "m1")
	if err != nil {
		t.Fatal(err)
	}
	if err := replica.Join(t.Context(), filepath.Join(m1, ".satelle", "runtime"), srv.URL, token); err != nil {
		t.Fatal(err)
	}
	hubBefore, joinedBefore := treeDigest(t, runtime), treeDigest(t, filepath.Join(m1, ".satelle"))
	out = c.expect(0, m1, "serve", "--self-test")
	for _, want := range []string{"ok ledger: the joined replica opened read-only", "ok applied policy", "ok dry sweep",
		fmt.Sprintf("ok hub protocol: the hub speaks /v1 protocol %d, as this build does", hub.Protocol), "self-test: passed"} {
		if !strings.Contains(out, want) {
			t.Errorf("joined self-test output lacks %q:\n%s", want, out)
		}
	}
	if treeDigest(t, runtime) != hubBefore || treeDigest(t, filepath.Join(m1, ".satelle")) != joinedBefore {
		t.Fatal("the joined self-test changed the hub's ledger or the replica")
	}

	// Under the install contract: a post-land step runs the staged build's
	// self-test with the environment the train gives its commands
	// (SATELLE_ITEM names the candidate). The self-test only reads, so it
	// runs there; serve itself stays refused under an item's lease.
	postLand := []string{"SATELLE_ITEM=" + a, "SATELLE_SHA=" + x.rev, "SATELLE_MAIN=main", "SATELLE_REMOTE=origin",
		"SATELLE_CONTROL=" + x.repo, "SATELLE_DRIVER_BIN=" + c.bin}
	code, stdout, stderr := c.exec(x.repo, "", postLand, "serve", "--self-test")
	if code != 0 || !strings.Contains(stdout, "self-test: passed") {
		t.Fatalf("self-test under a post-land step's environment: exit %d\n%s%s", code, stdout, stderr)
	}
	if code, stdout, stderr := c.exec(x.repo, "", postLand, "serve", "--once"); code == 0 || !strings.Contains(stdout+stderr, "serve is the driver") {
		t.Fatalf("serve under an item's lease: exit %d\n%s%s", code, stdout, stderr)
	}
	if treeDigest(t, runtime) != hubBefore {
		t.Fatal("the self-test under a post-land step changed the ledger")
	}

	// A damaged replica fails the ledger check and is left as it is: no
	// quarantine marker, no lock taken, no recovery rename.
	hubJSON := filepath.Join(m1, ".satelle", "runtime", "replica", "hub.json")
	writeFile(t, hubJSON, "{not json")
	damaged := treeDigest(t, filepath.Join(m1, ".satelle"))
	code, stdout, stderr = c.exec(m1, "", nil, "serve", "--self-test")
	if code != 1 || !strings.Contains(stdout+stderr, "FAIL ledger") {
		t.Fatalf("self-test on a damaged replica: exit %d\n%s%s", code, stdout, stderr)
	}
	if treeDigest(t, filepath.Join(m1, ".satelle")) != damaged {
		t.Fatal("a failing self-test changed the damaged replica")
	}
	if _, err := os.Stat(filepath.Join(m1, ".satelle", "runtime", "replica", "QUARANTINED")); !os.IsNotExist(err) {
		t.Fatalf("the self-test quarantined the replica: %v", err)
	}

	// A control checkout without the applied revision: the policy check fails.
	other := filepath.Join(x.root, "other")
	git(t, x.root, "init", "-q", "-b", "main", other)
	b, _ := os.ReadFile(filepath.Join(x.repo, ".satelle", "satelle.toml"))
	writeFile(t, filepath.Join(other, ".satelle", "satelle.toml"), string(b))
	if err := os.CopyFS(filepath.Join(other, ".satelle", "runtime"), os.DirFS(runtime)); err != nil {
		t.Fatal(err)
	}
	copied := treeDigest(t, filepath.Join(other, ".satelle", "runtime"))
	code, stdout, stderr = c.exec(other, "", nil, "serve", "--self-test")
	if code != 1 || !strings.Contains(stdout+stderr, "FAIL applied policy") || !strings.Contains(stdout+stderr, "self-test failed: applied policy") {
		t.Fatalf("self-test without the applied revision: exit %d\n%s%s", code, stdout, stderr)
	}
	if treeDigest(t, filepath.Join(other, ".satelle", "runtime")) != copied {
		t.Fatal("a failing self-test changed the ledger")
	}
}
