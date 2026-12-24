package staff

import "slices"

const (
	Waits     = "waits"
	Sent      = "sent"
	Delayed   = "delayed"
	Delivered = "delivered"
	Bounced   = "bounced"
	Spam      = "refused as spam"
	Failed    = "failed"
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

func Follows(state, before string) bool { return slices.Contains(after[state], before) }
