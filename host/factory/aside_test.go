package factory_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAResultThatIsTooLongOrCannotBeWrittenIsSentByNameOnly(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewSmall(t)
	w.ApplyNow()
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
		hosttest.Must(t, w.Book.Revise(id, engine.Revision{ID: "r1"}, factory.Satelle))
	}
	common, err := w.Store.Read(0)
	hosttest.Must(t, err)
	for n, reason := range []string{"short", "a \x00 in it", strings.Repeat("long ", factory.OfferSize)} {
		id := fmt.Sprintf("sto_%d", n+1)
		due, err := w.Book.Due()
		hosttest.Must(t, err)
		i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == id })
		hosttest.Must(t, w.Book.Do(due[i], factory.Satelle, factory.Worker))
		result := due[i].Answer(engine.Passed, reason)
		result.After = &engine.Revision{ID: "r2"}
		hosttest.Must(t, w.Book.Finish(result, factory.Satelle))
	}
	lost, err := w.Store.Read(uint64(len(common)))
	hosttest.Must(t, err)
	found, unsent, err := factory.Outcomes(common, lost, "host 1")
	hosttest.Must(t, err)
	if len(unsent) != 1 || unsent[0].Item != "sto_1" {
		t.Errorf("AC3: a file waits for the commits %+v, and only that of sto_1 is offered", unsent)
	}
	if len(found) != 3 || found[0].Result == nil || found[0].Start.Worker != "host 1" || found[1].Result != nil || found[2].Result != nil || found[2].Why == "" {
		t.Errorf("AC3: the results are offered as %+v", found)
	}
}

func TestAResultKnowsTheMoveThatWasAskedWhenItWasJudged(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewRouted(t)
	turn := w.RequestAction()
	hosttest.Must(t, w.Book.Note(engine.OpReworded, "sto_1", engine.Created{Title: "other words"}, factory.Satelle))
	common := w.Newest()
	w.Finish("sto_1", engine.KindCommand, "")
	if found := w.LostAfter(common); len(found) != 1 || found[0].For != turn {
		t.Errorf("AC3: after new words the move at %d is still asked, and the result is for %+v", turn, found)
	}

	w = hosttest.NewRouted(t)
	hosttest.Must(t, w.Book.Note(engine.OpStayed, "sto_1", engine.Action{Reason: "it waits"}, factory.Satelle))
	w.RequestAction()
	hosttest.Must(t, w.Book.Revise("sto_1", engine.Revision{ID: "r2"}, factory.Satelle))
	common = w.Newest()
	w.Finish("sto_1", engine.KindCommand, "")
	if found := w.LostAfter(common); len(found) != 1 || found[0].For != 0 {
		t.Errorf("AC3: a new revision ended the move, and the result is for %+v", found)
	}
}
