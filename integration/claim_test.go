package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/pelletier/go-toml/v2"
)

// hubSettings reads a checkout's .satelle/hub.local.toml.
func hubSettings(t *testing.T, repo string) (policy.HubSettings, string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repo, ".satelle", "hub.local.toml"))
	if err != nil {
		t.Fatal(err)
	}
	var s policy.HubSettings
	if err := toml.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	return s, string(raw)
}

// AC3: against satelle-server on an empty volume, satelle login stores the
// credential under (<base>/v1, configured principal) from the token
// response and does not join; satelle hub seed URL then seeds with that
// credential (no hub token add, no tokens/ uploaded), retires the local
// writer, joins with auth = "login" and pulls the replica, and the next
// satelle sync shows the same head.
func TestSeedBySignIn(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	config := testutil.TempDir(t)
	c.env = append(c.env, "XDG_CONFIG_HOME="+config)
	repo := controlCheckout(t, c)
	project := filepath.Join(repo, ".satelle")
	owner := snapshotOf(t, project).Events[0].Actor
	d := startDevHubOn(t, testutil.TempDir(t), owner)
	base := d.ts.URL
	retired := filepath.Join(project, "runtime", "RETIRED")

	// Seeding before signing in is refused and retires nothing.
	if code, _, msg := c.exec(repo, "", nil, "hub", "seed", base, "--ca", d.ca); code != 2 || !strings.Contains(msg, "satelle login "+base) {
		t.Fatalf("AC3: seed before login: exit %d %s", code, msg)
	}
	if _, err := os.Stat(retired); !os.IsNotExist(err) {
		t.Fatalf("AC3: a refused seed retired the local writer: %v", err)
	}

	code, out, errOut := d.login(c, repo, &signInBob)
	if code != 0 || !strings.Contains(out, "Signed in to "+base+" as "+owner+"\n") || !strings.Contains(out, "awaits its owner") {
		t.Fatalf("AC3: login against the waiting hub: exit %d\n%s%s\n%s", code, out, errOut, d.logs.String())
	}
	creds := credentials(t, config)
	if len(creds) != 1 || creds[0].Resource != base+"/v1" || creds[0].Principal != owner || creds[0].Kind != "person" {
		t.Fatalf("AC3: hubs.toml entries %+v", creds)
	}
	if _, err := os.Stat(filepath.Join(project, "hub.local.toml")); !os.IsNotExist(err) {
		t.Fatalf("AC3: login joined a hub awaiting its owner: %v", err)
	}
	if !d.srv.AwaitingOwner() {
		t.Fatal("AC3: the hub stopped awaiting its owner at sign-in")
	}

	out = c.expect(0, repo, "hub", "seed", base, "--ca", d.ca)
	if !strings.Contains(out, "seeded ") || !strings.Contains(out, "local writer retired") || !strings.Contains(out, d.head()) {
		t.Fatalf("AC3: hub seed printed %q, want the seed and the hub's head %q", out, d.head())
	}
	if target, err := os.ReadFile(retired); err != nil || string(target) != base {
		t.Errorf("AC3: the local writer is not retired to the hub: %q %v", target, err)
	}
	if entries, _ := os.ReadDir(filepath.Join(d.data, "authority", "tokens")); len(entries) != 0 {
		t.Errorf("AC3: the seed carried token files: %d", len(entries))
	}
	settings, raw := hubSettings(t, repo)
	if settings.Hub != base || settings.Auth != "login" || settings.TokenFile != "" || strings.Contains(raw, "token_file") {
		t.Errorf("AC3: hub.local.toml:\n%s", raw)
	}
	if _, err := os.Stat(filepath.Join(project, "runtime", "hub.token")); !os.IsNotExist(err) {
		t.Errorf("AC3: a sign-in seed wrote hub.token: %v", err)
	}
	if _, err := os.Stat(filepath.Join(project, "runtime", "replica")); err != nil {
		t.Errorf("AC3: no initial replica: %v", err)
	}
	if out := c.expect(0, repo, "sync"); !strings.Contains(out, d.head()) {
		t.Errorf("AC3: sync printed %q, want the same head %q", out, d.head())
	}
	c.expect(0, repo, "story", "list")
	// AC5: seeding cannot reopen.
	if code, _, _ := c.exec(repo, "", nil, "hub", "seed", base, "--ca", d.ca); code == 0 {
		t.Error("AC5: a second hub seed succeeded")
	}
	if strings.Contains(d.logs.String(), creds[0].AccessToken) {
		t.Error("the access token appears in satelle-server's log")
	}
}

