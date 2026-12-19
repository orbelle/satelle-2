package testutil

import (
	"testing"
	"time"
)

func TestAC2OverranHoldsABoundOnlyWhereTheRaceDetectorIsNotBuiltIn(t *testing.T) {
	if got := Overran(2*time.Second, time.Second); got == RaceDetector {
		t.Errorf("AC2: Overran(2s, 1s) is %v with the race detector built in %v", got, RaceDetector)
	}
	if Overran(time.Second, time.Second) || Overran(time.Millisecond, time.Second) {
		t.Error("AC2: a measure within its bound overran")
	}
}
