package hub

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestAC1AnAcceptedCommandWhoseReadFailedIsKnownAcceptedAndStillUnreachable(t *testing.T) {
	err := fmt.Errorf("record: %w", &AcceptedError{Op: "session.launch", Seq: 39819, Err: fmt.Errorf("%w: %w", ErrUnreachable, context.DeadlineExceeded)})
	if !AcceptedUnread(err) || !Unreachable(err) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("AC1: %v is not known as an accepted command whose read failed", err)
	}
	if AcceptedUnread(ErrUnreachable) {
		t.Fatal("AC1: a plain unreachable hub is taken for an accepted command")
	}
	if want := "record: hub accepted session.launch at 39819; local refresh failed, run satelle sync: hub unreachable: context deadline exceeded"; err.Error() != want {
		t.Fatalf("message %q, want %q", err.Error(), want)
	}
}
