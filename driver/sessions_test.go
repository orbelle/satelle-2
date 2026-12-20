package driver

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hook"
)

type retired struct {
	f   *factory.Factory
	d   *Driver
	id  string
	dir string
}

func endedSession(t *testing.T) retired {
	t.Helper()
	f, id, _ := leasedStory(t)
	d := &Driver{Factory: f, Control: t.TempDir()}
	dir := hook.SessionDir(d.runtime(), id, 1)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return retired{f: f, d: d, id: id, dir: dir}
}

func (r retired) retire(t *testing.T) (factory.SessionLog, []byte, *factory.State) {
	t.Helper()
	if fenced := r.d.retireSession(r.id, 1, r.dir); fenced {
		t.Fatal("AC3: the retirement was fenced")
	}
	if _, err := os.Lstat(r.dir); !os.IsNotExist(err) {
		t.Fatalf("AC3: the session directory is still there: %v", err)
	}
	s, err := r.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	l, ok := s.SessionLogOf(r.id, 1)
	if !ok {
		t.Fatal("AC3: the session's log is not recorded on the item")
	}
	body, err := r.f.Blob(l.Log)
	if err != nil {
		t.Fatalf("AC3: the stored log %s is not reachable: %v", l.Log, err)
	}
	return l, body, s
}

func TestSessionDirAC3AC4ThePreviousLogTailComesFromTheDirectoryThenFromTheBlobOnceSwept(t *testing.T) {
	r := endedSession(t)
	log := "fake agent: started\nfake agent: worked\nfake agent: the last line\n"
	if err := os.WriteFile(filepath.Join(r.dir, hook.SessionLogFile), []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := r.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if got := previousLogTail(s, r.f.Blob, r.d.runtime(), r.id, 1); !strings.HasSuffix(got, "the last line") {
		t.Fatalf("AC4: before the sweep the tail is %q", got)
	}
	l, body, s := r.retire(t)
	if string(body) != log || l.Bytes != len(log) || l.Dropped != 0 || l.Withheld != "" {
		t.Fatalf("AC3: stored %+v: %q", l, body)
	}
	if got := previousLogTail(s, r.f.Blob, r.d.runtime(), r.id, 1); !strings.HasSuffix(got, "the last line") || !strings.Contains(got, "started") {
		t.Fatalf("AC3: after the sweep the tail from the blob is %q", got)
	}
	if got := previousLogTail(s, nil, r.d.runtime(), r.id, 1); got != "" {
		t.Fatalf("AC3: with no blob reader the tail is %q", got)
	}
}

func TestSessionDirAC3ALinkedSessionLogIsWithheldNotFollowed(t *testing.T) {
	links := map[string]func(target, link string) error{"symlink": os.Symlink, "hard link": os.Link}
	for name, link := range links {
		t.Run(name, func(t *testing.T) {
			r := endedSession(t)
			secret := filepath.Join(r.d.runtime(), "drafts", "other.md")
			if err := os.MkdirAll(filepath.Dir(secret), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(secret, []byte("another session's draft\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := link(secret, filepath.Join(r.dir, hook.SessionLogFile)); err != nil {
				t.Fatal(err)
			}
			l, body, s := r.retire(t)
			if len(body) != 0 || l.Withheld == "" || l.Bytes != 0 {
				t.Fatalf("AC3: a %s session.log was stored as %+v: %q", name, l, body)
			}
			if got := previousLogTail(s, r.f.Blob, r.d.runtime(), r.id, 1); got != "" {
				t.Fatalf("AC3: the next session's tail carries %q", got)
			}
			if b, err := os.ReadFile(secret); err != nil || string(b) != "another session's draft\n" {
				t.Fatalf("AC3: the link's target was touched: %q %v", b, err)
			}
		})
	}
}

func TestSessionDirAC3ALogOverTheBlobLimitKeepsItsTailAndTheDirectoryIsRemoved(t *testing.T) {
	r := endedSession(t)
	head, end := []byte("HEAD-OF-THE-LOG\n"), []byte("fake agent: the last line\n")
	log := append(append(head, bytes.Repeat([]byte("x"), blobstore.MaxSize)...), end...)
	if err := os.WriteFile(filepath.Join(r.dir, hook.SessionLogFile), log, 0o600); err != nil {
		t.Fatal(err)
	}
	l, body, _ := r.retire(t)
	if len(body) != blobstore.MaxSize || !bytes.HasSuffix(body, end) || bytes.Contains(body, head) {
		t.Fatalf("AC3: stored %d bytes, ends with the tail %v", len(body), bytes.HasSuffix(body, end))
	}
	if l.Bytes != len(log) || l.Dropped != int64(len(log)-blobstore.MaxSize) {
		t.Fatalf("AC3: recorded %+v for a log of %d bytes", l, len(log))
	}
}
