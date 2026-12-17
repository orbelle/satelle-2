package pool

import (
	"errors"
	"fmt"
	"testing"
)

func TestAC2AC6ARemoteRefusalKeepsTheSentinelItOpensWith(t *testing.T) {
	leased := errors.New("item is leased")
	fenced := errors.New("missing, expired or stale lease")
	for _, c := range []struct {
		message string
		target  error
		want    bool
	}{
		{fmt.Errorf("%w: sto_1 is leased by claude (epoch 1)", leased).Error(), leased, true},
		{fmt.Errorf("%w: sto_1 epoch 1: stale", fenced).Error(), fenced, true},
		{fmt.Errorf("renew: %w", fenced).Error(), fenced, true},
		{fenced.Error(), fenced, true},
		{"the item is leased: elsewhere", leased, false},
		{fmt.Errorf("%w: sto_1", leased).Error(), fenced, false},
	} {
		if got := errors.Is(RemoteError{StatusCode: 409, Message: c.message}, c.target); got != c.want {
			t.Errorf("%q is %v: %v, want %v", c.message, c.target, got, c.want)
		}
	}
}
