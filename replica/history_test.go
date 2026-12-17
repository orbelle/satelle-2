package replica

import (
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/historytest"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAC3TrainCleanedOverV1RecordsOnceAtTheHub(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	srv := httptest.NewServer(hub.NewHandler(x.Factory))
	t.Cleanup(srv.Close)
	open := func(actor string) *Store {
		t.Helper()
		token, err := hub.AddToken(x.Factory, "bob", actor)
		check(t, err)
		dir := filepath.Join(t.TempDir(), "runtime")
		check(t, Join(t.Context(), dir, srv.URL, token))
		s, err := Open(dir)
		check(t, err)
		return s
	}
	cleaned := func() []factory.IndexRow {
		t.Helper()
		s, err := x.Factory.Snapshot()
		check(t, err)
		return s.IndexByOperation(factory.OpTrainCleaned)
	}
	before := len(cleaned())
	if err := open("dev").TrainCleaned("dev", x.Landed); err == nil || len(cleaned()) != before {
		t.Fatalf("AC3: a developer recorded train.cleaned over /v1: %v", err)
	}
	driver := open("m1")
	check(t, driver.TrainCleaned("m1", x.Landed))
	rows := cleaned()
	if len(rows) != before+1 || rows[len(rows)-1].Item != x.Landed || rows[len(rows)-1].Actor != "m1" {
		t.Fatalf("AC3: train.cleaned over /v1: %+v", rows)
	}
	check(t, driver.TrainCleaned("m1", x.Landed))
	if len(cleaned()) != before+1 {
		t.Fatal("AC3: a second train.cleaned over /v1 was recorded")
	}
	check(t, driver.Sync(t.Context(), false))
	held, err := driver.Snapshot()
	check(t, err)
	if !held.Items[x.Landed].Train.Cleaned {
		t.Fatal("AC3: the replica does not see the candidate cleaned")
	}
	if err := driver.TrainCleaned("m1", x.LandedStories[0]); err == nil {
		t.Fatal("AC3: train.cleaned recorded on a story")
	}
}
