package factory_test

import (
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestOnlyTimeInWhichAMachineLeadsAndTheServerAnswersCountsForPassingTheLeadOn(t *testing.T) {
	testutil.Beside(t)
	start := time.Date(2027, 1, 1, 8, 6, 0, 0, time.UTC)
	at := func(seconds int) time.Time { return start.Add(time.Duration(seconds) * time.Second) }
	for name, c := range map[string]struct {
		does func(s *factory.Standstill, sees func(second int, term uint64, last time.Time))
		want time.Duration
		led  []string
	}{
		"it leads all the time": {does: func(_ *factory.Standstill, sees func(int, uint64, time.Time)) { sees(100, 1, time.Time{}) }, want: 100 * time.Second, led: []string{"nut"}},
		"the server does not answer in between": {does: func(s *factory.Standstill, sees func(int, uint64, time.Time)) {
			s.Calls(at(10), true)
			s.Calls(at(20), false)
			s.Calls(at(30), false)
			sees(40, 1, time.Time{})
			s.Calls(at(60), true)
			sees(62, 1, time.Time{})
			sees(100, 1, time.Time{})
		}, want: 58 * time.Second, led: []string{"nut"}},
		"its lease ends and it leads again": {does: func(s *factory.Standstill, sees func(int, uint64, time.Time)) {
			sees(30, 1, time.Time{})
			s.Rests()
			s.Rests()
			sees(80, 2, time.Time{})
			sees(100, 2, time.Time{})
		}, want: 50 * time.Second, led: []string{"nut"}},
		"another machine leads in between": {does: func(s *factory.Standstill, sees func(int, uint64, time.Time)) {
			sees(30, 1, time.Time{})
			s.Rests()
			text, err := hosttest.OfferText(factory.Offer{Items: 1, Still: &factory.StillSaid{Term: 2, Since: at(0), Led: []string{"nut", "mac"}}})
			hosttest.Must(t, err)
			s.Hears([]cloud.Host{{ID: 2, Offer: text}})
			sees(80, 3, time.Time{})
			sees(100, 3, time.Time{})
		}, want: 50 * time.Second, led: []string{"nut", "mac"}},
		"a step starts in between": {does: func(_ *factory.Standstill, sees func(int, uint64, time.Time)) {
			sees(60, 1, at(59))
			sees(100, 1, at(59))
		}, want: 40 * time.Second, led: []string{"nut"}},
		"it has passed the lead on": {does: func(s *factory.Standstill, sees func(int, uint64, time.Time)) {
			sees(70, 1, time.Time{})
			s.Passed(at(70), 2)
			sees(100, 1, time.Time{})
		}, want: 30 * time.Second, led: []string{"nut"}},
	} {
		s, led := &factory.Standstill{}, []string(nil)
		sees := func(second int, term uint64, last time.Time) {
			_, led = s.Sees(at(second), term, "nut", true, last, nil)
		}
		sees(0, 1, time.Time{})
		c.does(s, sees)
		if got := s.Served(at(100)); got != c.want || !slices.Equal(led, c.led) {
			t.Errorf("%s: it has led for %s and not %s, and %v led", name, got, c.want, led)
		}
	}
}
