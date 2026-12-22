//go:build perf

package web_test

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"
	"time"
)

func TestAC7WhatEachToolCosts(t *testing.T) {
	l := newLarge(t, 10_000, 200)
	_, token, _ := granted(t, l.server, l.browser)
	l.call(token, "overview")
	for _, tool := range slices.Sorted(maps.Keys(callsOf)) {
		least, body := time.Hour, ""
		for range 5 {
			began := time.Now()
			body = l.call(token, tool)
			least = min(least, time.Since(began))
		}
		var got struct {
			Result struct{ Content []struct{ Text string } }
		}
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatal(err)
		}
		size := len(got.Result.Content[0].Text)
		t.Logf("AC7: %-9s %8s %6d bytes", tool, least.Round(10*time.Microsecond), size)
		if least > 100*time.Millisecond || size > 32<<10 {
			t.Errorf("AC7: %s takes %s and %d bytes", tool, least, size)
		}
	}
}
