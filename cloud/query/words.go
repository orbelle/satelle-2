package query

import (
	"fmt"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const Unled = "is due, and no machine leads now"

func LeftOfWait(left time.Duration) string {
	return fmt.Sprintf(", and %s is left of its agent_wait", left.Round(time.Second))
}

func Unsought(why string) string { return ", and nobody looks for it: " + why }

func FromOutside(gate string) string {
	return engine.WorkOf(gate) + " waits for an answer from outside"
}

func OnCommit(source string) string { return fmt.Sprintf("on commit %.12s", source) }
