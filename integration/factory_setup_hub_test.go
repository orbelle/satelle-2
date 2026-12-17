package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAC7SetupJoinsTheHubTheRepositoryNamesAndCreatesNoSecondLedger(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	config := testutil.TempDir(t)
	c.env = append(c.env, "XDG_CONFIG_HOME="+config)
	repo := controlCheckout(t, c)
	owner := snapshotOf(t, filepath.Join(repo, ".satelle")).Events[0].Actor
	commit(t, repo, "satelle")
	seeder := filepath.Join(testutil.TempDir(t), "press")
	git(t, repo, "clone", "-q", repo, seeder)
	d := startDevHubOn(t, testutil.TempDir(t), owner)
	url := d.ts.URL
	if code, out, errOut := d.login(c, seeder, &signInBob); code != 0 {
		t.Fatalf("login: exit %d\n%s%s", code, out, errOut)
	}
	c.expect(0, seeder, "hub", "init", url, "--ca", d.ca)
	seeded, err := d.srv.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}

	settings := filepath.Join(repo, ".satelle", "satelle.toml")
	writeFile(t, settings, strings.Replace(read(t, settings), "mode = \"observe\"\n", "mode = \"observe\"\nhub = \""+url+"\"\n", 1))
	commit(t, repo, "name the hub")
	host := filepath.Join(testutil.TempDir(t), "nuc")
	git(t, repo, "clone", "-q", repo, host)
	runtime := filepath.Join(host, ".satelle", "runtime")
	trust := "SSL_CERT_FILE=" + d.ca

	code, out, errOut := c.exec(host, "", []string{"XDG_CONFIG_HOME=" + testutil.TempDir(t), trust}, "factory", "setup")
	if code != 2 || !strings.Contains(out, "ledger: needs a person: satelle.toml names the factory's hub "+url+", so its ledger is there and setup creates none here") ||
		!strings.Contains(out, "satelle login "+url) {
		t.Fatalf("setup without a sign-in: exit %d\n%s%s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(runtime, "state.json")); !os.IsNotExist(err) {
		t.Fatalf("setup without a sign-in created a ledger: %v", err)
	}

	code, out, errOut = c.exec(host, "", []string{trust}, "factory", "setup")
	t.Logf("setup with a sign-in: exit %d\n%s%s", code, out, errOut)
	if !strings.Contains(out, "ledger: done: joined the factory's hub "+url+" as "+owner+" (the ledger is there; none created here)") {
		t.Fatalf("setup did not join the hub:\n%s%s", out, errOut)
	}
	if _, err := os.Stat(filepath.Join(runtime, "state.json")); !os.IsNotExist(err) {
		t.Fatalf("setup created a second ledger: %v", err)
	}
	if settings, raw := hubSettings(t, host); settings.Hub != url {
		t.Fatalf("hub.local.toml:\n%s", raw)
	}
	after, err := d.srv.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if after.HubID != seeded.HubID {
		t.Fatalf("the hub's ledger changed identity: %s -> %s", seeded.HubID, after.HubID)
	}
	_, out, _ = c.exec(host, "", []string{trust}, "factory", "setup")
	if !strings.Contains(out, "ledger: already done: this checkout has joined the factory's hub "+url) {
		t.Fatalf("a second setup:\n%s", out)
	}
}
