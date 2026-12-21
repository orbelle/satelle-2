package hub

import (
	"slices"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/reqtrace"
	"github.com/orbelle/satelle/v2/pool"
)

var refusalCauses = []struct {
	cause string
	err   error
}{
	{"fenced", factory.ErrFenced},
	{"leased", factory.ErrLeased},
	{"bound-session", factory.ErrBoundSession},
	{"driver-fenced", factory.ErrDriverFenced},
	{"driver-held", factory.ErrDriverHeld},
	{"stale-head", factory.ErrStaleHead},
	{"no-improvement-due", factory.ErrNoImprovementDue},
	{"idle", factory.ErrIdle},
	{"frozen", factory.ErrFrozen},
	{"malformed", ErrMalformed},
	{"unauthenticated", ErrUnauthenticated},
	{"not-member", ErrNotMember},
	{"scoped", ErrScoped},
	{"actor-mismatch", pool.ErrActorMismatch},
}

func refusalReason(status int, op, message string) string {
	if !slices.Contains(Accepted(), op) {
		op = "unknown-op"
	}
	cause := ""
	for _, c := range refusalCauses {
		if strings.Contains(message, c.err.Error()) {
			cause = " " + c.cause
			break
		}
	}
	return op + " " + strconv.Itoa(status) + cause
}

func recordOutcome(status int, op, message string, wrote, shed bool) {
	got := outcome(status, wrote, shed)
	reqtrace.Outcome(got)
	if got == reqtrace.Refused {
		reqtrace.Refusal(refusalReason(status, op, message))
	}
}
