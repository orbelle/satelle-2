//go:build perf

package ledgerpg

import (
	"context"
	"crypto/sha256"
	"fmt"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/perf"
)

// manifestHash is the CPU of hashing a seal 2 manifest of n entries once,
// as every commit does (factory.sealOver): one line of an ID and two
// digests per item, looked up by sorted ID, after a header that changes
// with every head, so no part of it can be kept from one commit to the
// next.
func manifestHash(n int) time.Duration {
	m := make(factory.Manifest, n)
	ids := make([]string, n)
	for i := range n {
		ids[i] = fmt.Sprintf("sto_%08x", i)
		m[ids[i]] = factory.ItemDigests{Item: fmt.Sprintf("sha256:%064x", i), Stub: fmt.Sprintf("sha256:%064x", n+i)}
	}
	best := time.Duration(1 << 62)
	for range 5 {
		c := perf.Span(func() {
			h := sha256.New()
			var line []byte
			for _, id := range ids {
				e := m[id]
				line = append(append(append(append(append(append(line[:0], id...), ' '), e.Item...), ' '), e.Stub...), '\n')
				h.Write(line)
			}
			h.Sum(nil)
		})
		best = min(best, c.CPU)
	}
	return best
}

func TestAC2TheSameCommandsCostTheSameCPUAt500And20000Items(t *testing.T) {
	span := func(fn func()) time.Duration { return perf.Span(fn).CPU }
	small := measureCommands(t, 500, span, nil)
	large := measureCommands(t, 20000, span, nil)
	seal := manifestHash(large.items) - manifestHash(small.items)
	r := scaleRatio(float64(large.cpu), float64(small.cpu))
	t.Logf("CPU per command: %v at %d items, %v at %d (%.2f times); hashing the seal 2 manifest once costs %v more at %d items", small.cpu, small.items, large.cpu, large.items, r, seal, large.items)
	if r >= 1.5 {
		t.Errorf("AC2: CPU per command is %v at %d items and %v at %d items, %.2f times apart (under 1.5); hashing the seal 2 manifest once costs %v more at %d items, so a seal that does not grow with the factory removes that much", large.cpu, large.items, small.cpu, small.items, r, seal, large.items)
	}
	perf.ReportDuration(t, "cpu-per-command-at-20000-items", large.cpu, 2, 500*time.Microsecond)
	perf.ReportDuration(t, "cpu-per-command-at-500-items", small.cpu, 2, 250*time.Microsecond)
}

func TestAC2TheSameCommandsWriteTheSameWALAt500And20000Items(t *testing.T) {
	small := measureCommands(t, 500, nil, walWritten)
	large := measureCommands(t, 20000, nil, walWritten)
	r := scaleRatio(large.wal, small.wal)
	t.Logf("WAL bytes per command: %.0f at %d items, %.0f at %d (%.2f times)", small.wal, small.items, large.wal, large.items, r)
	if r >= 1.5 {
		t.Errorf("AC2: WAL bytes per command is %.0f at %d items and %.0f at %d items, %.2f times apart (under 1.5)", large.wal, large.items, small.wal, small.items, r)
	}
	perf.ReportBytes(t, "wal-per-command-at-20000-items", uint64(large.wal), 1.5, 4096)
	perf.ReportBytes(t, "wal-per-command-at-500-items", uint64(small.wal), 1.5, 4096)
}

func walWritten(t *testing.T, db *DB) func() float64 {
	t.Helper()
	c := context.Background()
	_, _ = db.pool.Exec(c, "CHECKPOINT")
	var from string
	if err := db.pool.QueryRow(c, `SELECT pg_current_wal_insert_lsn()::text`).Scan(&from); err != nil {
		t.Fatal(err)
	}
	return func() float64 {
		var wal float64
		if err := db.pool.QueryRow(c, `SELECT pg_wal_lsn_diff(pg_current_wal_insert_lsn(), $1::pg_lsn)`, from).Scan(&wal); err != nil {
			t.Fatal(err)
		}
		return wal
	}
}

func TestAC4ACommitOnTheFactoryProfileLedgerCostsAtMostFiveMillisecondsOfCPU(t *testing.T) {
	span := func(fn func()) time.Duration { return perf.Span(fn).CPU }
	cost := measureCommands(t, 800, span, nil)
	t.Logf("CPU per commit on Postgres at %d items, the factory profile's: %v", cost.items, cost.cpu)
	if cost.cpu > 5*time.Millisecond {
		t.Errorf("AC4: a commit at %d items costs %v of CPU (at most 5ms)", cost.items, cost.cpu)
	}
	perf.ReportDuration(t, "cpu-per-commit-at-800-items", cost.cpu, 2, 250*time.Microsecond)
}
