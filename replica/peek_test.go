package replica

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// listing is every entry under dir with its content digest.
func listing(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	check(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		v := d.Type().String()
		if d.Type().IsRegular() {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			v += fmt.Sprintf(" %x", sha256.Sum256(data))
		}
		out[p] = v
		return nil
	}))
	return out
}

// sto_ca6ecd82 AC1 (satelle factory doctor writes nothing): Peek reads and
// verifies a joined replica without taking the view lock, and a damaged
// replica is reported, never quarantined; a local ledger reads as well.
func TestPeekWritesNothing(t *testing.T) {
	f, srv, _ := newHub(t)
	s := join(t, f, srv.URL, "bob")
	dir := s.remote.dir
	os.Remove(s.remote.path("view.lock"))
	before := listing(t, filepath.Dir(dir))
	state, principal, err := Peek(dir)
	check(t, err)
	if principal != "bob" || state.Policy == nil || state.Policy.Revision == "" {
		t.Fatalf("peek: principal %q, policy %+v", principal, state.Policy)
	}
	after := listing(t, filepath.Dir(dir))
	if fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatalf("Peek wrote:\nbefore %v\nafter  %v", before, after)
	}
	check(t, writeAtomic(s.remote.path("replica/head"), []byte("{}")))
	before = listing(t, filepath.Dir(dir))
	if _, _, err := Peek(dir); err == nil {
		t.Fatal("a damaged replica was read")
	}
	if _, err := os.Stat(s.remote.path("replica/QUARANTINED")); err == nil {
		t.Fatal("Peek quarantined the replica")
	}
	if after := listing(t, filepath.Dir(dir)); fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatal("Peek wrote to a damaged replica")
	}
	local, principal, err := Peek(f.Dir)
	check(t, err)
	if principal != "" || local.Policy == nil {
		t.Fatalf("local ledger: %q %+v", principal, local.Policy)
	}
}
