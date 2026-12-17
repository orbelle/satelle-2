package hub

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestOwnerOnlyAndPolicyBinding(t *testing.T) {
	ctx := t.Context()
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(NewHandler(f))
	defer srv.Close()
	client := func(name string) *Client {
		token, err := AddToken(f, "owner", name)
		if err != nil {
			t.Fatal(err)
		}
		c, err := NewClient(srv.URL, token)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	owner := client("owner")
	grant := Command{Op: "principal.add", Item: "agent", Grant: &kernel.Principal{Roles: []string{"owner"}}}
	if _, err := owner.Command(ctx, grant); err != nil {
		t.Fatal(err)
	}
	agent := client("agent")
	grant.Grant.Person = true
	if _, err := owner.Command(ctx, grant); err == nil {
		t.Fatal("existing agent tokens would become person tokens")
	}
	upload := func(text string) string {
		tree, err := owner.UploadPolicy(ctx, map[string][]byte{"satelle.toml": []byte(text)})
		if err != nil {
			t.Fatal(err)
		}
		return tree
	}
	const config = "name='test'\n[members.self]\n"
	apply := Command{Op: "policy.apply", Revision: strings.Repeat("a", 40), Branch: "main", Tree: upload(config)}
	station := apply
	station.Item, station.Epoch = "sto_12345678", 1
	if _, err := agent.Command(ctx, station); err == nil || !strings.Contains(err.Error(), "person with role owner") {
		t.Fatalf("station path must enforce remote ownership before considering a lease: %v", err)
	}
	for _, cmd := range []Command{grant, apply, {Op: "token.add", Item: "owner"}, {Op: "token.rm", Item: factory.BlobDigest([]byte(owner.token))[7:]}, {Op: "token.ls"}} {
		if _, err := agent.Command(ctx, cmd); err == nil {
			t.Fatalf("agent performed %s", cmd.Op)
		}
	}
	before, err := owner.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, tree := range []string{upload("name=''\n"), upload(config + "main='other'"), upload("unknown=true"), factory.BlobDigest(nil)} {
		bad := apply
		bad.Tree = tree
		if _, err := owner.Command(ctx, bad); err == nil {
			t.Fatal("invalid upload accepted")
		}
	}
	if _, err := owner.Command(ctx, apply); err != nil {
		t.Fatal(err)
	}
	changed := apply
	changed.Tree = upload(config + "# changed bytes\n")
	if _, err := owner.Command(ctx, changed); err == nil || !strings.Contains(err.Error(), "already bound") {
		t.Fatal(err)
	}
	changed.Branch, changed.Revision = "other", strings.Repeat("b", 40)
	if _, err := owner.Command(ctx, changed); err == nil {
		t.Fatal("changed branch")
	}
	after, err := owner.Snapshot(ctx)
	if err != nil || after.Head.Seq != before.Head.Seq+1 {
		t.Fatal(err, after.Head)
	}
	event := after.State.Events[after.Head.Seq-1]
	var evidence struct{ Tree, Branch string }
	if event.Subject != apply.Revision || json.Unmarshal([]byte(event.Evidence), &evidence) != nil || evidence.Tree != apply.Tree || evidence.Branch != "main" {
		t.Fatal(event)
	}
}

func TestAC1RemotePolicyApplyAdmitsAnOrchestratorOnlyThroughAnItemsGates(t *testing.T) {
	ctx := t.Context()
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(NewHandler(f))
	defer srv.Close()
	if err := f.AddPrincipal("owner", "orc", kernel.Principal{Roles: []string{factory.OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	token, err := AddToken(f, "owner", "orc")
	if err != nil {
		t.Fatal(err)
	}
	orc, err := NewClient(srv.URL, token)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := orc.UploadPolicy(ctx, map[string][]byte{"satelle.toml": []byte("name='test'\n[members.self]\n")})
	if err != nil {
		t.Fatal(err)
	}
	apply := Command{Op: "policy.apply", Revision: strings.Repeat("a", 40), Branch: "main", Tree: tree}
	if _, err := orc.Command(ctx, apply); err == nil || !strings.Contains(err.Error(), "needs a person with role owner") {
		t.Fatalf("an orchestrator applied with no item: %v", err)
	}
	station := apply
	station.Item = "sto_12345678"
	if _, err := orc.Command(ctx, station); err == nil || !strings.Contains(err.Error(), "sto_12345678 is not an active item at a station whose action is apply") || !strings.Contains(err.Error(), "role owner") {
		t.Fatalf("an orchestrator's apply through an item off its apply station did not name role owner: %v", err)
	}
}
