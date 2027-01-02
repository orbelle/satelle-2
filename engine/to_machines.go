package engine

import (
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const OpMessageToMachines = "message.to-machines"

type Recipient struct {
	All     bool   `json:",omitempty"`
	Role    string `json:",omitempty"`
	Machine string `json:",omitempty"`
}

type Sender struct{ Factory, Machine, Role, Program string }

type ToMachines struct {
	ID        uint64
	At, Until time.Time
	To        Recipient
	From      Sender
	By        string
	ByRole    string `json:",omitempty"`
	Text      string
}

type wordsToMachines struct {
	Recipient Recipient
	Until     time.Time
	Sender    Sender
	Text      string
	ByRole    string `json:",omitempty"`
}

func (r Recipient) one() bool {
	n := 0
	for _, named := range []bool{r.All, r.Role != "", r.Machine != ""} {
		if named {
			n++
		}
	}
	return n == 1
}

func (b *Book) TellMachines(to Recipient, until time.Time, text string, from Sender, by Actor) (message uint64, err error) {
	to.Role = staff.MachineRole(to.Role)
	err = b.record(by, RightChange, func() (entry, error) {
		roles := []string{staff.Lead, staff.Worker}
		for _, role := range b.f.applied.ListedRoles() {
			roles = include(roles, role)
		}
		switch {
		case !by.is(Orchestrator) || by.For != "":
			return entry{}, refuse("a message to machines is left by a person of the factory or the orchestrator, and %s is neither", by.Name)
		case !to.one():
			return entry{}, refuse("a message to machines goes either to all, to one role or to one machine")
		case to.Role != "" && !slices.Contains(roles, to.Role):
			return entry{}, refuse("there is no role %s: there are %s", to.Role, strings.Join(roles, ", "))
		case until.IsZero():
			return entry{}, refuse("a message to machines needs the time at which it ends")
		case !until.After(b.now()):
			return entry{}, refuse("a message to machines needs an end that is still to come, and %s is over", until.UTC().Format(time.RFC3339))
		}
		if err := textFault(text); err != nil {
			return entry{}, err
		}
		message = b.f.head.Sequence + 1
		return entry{op: OpMessageToMachines, payload: wordsToMachines{Recipient: to, Until: until.UTC(), Sender: from, Text: text}}, nil
	})
	return message, err
}

func ForMachines(state State, now time.Time, is func(Recipient) bool) (all []ToMachines) {
	for _, m := range state.ForMachines {
		if now.Before(m.Until) && is(m.To) {
			all = append(all, m)
		}
	}
	return all
}

func (f *folder) toMachines(e ledger.Event) error {
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	return with(e, func(v wordsToMachines) {
		kept := slices.DeleteFunc(slices.Clone(f.state.ForMachines), func(m ToMachines) bool { return !at.Before(m.Until) })
		f.state.ForMachines = append(kept, ToMachines{ID: e.Sequence, At: at, Until: v.Until, To: v.Recipient, From: v.Sender, By: e.Actor, ByRole: v.ByRole, Text: v.Text})
	})
}