// AC4: in a control checkout with no local ledger, satelle hub init URL
// starts a blank schema 3 ledger at the hub owned by the configured
// principal (owner, operator, intake) and joins the checkout in sign-in
// mode, as hub seed does.
func TestHubInitBySignIn(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	config := testutil.TempDir(t)
	c.env = append(c.env, "XDG_CONFIG_HOME="+config)
	repo := controlCheckout(t, c)
	owner := snapshotOf(t, filepath.Join(repo, ".satelle")).Events[0].Actor
	commit(t, repo, "satelle")
	clone := filepath.Join(testutil.TempDir(t), "press")
	git(t, repo, "clone", "-q", repo, clone)
	if held, err := factory.HasLedger(filepath.Join(clone, ".satelle", "runtime")); err != nil || held {
		t.Fatalf("the fresh clone holds a local ledger: %v %v", held, err)
	}
	d := startDevHubOn(t, testutil.TempDir(t), owner)
	base := d.ts.URL

	code, out, errOut := d.login(c, clone, &signInBob)
	if code != 0 || !strings.Contains(out, "awaits its owner") {
		t.Fatalf("AC4: login: exit %d\n%s%s", code, out, errOut)
	}
	// A checkout with a local ledger seeds it instead.
	if code, _, msg := c.exec(repo, "", nil, "hub", "init", base, "--ca", d.ca); code != 2 || !strings.Contains(msg, "satelle hub seed") {
		t.Errorf("AC4: hub init over a local ledger: exit %d %s", code, msg)
	}
	out = c.expect(0, clone, "hub", "init", base, "--ca", d.ca)
	if !strings.Contains(out, "initialised ") || !strings.Contains(out, "owner "+owner) || !strings.Contains(out, d.head()) {
		t.Fatalf("AC4: hub init printed %q", out)
	}
	s, err := d.srv.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	p := s.Authority[owner]
	if !s.Blank || s.Schema != 3 || len(s.Authority) != 1 || !p.Person || strings.Join(p.Roles, ",") != "owner,operator,intake" {
		t.Fatalf("AC4: the hub's ledger: blank %v schema %d authority %+v", s.Blank, s.Schema, s.Authority)
	}
	settings, raw := hubSettings(t, clone)
	if settings.Hub != base || settings.Auth != "login" || settings.TokenFile != "" {
		t.Errorf("AC4: hub.local.toml:\n%s", raw)
	}
	if out := c.expect(0, clone, "sync"); !strings.Contains(out, d.head()) {
		t.Errorf("AC4: sync printed %q, want %q", out, d.head())
	}
	// The owner raises the first story through the hub (role intake).
	c.run(clone, true, "+++\ntitle='first'\n+++\n## Intent\nStart\n", "story", "new", "-")
	if out := c.expect(0, clone, "story", "list"); !strings.Contains(out, "first") {
		t.Errorf("AC4: story list after init: %q", out)
	}
	// AC5: init cannot reopen.
	if code, _, _ := c.exec(clone, "", nil, "hub", "init", base, "--ca", d.ca); code == 0 {
		t.Error("AC5: a second hub init succeeded")
	}
}

// AC7: docs/HOSTING.md describes the shipped claim, seed and init by
// sign-in, not a future one.
func TestHostingDocumentsClaim(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "HOSTING.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	for _, want := range []string{
		"never reads\n`SATELLE_SEED_TOKEN`", "`503` `awaiting owner`", "**pending owner**",
		"`GET /v1/seed`, `POST /v1/seed/sha256:<digest>`", "`POST /v1/init`",
		"`401` without a valid bearer and `403` to any\n  account but the pending owner",
		"no\n  `tokens/` directory", "unless\n  satelle-server was started with `--token-files`",
		"roles `owner`, `operator` and `intake`", "seeding never reopens",
		"satelle hub seed \"$URL\" [--ca FILE]", "`satelle hub init \"$URL\"`",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("AC7: docs/HOSTING.md does not describe %q", want)
		}
	}
	if strings.Contains(doc, "it refuses an empty volume until claiming by sign-in") {
		t.Error("AC7: docs/HOSTING.md still says satelle-server refuses an empty volume")
	}
}
