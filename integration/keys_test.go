package integration

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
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
	i.start(i.command("satelle-server", "SATELLE_SERVER_BASE_URL="+server, "SATELLE_SERVER_HUB_URL="+hub, "SATELLE_SERVER_SITE_URL=https://site.example",
		"SATELLE_SERVER_DATABASE_URL="+i.db.Server, "SATELLE_SERVER_OIDC_ISSUER="+issuer.URL, "SATELLE_SERVER_OIDC_CLIENT_ID=satelle",
		"SATELLE_SERVER_OIDC_CLIENT_SECRET=provider-secret-1", "SATELLE_SERVER_OIDC_NAMESPACE=stand-in", "SATELLE_SERVER_OWNER_EMAIL=ann@example.com", "SATELLE_SERVER_OWNER_PRINCIPAL=ann",
		"SATELLE_SERVER_HUB_LOGIN="+i.db.HubRole, "SATELLE_SERVER_HUB_PASSWORD="+cloudtest.Password)("serve", "--addr", serverAddr))
	i.healthy("satelle-server", server)
	i.start(i.command("satelle-hub", "SATELLE_HUB_BASE_URL="+hub, "SATELLE_HUB_DATABASE_URL="+i.db.Hub)("serve", "--addr", hubAddr))
	i.healthy("satelle-hub", hub)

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

