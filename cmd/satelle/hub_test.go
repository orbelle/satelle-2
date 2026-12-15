package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestSlowRefreshReportsBudgetNotOutage(t *testing.T) {
	msg := staleRead(7*time.Second, fmt.Errorf("hub unreachable: %w", context.DeadlineExceeded))
	if readBudget < 1500*time.Millisecond || !strings.Contains(msg, "read budget") ||
		!strings.Contains(msg, "STALE replica (age 7s)") || strings.Contains(msg, "unreachable") {
		t.Fatal(msg)
	}
}
