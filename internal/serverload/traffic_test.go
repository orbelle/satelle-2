package serverload

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
)

func TestAC2ARequestInFlightWhenTheRunEndsIsRecordedWithItsWholeTime(t *testing.T) {
	for name, fail := range map[string]error{"answered": nil, "failed": errors.New("503 unavailable")} {
		run, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		rec := &recorder{start: time.Now()}
		stall := 300 * time.Millisecond
		follower(t.Context(), run, rec, "tui1", 0, false, time.Second, func(ctx context.Context, _ uint64, _ int) (hub.Reply, error) {
			<-run.Done()
			select {
			case <-ctx.Done():
				return hub.Reply{}, ctx.Err()
			case <-time.After(stall):
			}
			return hub.Reply{}, fail
		}, func() {})
		cancel()
		if len(rec.out) != 1 {
			t.Fatalf("AC2 %s: %d samples, want the one in flight: %+v", name, len(rec.out), rec.out)
		}
		s := rec.out[0]
		if s.Took < stall || s.Kind != KindPoll || s.Who != "tui1" {
			t.Errorf("AC2 %s: the stalled request was recorded as %+v, want its whole %s", name, s, stall)
		}
		if got := s.Err; (fail == nil) != (got == "") {
			t.Errorf("AC2 %s: the request's error was recorded as %q", name, got)
		}
	}
}
