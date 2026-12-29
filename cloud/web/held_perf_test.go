//go:build perf

package web_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestTheBytesOfAPageAndOfAnEventWith300OpenStories(t *testing.T) {
	const stories, usual = 300, 180 << 10
	life := lived(t, 20, 46_000, 3, everyPage)
	events := ledger.Append(nil, life[0])
	for i := range stories {
		for _, e := range life[1:] {
			e.Subject = fmt.Sprintf("sto_%08x", i)
			events = ledger.Append(events, e)
		}
	}
	l := largeOf(t, events)
	var open, mean int
	if err := l.sql().QueryRow(t.Context(), "SELECT count(*), avg(octet_length(body) + octet_length(side))::bigint FROM cloud.state_items WHERE held").Scan(&open, &mean); err != nil {
		t.Fatal(err)
	}
	if open != stories || mean < usual {
		t.Fatalf("%d stories are open with %d bytes in the mean", open, mean)
	}
	r := l.relayed(marker)
	l.restart()
	const list, one = "/f/north/stories", "/f/north/stories/sto_00000000"
	loads := func(when, path, want string) {
		t.Helper()
		r.takes()
		got := l.fetch(path, "")
		if !itself(got) || !strings.Contains(got.body, want) {
			t.Fatalf("%s the page answers %d:\n%s", when, got.status, got.body)
		}
		sent, _ := r.takes()
		t.Logf("%s, with %d open stories of %d bytes in the mean, the database sends %d bytes", when, open, mean, sent)
	}
	loads("after a start", list, "sto_")
	loads("with nothing new", list, "sto_")
	f := &factory{t: t, kept: l.events}
	book, err := engine.Open(&f.kept, "nut", time.Now)
	f.must(err)
	f.must(book.Describe("sto_00000000", "prose", nil, patron))
	cloudtest.Hold(t, l.Server, l.id, f.kept[len(l.events):])
	loads("with one new event", one, "prose")
}
