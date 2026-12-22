package serverload

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
)

type snapshotAnswer struct {
	status int
	bytes  int64
	seq    uint64
	err    error
}

func readSnapshot(t *testing.T, url, token string) snapshotAnswer {
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url+hub.SnapshotPath, nil)
	if err != nil {
		return snapshotAnswer{err: err}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Satelle-Protocol", strconv.Itoa(hub.Protocol))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return snapshotAnswer{err: err}
	}
	defer resp.Body.Close()
	a := snapshotAnswer{status: resp.StatusCode}
	if resp.StatusCode != http.StatusOK {
		a.bytes, a.err = io.Copy(io.Discard, resp.Body)
		return a
	}
	counted := &countingReader{r: resp.Body}
	var rep hub.Reply
	if err := json.NewDecoder(counted).Decode(&rep); err != nil {
		a.bytes, a.err = counted.n, fmt.Errorf("the snapshot was cut after %d bytes: %w", counted.n, err)
		return a
	}
	a.bytes = counted.n
	if rep.State == nil {
		a.err = fmt.Errorf("the snapshot carries no state: %s", rep.Error)
		return a
	}
	a.seq = rep.State.Sequence
	return a
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func TestAC3TenConcurrentSnapshotsLeaveA1GBServerRunningEachCompletedOrAnswered503(t *testing.T) {
	l := Production
	l.Events, l.Stories, l.StateBytes, l.SeedBytes = 53_000, 2_000, 24<<20, 0
	l.CPUs = 1
	dir := t.TempDir()
	bin := filepath.Join(dir, "satelle-server")
	if err := Build(t.Context(), bin, "test"); err != nil {
		t.Fatal(err)
	}
	lg, err := Generate(filepath.Join(dir, "ledger"), l)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Start(t.Context(), bin, l)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	pgtest.CheckDataInMemory(t, s.postgres)
	if s.MemoryLimit != 1<<30 {
		t.Fatalf("AC3: satelle-server runs with a %d byte memory limit, want 1 GiB", s.MemoryLimit)
	}
	if _, err := Seed(t.Context(), s.URL, s.Tokens.Owner, lg); err != nil {
		t.Fatalf("AC3: %v\n%s", err, s.Logs())
	}
	seeded := s.Memory()
	answers := make([]snapshotAnswer, 10)
	var wg sync.WaitGroup
	for i := range answers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers[i] = readSnapshot(t, s.URL, s.Tokens.Owner)
		}()
	}
	wg.Wait()
	completed, refused := 0, 0
	for i, a := range answers {
		switch {
		case a.err == nil && a.status == http.StatusOK && a.seq >= uint64(lg.Events):
			completed++
		case a.err == nil && a.status == http.StatusServiceUnavailable:
			refused++
		default:
			t.Errorf("AC3: snapshot %d neither completed nor was answered 503: status %d after %d bytes at event %d: %v", i, a.status, a.bytes, a.seq, a.err)
		}
	}
	mem := s.Memory()
	t.Logf("AC3: %d snapshots completed and %d were answered 503; memory peak %s after the seed, %s after the snapshots, of %s", completed, refused, mib(seeded.Peak), mib(mem.Peak), mib(s.MemoryLimit))
	if !s.Running(t.Context()) || mem.OOMKills > 0 {
		t.Fatalf("AC3: satelle-server is not running after ten snapshots (running %v, OOM kills %d):\n%s", s.Running(t.Context()), mem.OOMKills, s.Logs())
	}
	if completed == 0 {
		t.Fatalf("AC3: no snapshot completed:\n%s", s.Logs())
	}
	if after := readSnapshot(t, s.URL, s.Tokens.Owner); after.err != nil || after.status != http.StatusOK {
		t.Fatalf("AC3: a snapshot after the ten answered %d: %v", after.status, after.err)
	}
}
