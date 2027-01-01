package main

import (
	"errors"
	"fmt"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func TestWhatCouldNotBeDoneForNowExitsWith75(t *testing.T) {
	t.Parallel()
	for want, err := range map[int]error{0: nil, 1: engine.Refusal("no"), 2: errUsage, 75: fmt.Errorf("story new: %w", factory.NotNow{Why: errors.New("no prime")})} {
		if got := exitCode(err); got != want {
			t.Errorf("AC5: %v exits with %d, and not %d", err, got, want)
		}
	}
}
