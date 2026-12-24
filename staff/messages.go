package staff

import (
	"slices"
	"strings"
)

const (
	Waits     = "waits"
	Sent      = "sent"
	Delayed   = "delayed"
	Delivered = "delivered"
	Bounced   = "bounced"
	Spam      = "refused as spam"
	Failed    = "failed"
)

const (
	WaitsSwitchedOff = "the address of the factory is switched off"
	WaitsStopped     = "nothing more goes to its reader until a person of the factory says so"
	WaitsNotLet      = "Resend does not let the server send"
)

var after = map[string][]string{
	Waits:     {Waits, Sent},
	Sent:      {Waits},
	Delayed:   {Sent, Delayed},
	Delivered: {Sent, Delayed},
	Bounced:   {Sent, Delayed},
	Spam:      {Sent, Delayed, Delivered},
	Failed:    {Waits, Sent, Delayed},
}

func NeedsPerson(reason string) bool {
	return slices.ContainsFunc([]string{WaitsSwitchedOff, WaitsStopped, WaitsNotLet}, func(why string) bool { return strings.HasPrefix(reason, why) })
}

func Follows(state, before string) bool { return slices.Contains(after[state], before) }
