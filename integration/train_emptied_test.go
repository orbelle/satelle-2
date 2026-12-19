package integration

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC5OneStoryCandidateFailingItsCheckReleasesTheLockAndASecondRuns(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	tr := x.train(x.f, "satelle", x.repo)
	before := x.remoteMain()
	b := x.approve(x.f, "Break it", map[string]string{"broken": "x\n"})
	x.sweep(tr)
	s := x.state(x.f)
	cs := candidates(s)
	if len(cs) != 1 {
		t.Fatalf("%d candidates\n%s", len(cs), x.logged())
	}
	first := cs[0]
	if !first.Cancelled || first.Done || first.Lease != nil || first.Hold != nil || len(first.Train.Stories) != 0 ||
		len(first.Train.Extracted) != 1 || first.Train.Extracted[0] != b || first.Train.Emptied == "" {
		t.Fatalf("the emptied candidate did not close: %+v %+v\n%s", first, first.Train, x.logged())
	}
	if it := s.Items[b]; it.Station != "code" || it.Done {
		t.Fatalf("the extracted story at %s", it.Station)
	}
	emptied := events(s, first.ID, factory.OpTrainEmptied)
	if len(emptied) != 1 || !strings.Contains(emptied[0].Evidence, b) || !strings.Contains(emptied[0].Evidence, "\"why\"") {
		t.Fatalf("no train event names the reason and the extracted story: %+v", emptied)
	}
	log := x.logged()
	if !strings.Contains(log, first.ID+": train lease epoch 1 released after the candidate emptied") || strings.Contains(log, "lost") {
		t.Fatalf("the serve log does not say the lease was released:\n%s", log)
	}
	if x.remoteMain() != before {
		t.Fatal("main moved for a candidate that failed its check")
	}
	c := x.approve(x.f, "Add c", map[string]string{"c.txt": "c\n"})
	x.sweep(tr)
	s = x.state(x.f)
	var second *factory.Item
	for _, it := range candidates(s) {
		if it.ID != first.ID {
			second = it
		}
	}
	if second == nil {
		t.Fatalf("no second candidate opened after the first emptied\n%s", x.logged())
	}
	x.landedOnce(s, second, c)
	if strings.Contains(x.logged(), factory.ErrTrainLocked.Error()) {
		t.Fatalf("a sweep was refused for the lock:\n%s", x.logged())
	}
}
