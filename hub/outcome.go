package hub

import (
	"regexp"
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

var opName = regexp.MustCompile(`^[a-z][a-z0-9.-]{0,47}$`)

func refusalReason(status int, op, message string) string {
	if !opName.MatchString(op) {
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

func commandOutcome(status int, wrote, shed bool) string {
	switch {
	case shed:
		return reqtrace.Shed
	case status >= 500:
		return reqtrace.Unavailable
	case status >= 400:
		return reqtrace.Refused
	case wrote:
		return reqtrace.Committed
	}
	return reqtrace.Noop
}

func recordOutcome(status int, op, message string, wrote, shed bool) {
	outcome := commandOutcome(status, wrote, shed)
	reqtrace.Outcome(outcome)
	if outcome == reqtrace.Refused {
		reqtrace.Refusal(refusalReason(status, op, message))
	}
}
