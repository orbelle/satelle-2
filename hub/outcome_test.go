package hub

import (
	"fmt"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/reqtrace"
)

func TestCommandOutcomeAC1(t *testing.T) {
	for _, c := range []struct {
		status      int
		wrote, shed bool
		want        string
	}{
		{200, true, false, reqtrace.Committed},
		{200, false, false, reqtrace.Noop},
		{409, false, false, reqtrace.Refused},
		{403, false, false, reqtrace.Refused},
		{503, false, true, reqtrace.Shed},
		{503, false, false, reqtrace.Unavailable},
	} {
		if got := commandOutcome(c.status, c.wrote, c.shed); got != c.want {
			t.Errorf("AC1: %d wrote=%v shed=%v is %s, want %s", c.status, c.wrote, c.shed, got, c.want)
		}
	}
}

func TestRefusalReasonNamesTheOperationAndCauseOnlyAC1(t *testing.T) {
	for _, c := range []struct {
		status      int
		op, message string
		want        string
	}{
		{409, factory.OpClaim, fmt.Sprintf("item sto_12345678 held by claude: %v", factory.ErrFenced), factory.OpClaim + " 409 fenced"},
		{409, "story.new", "principal \"bob\" may not raise sto_1", "story.new 409"},
		{409, "bob", "unknown operation \"bob\"", "unknown-op 409"},
		{409, "no.such.op", "unknown operation \"no.such.op\"", "unknown-op 409"},
		{400, "", "malformed json", "unknown-op 400"},
		{409, "Bearer s3cret token", "unknown operation", "unknown-op 409"},
	} {
		if got := refusalReason(c.status, c.op, c.message); got != c.want {
			t.Errorf("AC1: %d %q %q is %q, want %q", c.status, c.op, c.message, got, c.want)
		}
	}
}
