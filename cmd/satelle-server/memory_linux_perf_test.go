//go:build linux && perf

package main

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"testing"
)

var used []byte

func collections() uint32 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.NumGC
}

func TestFortyMegabytesOfNewDataStartNoCollectionOfGarbage(t *testing.T) {
	limit, proc, cgroup := debug.SetMemoryLimit(-1), procDir, cgroupDir
	t.Cleanup(func() {
		debug.SetMemoryLimit(limit)
		procDir, cgroupDir, reserved = proc, cgroup, nil
	})
	t.Setenv("GOMEMLIMIT", "")
	procDir, cgroupDir = t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(procDir, "meminfo"), []byte("MemTotal: 1000000 kB\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	limitMemory(log.New(io.Discard, "", 0))
	runtime.GC()
	before := collections()
	for range 40 {
		used = make([]byte, 1<<20)
	}
	if now := collections(); now != before {
		t.Errorf("with 40 MB of new data garbage is collected %d times", now-before)
	}
}
