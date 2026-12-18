package integration

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/replica"
)

func TestAC2HostedAdministration(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, project, first := appliedRepo(t, c)
	flow := strings.Replace(deliveryPolicy, `start = "code"`, `start = "backlog"`, 1)
	flow = strings.Replace(flow, "[stations]", `[stations]
backlog = { gates = ["shape"], next = "code" }`, 1)
	writeFile(t, filepath.Join(project, "workflows", "delivery.toml"), flow)
	writeFile(t, filepath.Join(project, "gates.toml"), `[gates]
scope = { kind = "check", builtin = "scope" }
unit = { kind = "check", command = "test" }
shape = { kind = "check", builtin = "fields", fields = [{field = "intent", op = "present"}] }
`)
	rev := commit(t, repo, "policy")
	dir := filepath.Join(project, "runtime")
	f, err := factory.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := f.PutBlob([]byte("trial evidence"))
	if err != nil {
		t.Fatal(err)
	}
	owner := snapshotOf(t, project).Events[0].Actor
	key := strings.TrimSpace(c.expect(0, repo, "hub", "token", "add", owner))
	credential := writeTemp(t, key+"\n")
	secret := strings.Repeat("b", 64)
	volume := testutil.TempDir(t)
	url, ca, stop := startHub(t, c, repo, volume, secret)
	seed := func(code int, file string) {
		t.Helper()
		c.expect(code, repo, "hub", "seed", url, "--token-file", file, "--ca", ca)
	}
	seed(2, credential)
	c.expect(0, repo, "hub", "token", "ls")
	before := snapshotOf(t, project)
	file := writeTemp(t, secret)
	seed(0, file)
	seed(2, file)
	if _, err := f.NewStory(owner, factory.StoryFile{Title: "split brain"}); err == nil || !strings.Contains(err.Error(), "retired") {
		t.Fatal(err)
	}
	client, err := hub.NewClientCA(url, key, ca)
	if err != nil {
		t.Fatal(err)
	}
	data, err := client.Blob(t.Context(), sum)
	if err != nil || string(data) != "trial evidence" {
		t.Fatal(err)
	}
	c.expect(1, repo, "hub", "join", url, "--token-file", credential)
	c.expect(0, repo, "hub", "join", url, "--token-file", credential, "--ca", ca)
	c.expect(0, repo, "sync")
	state, err := replica.Snapshot(dir)
	if err != nil || hub.At(state) != hub.At(before) {
		t.Fatal("head changed", err)
	}

	c.expect(0, repo, "principal", "add", "extra", "--kind", "agent", "--roles", "developer")
	c.expect(0, repo, "principal", "add", "extra", "--kind", "agent", "--roles", "developer,intake")
	extra := strings.TrimSpace(c.expect(0, repo, "hub", "token", "add", "extra"))
	id := factory.BlobDigest([]byte(extra))[7:]
	list := c.expect(0, repo, "hub", "token", "ls")
	if !strings.Contains(list, id+" extra") || strings.Contains(list, extra) {
		t.Fatal("bad token list")
	}
	clone := filepath.Join(testutil.TempDir(t), "agent")
	git(t, repo, "clone", "-q", repo, clone)
	c.expect(0, clone, "hub", "join", url, "--token-file", writeTemp(t, extra), "--ca", ca)
	for _, args := range [][]string{{"hub", "token", "add", owner}, {"hub", "token", "ls"}, {"hub", "token", "rm", id}, {"principal", "add", "other", "--kind", "person", "--roles", "owner"}, {"policy", "apply", "main"}} {
		c.expect(2, clone, args...)
	}
	git(t, repo, "switch", "-qc", "candidate")
	writeFile(t, filepath.Join(project, "satelle.toml"), "name='candidate'\n[members.self]\n")
	commit(t, repo, "not merged")
	c.expect(2, repo, "policy", "apply", "HEAD")
	git(t, repo, "switch", "-q", "main")
	c.expect(0, repo, "policy", "apply", "main")
	c.expect(0, clone, "sync")
	state, err = replica.Snapshot(filepath.Join(clone, ".satelle", "runtime"))
	if err != nil || state.Policy == nil || state.Policy.Revision != rev || state.Items[first].Station != "backlog" {
		t.Fatal("policy not replicated", err)
	}
	// An independent local ledger applies the very same Git commit.
	local := filepath.Join(testutil.TempDir(t), "control")
	git(t, repo, "clone", "-q", repo, local)
	localProject := filepath.Join(local, ".satelle")
	if _, err := factory.InitOwned(filepath.Join(localProject, "runtime"), "app", factory.Owner{Name: owner, OSUser: owner}); err != nil {
		t.Fatal(err)
	}
	c.expect(0, local, "principal", "add", "claude", "--kind", "agent", "--roles", "developer,intake")
	c.expect(0, local, "policy", "apply", "main")
	if !reflect.DeepEqual(snapshotOf(t, localProject).Policy, state.Policy) {
		t.Fatal("different applied policies")
	}
	raised := strings.TrimSpace(c.run(clone, true, "+++\ntitle='new machine'\n+++\n## Intent\nShare this\n", "story", "new", "-"))
	c.expect(0, repo, "sync")
	state, err = replica.Snapshot(dir)
	if err != nil || state.Items[raised] == nil || !state.Items[raised].AwaitsConfirmation() || state.Items[raised].Station != "" || len(eventsOf(state, factory.OpGateResult, raised)) != 0 {
		t.Fatal("a story raised by an intake agent did not wait unconfirmed", err)
	}
	c.expect(0, repo, "story", "confirm", raised)
	c.expect(0, repo, "sync")
	state, err = replica.Snapshot(dir)
	if err != nil || state.Items[raised] == nil || state.Items[raised].AwaitsConfirmation() || state.Items[raised].Station != "code" || len(eventsOf(state, factory.OpGateResult, raised)) != 1 {
		t.Fatal("hosted intake did not run on the owner's confirmation", err)
	}
	c.expect(0, repo, "hub", "token", "rm", id)
	c.expect(2, clone, "sync")
	stop()
	// The same volume must resume without a seed secret or checkout.
	next, nextCA, _ := startHub(t, c, volume, volume, "")
	restarted, err := hub.NewClientCA(next, key, nextCA)
	if err != nil {
		t.Fatal(err)
	}
	live, err := restarted.Snapshot(t.Context())
	if err != nil || live.State.Items[raised] == nil || live.Hub != before.HubID {
		t.Fatal("restart lost the authority", err)
	}
}

func TestHubTransportRefusals(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	dir := testutil.TempDir(t)
	for _, op := range []string{"join", "seed"} {
		if out := c.expect(1, dir, "hub", op, "http://127.0.0.1:1234", "--token-file", "unused"); !strings.Contains(out, "require HTTPS") {
			t.Fatal(out)
		}
	}
	for _, args := range [][]string{{"--addr", "127.0.0.1:0"}, {"--addr", ":8080"}, {"--behind-proxy", "--addr", "0.0.0.0:0"}, {"--behind-proxy", "--addr", "203.0.113.10:0"}, {"--behind-proxy", "--addr", "[::1]:0"}, {"--behind-proxy", "--addr", "[fdaa::2]:0"}, {"--behind-proxy", "--tls-cert", "a", "--tls-key", "b"}} {
		out := c.expect(1, dir, append([]string{"hub", "serve", "--data", dir}, args...)...)
		if !strings.Contains(out, "--behind-proxy") {
			t.Fatal(out)
		}
	}
}
