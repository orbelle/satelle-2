package integration

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/oidctest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func TestAC7AnAgentSetsUpAHostWithAKeyAndNobodyPresent(t *testing.T) {
	i := install(t)
	i.db = cloudtest.Empty(t)
	issuer := oidctest.New(t, "satelle", "provider-secret-1")
	serverAddr, hubAddr := freeAddress(t), freeAddress(t)
	server, hub := "http://"+serverAddr, "http://"+hubAddr
	migrate := i.command("satelle-hub", "SATELLE_HUB_DATABASE_URL="+i.db.Owner)("migrate", "--server-role", i.db.ServerRole, "--hub-role", i.db.HubRole)
	if out, err := migrate.CombinedOutput(); err != nil {
		t.Fatalf("AC6: migrate: %v\n%s", err, out)
	}
	i.start(i.command("satelle-hub", "SATELLE_HUB_BASE_URL="+hub, "SATELLE_HUB_DATABASE_URL="+i.db.Hub)("serve", "--addr", hubAddr))
	i.start(i.command("satelle-server", "SATELLE_SERVER_BASE_URL="+server, "SATELLE_SERVER_HUB_URL="+hub, "SATELLE_SERVER_SITE_URL=https://site.example",
		"SATELLE_SERVER_DATABASE_URL="+i.db.Server, "SATELLE_SERVER_OIDC_ISSUER="+issuer.URL, "SATELLE_SERVER_OIDC_CLIENT_ID=satelle",
		"SATELLE_SERVER_OIDC_CLIENT_SECRET=provider-secret-1", "SATELLE_SERVER_OIDC_NAMESPACE=stand-in", "SATELLE_SERVER_OWNER_EMAIL=ann@example.com", "SATELLE_SERVER_OWNER_PRINCIPAL=ann")("serve", "--addr", serverAddr))
	i.healthy("satelle-hub", hub)
	i.healthy("satelle-server", server)

	b := browsertest.New(t, nil)
	cloudtest.SignIn(b, issuer, server, cloudtest.Ann, "/")
	i.login(server, b)
	vault := t.TempDir()
	on := func(config string, named ...string) func(args ...string) *exec.Cmd {
		return i.command("satelle", append([]string{"VAULT=" + vault, "XDG_CONFIG_HOME=" + config}, named...)...)
	}
	first := on(filepath.Join(i.home, ".config"))
	run := func(cmd *exec.Cmd) (string, error) {
		out, err := cmd.CombinedOutput()
		i.said.Write(out)
		return strings.TrimSpace(string(out)), err
	}
	ok := func(cmd *exec.Cmd) string {
		t.Helper()
		out, err := run(cmd)
		if err != nil {
			t.Fatalf("%v: %v\n%s", cmd.Args[1:], err, out)
		}
		return out
	}
	machine, _ := os.Hostname()
	newKey := func(name string, more ...string) (private string) {
		t.Helper()
		cmd := first(append([]string{"key", "new", name, "--to", `umask 077; tee "$VAULT/` + name + `"`}, more...)...)
		p, asked := i.confirmed(server, b, cmd)
		mark := regexp.MustCompile(`SHA256:[A-Za-z0-9+/]{43}`).FindString(p.log.String())
		if mark == "" || !strings.Contains(asked.Body, strings.ReplaceAll(mark, "+", "&#43;")) || !strings.Contains(asked.Body, name) || !strings.Contains(asked.Body, machine) {
			t.Errorf("AC1: the page does not show the key %s, %q and %s:\n%s", name, mark, machine, asked.Body)
		}
		if err := cmd.Wait(); err != nil {
			t.Fatalf("AC1: key new: %v\n%s", err, p.log.String())
		}
		private = strings.TrimSpace(string(readBytes(t, filepath.Join(vault, name))))
		if seed, err := base64.StdEncoding.DecodeString(private); err != nil || len(seed) != 32 {
			t.Fatalf("AC1: the store of secrets was given %d bytes, %v", len(seed), err)
		}
		return private
	}
	setup, elsewhere := newKey("setup", "--factory", "trial"), newKey("elsewhere", "--factory", "another")
	if out := ok(first("key", "ls")); !regexp.MustCompile(`(?m)^\s*setup\s+SHA256:\S+\s+factory trial\s+made 20\S+\s+never used$`).MatchString(out) {
		t.Errorf("AC5: key ls says\n%s", out)
	}

	remote := filepath.Join(i.home, "remote")
	i.makeFactory()
	inFactory := func(cmd *exec.Cmd) *exec.Cmd { cmd.Dir = i.factory; return cmd }
	if out := ok(on(remote, "SATELLE_AGENT_SIGNIN_KEY="+elsewhere)("login", server, "--key")); out != "signed in to "+server+" as ann with the key elsewhere" {
		t.Errorf("AC2: login says %s", out)
	}
	if out, err := run(inFactory(on(remote)("join"))); err == nil || !strings.Contains(out, "for the factory another only") {
		t.Errorf("AC7: a key of another factory joins this one: %v\n%s", err, out)
	}
	if out := ok(on(remote)("login", server, "--key", "--key-from", `cat "$VAULT/setup"`)); out != "signed in to "+server+" as ann with the key setup" {
		t.Errorf("AC2: login says %s", out)
	}
	ok(inFactory(on(remote)("join")))
	i.start(inFactory(on(remote)("serve")))
	status := func() string { return ok(inFactory(on(remote)("status"))) }
	i.until("the ledger has reached the hub", func() bool { return strings.Contains(status(), " 0 events still to be sent") })
	if out := status(); !strings.Contains(out, "joined to "+server+" as trial: signed in as ann with the key setup, 0 events") {
		t.Errorf("AC4: status says\n%s", out)
	}
	if read, kept := i.readBack(b, server), i.kept(); len(read) == 0 || !slices.Equal(read, kept[:len(read)]) {
		t.Errorf("AC7: %d events were read back of %d", len(read), len(kept))
	}
	if out := ok(first("key", "ls")); !regexp.MustCompile(`(?m)^\s*setup\s.*last used 20`).MatchString(out) {
		t.Errorf("AC5: after its use, key ls says\n%s", out)
	}
	if page := b.Open(server + "/keys"); !strings.Contains(page.Body, "<td>setup</td>") || !strings.Contains(page.Body, "<td>elsewhere</td>") {
		t.Errorf("AC5: the browser shows\n%s", page.Body)
	}

	if out := ok(first("key", "revoke", "setup")); !strings.Contains(out, "the key setup is revoked") {
		t.Errorf("AC5: key revoke says %s", out)
	}
	if out, err := run(inFactory(on(remote)("join"))); err == nil || !strings.Contains(out, "no longer good") {
		t.Errorf("AC5: the sign-in of a revoked key goes on: %v\n%s", err, out)
	}
	if out, err := run(on(remote, "SATELLE_AGENT_SIGNIN_KEY="+setup)("login", server, "--key")); err == nil || !strings.Contains(out, "the sign-in was refused") {
		t.Errorf("AC7: a revoked key signs in: %v\n%s", err, out)
	}
	ok(on(remote, "SATELLE_AGENT_SIGNIN_KEY="+elsewhere)("login", server, "--key"))
	ok(on(remote)("logout"))
	if _, err := os.Stat(filepath.Join(remote, "satelle", "sign-ins", url.PathEscape(server)+".json")); !os.IsNotExist(err) {
		t.Errorf("AC2: the credential is kept after logout: %v", err)
	}
	said := i.said.String()
	for name, private := range map[string]string{"setup": setup, "elsewhere": elsewhere} {
		if strings.Contains(said, private) {
			t.Errorf("AC1: the private half of %s was printed or logged", name)
		}
		for _, at := range []string{i.factory, commandRoot(t)} {
			if fixtureCommand(t, "grep", "-rqF", "--", private, at).Run() == nil {
				t.Errorf("AC1: the private half of %s is in a file under %s", name, at)
			}
		}
	}
	if !strings.Contains(said, fmt.Sprintf("requests listening on %s", serverAddr)) {
		t.Error("the test kept nothing of what the programs said")
	}
}
