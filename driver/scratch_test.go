package driver

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/kernel"
)

type logBuffer struct{ lines []string }

func (b *logBuffer) Write(p []byte) (int, error) {
	b.lines = append(b.lines, strings.TrimSpace(string(p)))
	return len(p), nil
}

func (b *logBuffer) String() string { return strings.Join(b.lines, "\n") }

func TestAC1TheDriverSweepRemovesCheckDirectoriesOlderThanTheLongestGateTimeout(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	dir := func(name string, age time.Duration) string {
		path := filepath.Join(root, name)
		for _, sub := range []string{"tree", "go-build42/b001", "TestSomething7/001"} {
			if err := os.MkdirAll(filepath.Join(path, sub), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(path, "check.lock"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
		return path
	}
	stale := dir(gate.ScratchPrefix+"stale", 40*time.Minute)
	recent := dir(gate.ScratchPrefix+"recent", 20*time.Minute)
	var log logBuffer
	d := &Driver{Scratch: root, Log: &log}
	p := &kernel.Process{}
	p.Gates = map[string]kernel.Gate{"unit": {Kind: "check", Timeout: "25m"}, "review": {Kind: "judge"}}
	d.sweepScratch(p)
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("AC1: the stale check directory remains (%v)\n%s", err, log.String())
	}
	if _, err := os.Stat(recent); err != nil {
		t.Fatalf("AC1: a check directory younger than the longest gate timeout was removed\n%s", log.String())
	}
	if !strings.Contains(log.String(), "scratch: removed "+stale) || !strings.Contains(log.String(), "(25m0s)") {
		t.Fatalf("AC1: log %q", log.String())
	}
}

func cacheFiles(t *testing.T, dir string, n int) []string {
	t.Helper()
	var paths []string
	base := time.Now().Add(-time.Hour)
	for i := range n {
		path := filepath.Join(dir, fmt.Sprintf("%02x", i), fmt.Sprintf("entry-%d", i))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, 1000), 0o600); err != nil {
			t.Fatal(err)
		}
		used := base.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(path, used, used); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	return paths
}

func present(paths []string) []string {
	var out []string
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			out = append(out, filepath.Base(p))
		}
	}
	return out
}

func TestAC4TheDriverTrimsACheckCacheOverItsLimitBetweenChecks(t *testing.T) {
	cache := t.TempDir()
	paths := cacheFiles(t, cache, 5)
	settings := kernel.Driver{CheckCaches: []string{cache}, CheckCacheLimit: "3K"}
	var log logBuffer
	d := &Driver{Log: &log, TrimEvery: time.Hour}
	d.checking = map[string]bool{"sto_1": true}
	d.trimCaches(settings)
	if got := present(paths); len(got) != 5 || len(log.lines) != 0 {
		t.Fatalf("AC4: trimmed while a check runs: %v\n%s", got, log.String())
	}
	delete(d.checking, "sto_1")
	d.reviewing = map[string]bool{"sto_2": true}
	d.trimCaches(settings)
	if got := present(paths); len(got) != 5 || len(log.lines) != 0 {
		t.Fatalf("AC4: trimmed while a mixed station's checks run under review: %v\n%s", got, log.String())
	}
	delete(d.reviewing, "sto_2")
	d.training = true
	d.trimCaches(settings)
	if got := present(paths); len(got) != 5 {
		t.Fatalf("AC4: trimmed while a train pass runs: %v", got)
	}
	d.training = false
	d.trimCaches(settings)
	if got := present(paths); !slices.Equal(got, []string{"entry-2", "entry-3", "entry-4"}) {
		t.Fatalf("AC4: kept %v, want the three most recently used", got)
	}
	want := fmt.Sprintf("check cache %s: 1928 bytes over its limit of 3072; trimmed 2 least recently used files, freed 2000 bytes", cache)
	if log.String() != want {
		t.Fatalf("AC4: log %q, want %q", log.String(), want)
	}
	more := cacheFiles(t, t.TempDir(), 1)
	late := filepath.Join(cache, "late")
	if err := os.Rename(more[0], late); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(late, time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}
	d.trimCaches(settings)
	if got := present(paths); len(got) != 3 || len(log.lines) != 1 {
		t.Fatalf("AC4: trimmed again before TrimEvery passed: %v\n%s", got, log.String())
	}
	d.trimmed = time.Now().Add(-2 * time.Hour)
	d.trimCaches(settings)
	if got := present(paths); !slices.Equal(got, []string{"entry-3", "entry-4"}) || len(log.lines) != 2 {
		t.Fatalf("AC4: the next trim kept %v\n%s", got, log.String())
	}
}

func TestAC4WithNoLimitSetNothingIsTrimmed(t *testing.T) {
	cache := t.TempDir()
	paths := cacheFiles(t, cache, 5)
	var log logBuffer
	for _, settings := range []kernel.Driver{
		{CheckCaches: []string{cache}},
		{CheckCaches: []string{cache}, CheckCacheLimit: "lots"},
		{CheckCacheLimit: "1K"},
	} {
		d := &Driver{Log: &log}
		d.trimCaches(settings)
	}
	if got := present(paths); len(got) != 5 || len(log.lines) != 0 {
		t.Fatalf("AC4: %v\n%s", got, log.String())
	}
}

func TestAC4ACacheWithinItsLimitIsLeftAsItIs(t *testing.T) {
	cache := t.TempDir()
	paths := cacheFiles(t, cache, 3)
	var log logBuffer
	d := &Driver{Log: &log}
	d.trimCaches(kernel.Driver{CheckCaches: []string{cache, filepath.Join(cache, "missing")}, CheckCacheLimit: "3000"})
	if got := present(paths); len(got) != 3 || len(log.lines) != 0 {
		t.Fatalf("AC4: %v\n%s", got, log.String())
	}
}
