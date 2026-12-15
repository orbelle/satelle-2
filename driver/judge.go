package driver

import (
	"context"

	"github.com/orbelle/satelle/v2/factory"
)

// Judge decides a station whose gates include a judge or an approval
// (SPEC 12.1). The driver calls it for an item standing at such a station,
// with no lease and not held, on every sweep until the item moves: the
// verdict covers the whole station. It records the result with
// factory.RecordVerdict and moves the item: pass advances; reject returns
// it within rounds (enforce) or is recorded as would_refuse (observe); a
// wait keeps it there and is recorded once per cause.
//
// Judge must not block a sweep: a judge that launches a reviewer session
// returns a wait (for example cause "judging") while the session runs and
// the verdict on a later call. The verdict's Gate names the gate it is for
// (the station's first judge or approval gate when empty), Findings carry
// rubric IDs, and Evidence is a blob digest of the exact prompt, context
// and output (appendix A.5). An error is logged and retried next sweep.
type Judge interface {
	Judge(ctx context.Context, id string) (factory.Verdict, error)
}

// NotBuilt is the judge until stage 8 builds judge and approval gates: it
// waits, so an item reaches its first judge station and stays there.
type NotBuilt struct{}

// NotBuiltCause is the wait cause NotBuilt reports.
const NotBuiltCause = "judge gates not built"

func (NotBuilt) Judge(context.Context, string) (factory.Verdict, error) {
	return factory.Verdict{Result: "wait", Cause: NotBuiltCause}, nil
}
