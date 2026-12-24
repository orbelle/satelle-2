//go:build perf

package web_test

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
)

func TestThePagesOfALargeFactoryAnswerInTimeAC1(t *testing.T) {
	l := newLarge(t, manyEvents, manyStories)
	best := func(path string, before func()) time.Duration {
		t.Helper()
		least := time.Hour
		for range 3 {
			before()
			began := time.Now()
			got := l.fetch(path, "")
			least = min(least, time.Since(began))
			if got.status != http.StatusOK {
				t.Fatalf("AC1: %s answers %d", path, got.status)
			}
		}
		return least
	}
	first := best("/f/north/", l.restart)
	t.Logf("AC1: after a start the first page takes %s", first)
	if first > 2*time.Second {
		t.Errorf("AC1: after a start the first page takes %s", first)
	}
	var slowest time.Duration
	for _, path := range slices.Sorted(maps.Keys(routes)) {
		took := best(path, func() {})
		slowest = max(slowest, took)
		if took > 100*time.Millisecond {
			t.Errorf("AC1: %s takes %s", path, took)
		}
	}
	t.Logf("AC1: the slowest page after the first takes %s", slowest)
}

func TestPerformanceOfALargeFactoryAnswersWithinASecond(t *testing.T) {
	l := newLarge(t, 2*manyEvents, manyStories)
	f := &factory{t: t, kept: l.events}
	book, err := engine.Open(&f.kept, "nuc", time.Now)
	f.must(err)
	set, err := engine.Load("../pages/testdata/factory")
	f.must(err)
	set.Depends = engine.Depends{Tag: "after", MetBy: []string{"binned", "printed"}}
	set.Rules.Faults = []string{"verse"}
	set.Rules.Help = []string{"limbo"}
	_, err = book.Apply(set, patron)
	f.must(err)
	for i := range 100 {
		f.must(book.Move(fmt.Sprintf("sto_%08x", 4*i+1), "binned", "", "no", patron))
	}
	cloudtest.Hold(t, l.Server, l.id, f.kept[len(l.events):])
	if got := l.fetch("/f/north/", ""); got.status != http.StatusOK {
		t.Fatalf("the first page answers %d", got.status)
	}
	const path = "/f/north/performance?days=28&open=repository-north"
	ask := func(when string) {
		t.Helper()
		began := time.Now()
		got := l.fetch(path, "")
		took := time.Since(began)
		t.Logf("%s, with %d events, the page takes %s", when, len(f.kept), took)
		if got.status != http.StatusOK || took > time.Second || !strings.Contains(got.body, "<span>100</span>") {
			t.Errorf("%s the page answers %d after %s:\n%s", when, got.status, took, got.body)
		}
	}
	ask("asked for the first time")
	ask("asked again")
	head := len(f.kept)
	f.must(book.Describe("sto_00000000", "verse", nil, patron))
	cloudtest.Hold(t, l.Server, l.id, f.kept[head:])
	ask("after a new event")
}
