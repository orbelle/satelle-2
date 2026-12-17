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
	var out bytes.Buffer
	if err := seedCheck(&out, runtime, false); err != nil {
		t.Fatal(err)
	}
	seq, hash := s.Head()
	for _, want := range []string{
		fmt.Sprintf("seed format 2 at head %d %s\n", seq, hash),
		"  seed.json ", "  state.json ", "  events.jsonl ", "limit 33554432", "  total ", "limit 1073741824",
		"nothing was changed",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("--check printed %q, want %q in it", out.String(), want)
		}
	}
	if target, err := f.RetiredTo(); err != nil || target != "" {
		t.Fatalf("--check retired the local writer: %q %v", target, err)
	}
}
