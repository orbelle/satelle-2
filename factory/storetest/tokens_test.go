package storetest

import (
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestTokenListOnAFactoryWhoseLedgerIsInAStoreNeedsNoLockFile(t *testing.T) {
	mem := NewMemStore()
	if _, err := factory.InitOwnedIn(mem, "app", Owner); err != nil {
		t.Fatal(err)
	}
	f := &factory.Factory{Store: mem, Dir: t.TempDir()}
	if err := f.AddPrincipal(Owner.Name, "robot", kernel.Principal{Roles: []string{"worker"}}); err != nil {
		t.Fatal(err)
	}
	id := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if err := f.ChangeToken(Owner.Name, factory.Token{ID: id, Principal: "robot"}, false); err != nil {
		t.Fatal(err)
	}
	tokens, err := f.ListTokens(Owner.Name)
	if err != nil || len(tokens) != 1 || tokens[0].ID != id || tokens[0].Principal != "robot" {
		t.Fatalf("token ls on a factory whose ledger is in a store: %+v %v", tokens, err)
	}
	if _, err := f.ListTokens("robot"); err == nil {
		t.Fatal("token ls by a principal who is not the owner was answered")
	}
}
