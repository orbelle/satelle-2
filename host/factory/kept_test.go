package factory_test

import (
	"errors"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAnOldOutageKeepsNothingWaitingWhenServeDoesNotRun(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, _ := s.Pair()
	a.Cut.Store(true)
	gone := time.Now().Add(-time.Hour)
	hosttest.Must(t, a.SetJoined(func(j *factory.Membership) *factory.Membership {
		j.Away = gone
		j.Hosts = []cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true}, {ID: 2, Machine: "attic"}}
		return j
	}))
	var away factory.Away
	if err := a.MayChange(t.Context(), "story revise"); !errors.As(err, &away) || !away.Since.Equal(gone) {
		t.Errorf("AC4: with the server away the story is not kept: %v", err)
	}
	a.Cut.Store(false)
	err := a.MayChange(t.Context(), "story revise")
	if hosttest.Holds(t, err, "no machine is prime now"); errors.As(err, &away) {
		t.Errorf("AC4: the server answers, and the story is kept: %v", err)
	}
}
