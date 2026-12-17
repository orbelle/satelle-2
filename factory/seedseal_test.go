package factory_test

import (
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

type personAuth map[string]string

func (a personAuth) Authenticate(bearer string) (string, error) {
	p, _, _, err := a.AuthenticateKind(bearer)
	return p, err
}

func (a personAuth) AuthenticateKind(bearer string) (string, string, *hub.Scope, error) {
	p, ok := a[bearer]
	if !ok {
		return "", "", nil, hub.ErrUnauthenticated
	}
	return p, hub.KindPerson, nil, nil
}

func TestAC2AC5ReplaceBlankAndRetireAcceptASealOneLedgerUpgradedAtTheHub(t *testing.T) {
	data := t.TempDir()
	blank, err := factory.InitOwned(filepath.Join(data, "authority"), "blank", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	owner := func() (string, error) { return "bob", nil }
	ts := httptest.NewServer(hub.Server{Factory: blank, Auth: personAuth{"bob-token": "bob"},
		Blank: &hub.BlankSeed{Owner: owner, Volume: data, Publish: hub.VolumePublish(data)}})
	t.Cleanup(ts.Close)
	local, err := factory.InitOwned(filepath.Join(t.TempDir(), "runtime"), "app", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	factory.ToSealOne(t, local.Dir)
	client, err := hub.NewClient(ts.URL, "bob-token")
	if err != nil {
		t.Fatal(err)
	}
	out, err := client.SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true})
	if err != nil {
		t.Fatalf("AC2: replace-blank with a seal 1 ledger: %v", err)
	}
	snap, err := client.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var tail []string
	for _, e := range snap.State.Events[out.Seeded.Head.Seq:] {
		tail = append(tail, e.Operation)
	}
	if len(tail) != 2 || tail[0] != factory.OpSeal || tail[1] != factory.OpHubSeeded || snap.Position != out.Hosted {
		t.Fatalf("AC2: after the seeded head the hub recorded %v at %+v, want the seal 2 upgrade then hub.seeded at %+v", tail, snap.Position, out.Hosted)
	}
	if _, err := client.Retire(t.Context(), out.Seeded, "host-a"); err != nil {
		t.Fatalf("AC5: retire after the hub's seal upgrade: %v", err)
	}
	snap, err = client.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := factory.HostedRetired(snap.State); !ok || r.Host != "host-a" || r.Seq != out.Seeded.Head.Seq {
		t.Fatalf("AC5: hub.retired %+v %v", r, ok)
	}
}
