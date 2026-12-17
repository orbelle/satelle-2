package main

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

func TestSlowRefreshReportsBudgetNotOutage(t *testing.T) {
	msg := staleRead(7*time.Second, fmt.Errorf("hub unreachable: %w", context.DeadlineExceeded))
	if readBudget < 1500*time.Millisecond || !strings.Contains(msg, "read budget") ||
		!strings.Contains(msg, "STALE replica (age 7s)") || strings.Contains(msg, "unreachable") {
		t.Fatal(msg)
	}
}

func TestAC6HubSeedCheckPrintsFormatPartSizesAndHead(t *testing.T) {
	owner, err := localOwner()
	if err != nil {
		t.Fatal(err)
	}
	runtime := t.TempDir()
	f, err := factory.InitOwned(runtime, "app", owner)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	c, err := loadSeedCheck(runtime)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if failed := printPreconditions(&out, []precondition{c.seedArchive()}); failed != 0 {
		t.Fatalf("AC6: the archive check failed:\n%s", out.String())
	}
	seq, hash := s.Head()
	for _, want := range []string{
		fmt.Sprintf("met      seed size: format 2 at head %d %s; ", seq, hash),
		"seed.json ", "state.json ", "events.jsonl ", "(limit 33554432)", " bytes in all, limit 1073741824",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("AC6: --check printed %q, want %q in it", out.String(), want)
		}
	}
	if target, err := f.RetiredTo(); err != nil || target != "" {
		t.Fatalf("--check retired the local writer: %q %v", target, err)
	}
}
