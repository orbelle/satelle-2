package factory

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/blobstore"
)

func TestAC1AttachRecordAppendsOneEventWithStationRoundAndHash(t *testing.T) {
	x := newLeaseFixture(t)
	id := x.ids[0]
	a, err := x.f.Claim("claude", Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.AttachRecord("claude", id, a.Lease.Epoch, "plan", BlobDigest([]byte("never stored")), 12); err == nil {
		t.Fatal("a record whose body is not stored must be refused")
	}
	sum, err := x.f.PutBlob([]byte("the plan"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.AttachRecord("claude", id, a.Lease.Epoch+1, "plan", sum, 8); !errors.Is(err, ErrFenced) {
		t.Fatalf("a record outside the live lease must be fenced: %v", err)
	}
	if _, err := x.f.AttachRecord("claude", id, a.Lease.Epoch, "Plan!", sum, 8); err == nil {
		t.Fatal("an invalid record name must be refused")
	}
	for _, size := range []int64{-1, 0, 7, 9} {
		if _, err := x.f.AttachRecord("claude", id, a.Lease.Epoch, "plan", sum, size); err == nil || !strings.Contains(err.Error(), "holds 8 bytes") {
			t.Fatalf("AC1: a record naming %d bytes for an 8-byte body must be refused: %v", size, err)
		}
	}
	rec, err := x.f.AttachRecord("claude", id, a.Lease.Epoch, "plan", sum, 8)
	if err != nil {
		t.Fatal(err)
	}
	s := x.state()
	var attached []Event
	for _, e := range s.ItemEvents(id) {
		if e.Operation == OpRecordAttached {
			attached = append(attached, e)
		}
	}
	if len(attached) != 1 || attached[0].Station != "code" || !strings.Contains(attached[0].Evidence, `"round":1`) || !strings.Contains(attached[0].Evidence, sum) {
		t.Fatalf("one record event: %+v", attached)
	}
	if got := s.Records(id); len(got) != 1 || got[0] != rec || rec.Station != "code" || rec.Round != 1 || rec.Epoch != a.Lease.Epoch {
		t.Fatalf("records: %+v %+v", got, rec)
	}
}

func TestAC2RecordReadRefusesABodyNotMatchingItsHash(t *testing.T) {
	x := newLeaseFixture(t)
	id := x.ids[0]
	a, _ := x.f.Claim("claude", Claim{Item: id})
	body := []byte("sealed plan")
	sum, err := x.f.PutBlob(body)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := x.f.AttachRecord("claude", id, a.Lease.Epoch, "plan", sum, int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.BlobStore().Put(t.Context(), strings.NewReader("another plan"), sum); !errors.Is(err, blobstore.ErrMismatch) {
		t.Fatalf("a different body under the same hash: %v", err)
	}
	if got, err := ReadRecord(x.f.Blob, rec); err != nil || string(got) != string(body) {
		t.Fatalf("the body is unchanged: %q %v", got, err)
	}
	path := filepath.Join(x.f.Dir, "blobs", blobstore.Hex(sum))
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("edited plan"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRecord(x.f.Blob, rec); !errors.Is(err, ErrRecordMismatch) {
		t.Fatalf("an edited blob must be refused: %v", err)
	}
	served := func(string) ([]byte, error) { return []byte("edited plan"), nil }
	if _, err := ReadRecord(served, rec); !errors.Is(err, ErrRecordMismatch) {
		t.Fatalf("a served body not matching the hash must be refused: %v", err)
	}
}

func TestAC3AC4LatestRecordsAreTheLastOfEachNameAndNameTheMissing(t *testing.T) {
	x := newLeaseFixture(t)
	id := x.ids[0]
	a, _ := x.f.Claim("claude", Claim{Item: id})
	var last Record
	for _, body := range []string{"first", "second"} {
		sum, err := x.f.PutBlob([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		if last, err = x.f.AttachRecord("claude", id, a.Lease.Epoch, "plan", sum, int64(len(body))); err != nil {
			t.Fatal(err)
		}
	}
	found, missing := x.state().LatestRecords(id, []string{"plan", "risk", "plan", "risk"})
	if len(found) != 1 || found[0] != last || len(missing) != 1 || missing[0] != "risk" {
		t.Fatalf("found %+v missing %v", found, missing)
	}
	if cause := MissingRecordsCause("code", missing); !strings.Contains(cause, "code reads the record risk") {
		t.Fatal(cause)
	}
}