func TestTwoRemotesWorkWithOneKeyForWorkUntilItIsRevoked(t *testing.T) {
	t.Parallel()
	first := install(t)
	server, b := first.signInService()
	first.makeFactory()
	stage := t.TempDir()
	at := filepath.Join(first.factory, ".satelle")
	for name, text := range map[string]string{
		"scripts/hold":         "#!/bin/sh\nenv >> " + stage + "/step.$SATELLE_ITEM\nwhile [ ! -e " + stage + "/open ]; do sleep 0.1; done\n",
		"scripts/look":         "#!/bin/sh\nenv >> " + stage + "/gate.$SATELLE_ITEM\n",
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\ngates = [\"neat\"]\npass = \"last\"\n[steps.last]\nend = true\n",
		"workflows/rules.toml": "[gates.neat]\ncommand = \"look\"\n[gates.liked]\nperson = \"reader\"\n[[workflows.rule]]\nworkflow = \"asked\"\ncategory = \"letter\"\n[[workflows.rule]]\nworkflow = \"small\"\n",
	} {
		writeFile(t, filepath.Join(at, name), text)
		if strings.HasPrefix(name, "scripts/") {
			if err := os.Chmod(filepath.Join(at, name), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	git(t, first.factory, "add", "--all")
	git(t, first.factory, "commit", "-q", "-m", "Hold")
	bare := filepath.Join(t.TempDir(), "remote.git")
	git(t, first.home, "clone", "-q", "--bare", first.factory, bare)
	git(t, first.factory, "remote", "add", "origin", bare)
	first.ok("apply")
	first.login(server, b)
	first.ok("join")
	prime := first.serve()
	first.until("the owner's host is prime", func() bool { h, found := first.prime(); return found && h.This })

	vault := filepath.Join(t.TempDir(), "remotes")
	cmd := first.command("satelle")("key", "new", "remotes", "--to", "umask 077; cat > "+vault, "--work", "--factory", "trial")
	p, asked := first.confirmed(server, b, cmd)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("AC1: key new: %v\n%s", err, p.log.String())
	}
	if !strings.Contains(asked.Body, "They may join the factory trial, take its work, record what they did and leave.") {
		t.Errorf("AC1: the page does not say what the key can do:\n%s", asked.Body)
	}
	private := strings.TrimSpace(mustRead(t, vault))
	if seed, err := base64.StdEncoding.DecodeString(private); err != nil || len(seed) != 32 {
		t.Fatalf("AC1: the store of secrets was given %d bytes, %v", len(seed), err)
	}
	row := func(used string) {
		t.Helper()
		if out := first.ok("key", "ls"); !regexp.MustCompile(`(?m)^\s*remotes\s+SHA256:\S+\s+factory trial, for work only\s+made 20\S+\s+` + used).MatchString(out) {
			t.Errorf("AC4: key ls says\n%s", out)
		}
	}
	row("never used$")

	remotes := []*installed{first.another(), first.another()}
	var logs []*program
	for _, r := range remotes {
		git(t, r.factory, "remote", "set-url", "origin", bare)
		r.env = append(r.env, "SATELLE_AGENT_SIGNIN_KEY="+private)
		if out := r.ok("login", server, "--key"); out != "signed in to "+server+" as ann with the key remotes, for work only" {
			t.Errorf("AC2: login says %s", out)
		}
		r.ok("join")
		log := r.serve()
		logs = append(logs, log)
		r.until("the remote stands by", func() bool { return strings.Contains(log.log.String(), "and this machine stands by for work") })
	}
	row("last used 20")

	file := filepath.Join(first.home, "story.toml")
	raise := func(title string) string {
		t.Helper()
		writeFile(t, file, fmt.Sprintf("title = %q\ntext = \"a text\"\nrepository = \"trial\"\n", title))
		return first.raise(file)
	}
	ended := func(ids []string) func() bool {
		return func() bool {
			out := first.ok("story", "ls")
			return !slices.ContainsFunc(ids, func(id string) bool { return !strings.Contains(out, id+"  small  last") })
		}
	}
	if out, err := remotes[0].satelle("story", "new", file); err == nil || !strings.Contains(out, "this machine is signed in for work only") {
		t.Errorf("AC2: a person acts at a remote: %v\n%s", err, out)
	}
	if out, err := remotes[0].satelle("key", "ls"); err == nil || !strings.Contains(out, "does not reach the keys") {
		t.Errorf("AC2: a remote lists the keys: %v\n%s", err, out)
	}
	before := []string{raise("one"), raise("two"), raise("three")}
	ran := func(home string, ids []string, kinds ...string) bool {
		for _, id := range ids {
			for _, kind := range kinds {
				env, _ := os.ReadFile(filepath.Join(stage, kind+"."+id))
				if slices.Contains(strings.Split(string(env), "\n"), "HOME="+home) {
					return true
				}
			}
		}
		return false
	}
	first.until("each host does a step", func() bool {
		return ran(first.home, before, "step") && ran(remotes[0].home, before, "step") && ran(remotes[1].home, before, "step") && len(first.status().Runs) == 3
	})
	hosts := first.status().Joined.Hosts
	if len(hosts) != 3 {
		t.Fatalf("AC3: the hosts are %+v", hosts)
	}
	for _, h := range hosts[1:] {
		page := b.Open(fmt.Sprintf("%s/f/trial/?open=machine-%d", server, h.ID)).Body
		if !strings.Contains(page, ">"+cloud.NameOf(hosts, h.ID)+"</button>") || !strings.Contains(page, "<dd>ann (device)</dd>") || h.Signed != cloud.ByDevice {
			t.Errorf("AC3: the page does not name %s, which signed in as a %s", cloud.NameOf(hosts, h.ID), h.Signed)
		}
	}
	writeFile(t, filepath.Join(stage, "open"), "")
	first.until("the stories end", ended(before))

	first.ok("key", "revoke", "remotes")
	for n, r := range remotes {
		r.until("the remote stops", func() bool { return strings.Contains(logs[n].log.String(), "is no longer good") })
	}
	after := []string{raise("four"), raise("five"), raise("six")}
	first.until("the prime does the rest", ended(after))
	for _, r := range remotes {
		if ran(r.home, after, "step", "gate") {
			t.Errorf("AC4: the remote at %s did work after its key was revoked", r.home)
		}
	}
	for _, id := range after {
		if !ran(first.home, []string{id}, "step") || !ran(first.home, []string{id}, "gate") {
			t.Errorf("AC4: the prime did not do both the step and the gate of %s", id)
		}
	}
	if out, err := remotes[0].satelle("login", server, "--key"); err == nil || !strings.Contains(out, "the sign-in was refused") {
		t.Errorf("AC4: a revoked key signs in: %v\n%s", err, out)
	}

	for _, p := range append(logs, prime) {
		first.stop(p)
	}
	said := first.said.String()
	for _, r := range remotes {
		said += r.said.String()
	}
	if strings.Contains(said, private) || !strings.Contains(said, "for work only") {
		t.Error("AC6: the private half was printed or logged, or nothing was kept of what the programs said")
	}
	for _, kind := range []string{"step", "gate"} {
		if seen, _ := filepath.Glob(filepath.Join(stage, kind+".*")); len(seen) != 6 {
			t.Errorf("AC6: %d scripts of a %s wrote their environment", len(seen), kind)
		}
	}
	for _, at := range []string{stage, first.factory, first.home, remotes[0].home, remotes[1].home} {
		out, err := fixtureCommand(t, "grep", "-rlF", "--", private, at).CombinedOutput()
		if exit := new(exec.ExitError); !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Errorf("AC6: the private half is under %s, or it cannot be looked for: %v\n%s", at, err, out)
		}
	}
}
