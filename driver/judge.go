package driver

import (
	"context"

	"github.com/orbelle/satelle/v2/factory"
)

// Judge, when set on the Driver, replaces the built-in judge runner at
// judge and approval stations (tests and stand-ins). The driver calls it
// for an item standing at such a station, with no lease and not held, on
// every sweep until the item moves; it must not block a sweep.
//
// Only a wait is recorded through this seam (factory.RecordVerdict
// refuses a pass or a rejection: they carry neither the reviewed
// presentation nor a result for every obligation). A Judge that records
// its own guarded per-gate results (judge.Runner does, with
// factory.RecordReviews) returns a Verdict with an empty Result: the
// driver then records nothing. A wait names its gate (the station's first
// judge or approval gate when empty), its cause and, when known, the reset
// time. An error is logged and retried next sweep.
type Judge interface {
	Judge(ctx context.Context, id string) (factory.Verdict, error)
}

// NotBuilt is a stand-in judge that always waits.
type NotBuilt struct{}

// NotBuiltCause is the wait cause NotBuilt reports.
const NotBuiltCause = "judge gates not built"

func (NotBuilt) Judge(context.Context, string) (factory.Verdict, error) {
	return factory.Verdict{Result: "wait", Cause: NotBuiltCause}, nil
}
