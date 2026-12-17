package hub

import (
	"context"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/pool"
)

func importHub(t *testing.T) (*factory.Factory, func(principal string) *Client) {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("owner", "alice", kernel.Principal{Person: true, Roles: []string{"operator", factory.IntakeRole}}); err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog",
		Stations: map[string]kernel.Station{"backlog": {Next: "done"}, "done": {Terminal: true}}}
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
	proc.Members = map[string]kernel.Member{"self": {}}
	if _, err := f.ApplyPolicy("owner", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, strings.Repeat("b", 40), nil
	}); err != nil {
		t.Fatal(err)
	}
	f.Blobs = blobstore.FS{Dir: t.TempDir()}
	s := httptest.NewTLSServer(Server{Factory: f, CheckBlobs: true})
	t.Cleanup(s.Close)
	return f, func(principal string) *Client {
		token, err := AddToken(f, "owner", principal)
		if err != nil {
			t.Fatal(err)
		}
		c, err := NewClient(s.URL, token)
		if err != nil {
			t.Fatal(err)
		}
		c.http = s.Client()
		return c
	}
}

func TestStoryImportIsOneOwnerHubCommandPerItemAC2(t *testing.T) {
	f, client := importHub(t)
	owner, alice := client("owner"), client("alice")
	ctx := context.Background()
	history := factory.BlobDigest([]byte(`{"format":1,"v1_id":"PRJ-1"}`))
	ins := []factory.Import{
		{V1ID: "PRJ-1", Title: "done in 1.x", Member: "self", Status: "done", History: history},
		{V1ID: "PRJ-2", Title: "open in 1.x", Member: "self", Status: "in_progress", History: history},
	}
	cmd := Command{Op: factory.OpStoryImport, Imports: ins}
	var remote pool.RemoteError
	if _, err := owner.Command(ctx, cmd); !errors.As(err, &remote) || remote.StatusCode != 409 || !strings.Contains(remote.Message, history) {
		t.Fatalf("AC6: an import naming an unrecorded history blob: %v", err)
	}
	if _, err := owner.PutBlob(ctx, []byte(`{"format":1,"v1_id":"PRJ-1"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.Command(ctx, cmd); !errors.As(err, &remote) || remote.StatusCode != 409 || !strings.Contains(remote.Message, "owner") {
		t.Fatalf("AC2: a person other than the owner imported: %v", err)
	}
	rep, err := owner.Command(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	got := rep.Result.Imported
	if len(got) != 2 || got[0].V1ID != "PRJ-1" || got[0].State != factory.StateDone || got[1].State != factory.StateOpen || got[0].Already {
		t.Fatalf("AC2: outcomes %+v", got)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	rows := s.IndexByOperation(factory.OpStoryImport)
	if len(rows) != 2 || rows[0].Item != got[0].ID || rows[1].Item != got[1].ID {
		t.Fatalf("AC2: one story.import event per item: %+v", rows)
	}
	before := s.Sequence
	rep, err = owner.Command(ctx, cmd)
	if err != nil || len(rep.Result.Imported) != 2 || !rep.Result.Imported[0].Already || !rep.Result.Imported[1].Already {
		t.Fatalf("AC7: a second import: %+v %v", rep.Result, err)
	}
	if s, _ := f.Snapshot(); s.Sequence != before {
		t.Fatal("AC7: a second import recorded")
	}
}

func TestStoryImportBlobsAreItsHistoryAndAttachmentsAC6(t *testing.T) {
	h, a, b := factory.BlobDigest([]byte("h")), factory.BlobDigest([]byte("a")), factory.BlobDigest([]byte("b"))
	cmd := Command{Op: factory.OpStoryImport, Imports: []factory.Import{{History: h, Attachments: []factory.ImportAttachment{{SHA256: a}, {SHA256: b, V1SHA256: "not a blob"}}}}}
	if got := cmd.Blobs(); !slices.Equal(got, []string{h, a, b}) {
		t.Fatalf("AC6: blobs %v", got)
	}
}
