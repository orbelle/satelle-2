package pages_test

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
)

func TestThePageOfAStoryReadsNoTextAndNoPatchOfAnotherOpenStory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for i := range 5 {
		id := fmt.Sprintf("sto_%d", i)
		w.create(id, engine.Created{Title: "Ode", Text: "the words of " + id + " end"})
		w.must(w.book.Revise(id, engine.Revision{ID: fmt.Sprintf("rev-%d", i), Paths: []string{"ode.txt"}, Files: []engine.FileChange{{To: "ode.txt", Patch: "+the patch of " + id + " end"}}}, patron))
	}
	w.must(w.source.settled(t.Context()))
	address, sent := cloudtest.Rows(t, database.Server)
	w.source.reopens(t, address)
	for i := range 5 {
		id := fmt.Sprintf("sto_%d", i)
		w.page(listed + "/" + id)
		rows := sent.Take()
		for j := range 5 {
			of := fmt.Sprintf("sto_%d", j)
			for _, what := range []string{"the words of ", "the patch of "} {
				came := false
				for _, row := range rows {
					for _, column := range row {
						came = came || bytes.Contains(column, []byte(what+of+" end"))
					}
				}
				if came != (of == id) {
					t.Errorf("the page of %s reads %s%s: %v", id, what, of, came)
				}
			}
		}
	}
}
