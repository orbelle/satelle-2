package storetest

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

func Seed(t *testing.T, h Harness) {
	t.Helper()
	store := h.New(t)
	f, err := factory.InitOwnedIn(store, "seeded", Owner)
	if err != nil {
		t.Fatal(err)
	}
	f.Dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(f.Dir, "lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.PutBlob([]byte("seeded blob")); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordDivergence(Owner.Name, `{"why":"a <seeded> & chained event"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.AddToken(f, Owner.Name, Owner.Name); err != nil {
		t.Fatal(err)
	}
	want, err := factory.Load(store)
	if err != nil {
		t.Fatal(err)
	}
	report, err := hub.CheckSeed(f, Owner.Name, true)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range report.Parts {
		names = append(names, p.Name)
	}
	if report.Format != hub.SeedFormat || report.Head != factory.HeadOf(want.Events) ||
		strings.Join(names, " ") != "seed.json state.json events.jsonl tokens/ blobs/" {
		t.Fatalf("%s: the seed renders format %d at %+v with parts %v, want format %d at the store's head %+v",
			h.Name, report.Format, report.Head, names, hub.SeedFormat, factory.HeadOf(want.Events))
	}
	volume, secret := t.TempDir(), strings.Repeat("e", 64)
	handler, err := hub.EmptyVolume(volume, secret, hub.Server{})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()
	client, err := hub.NewClient(srv.URL, secret)
	if err != nil {
		t.Fatal(err)
	}
	pos, err := client.Seed(t.Context(), f, Owner.Name)
	if err != nil {
		t.Fatalf("%s: %v", h.Name, err)
	}
	got, err := factory.ReadSnapshot(filepath.Join(volume, "authority"))
	if err != nil {
		t.Fatal(err)
	}
	if pos != hub.At(want) || hub.At(got) != pos {
		t.Fatalf("%s: seeded at %+v, the hub holds %+v, the store %+v", h.Name, pos, hub.At(got), hub.At(want))
	}
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Fatalf("%s: the hub's state differs from the store's", h.Name)
	}
}
