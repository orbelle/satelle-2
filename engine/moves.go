package engine

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

type CallMove struct {
	Answer string `toml:"answer"`
	To     string `toml:"to"`
}

func (c Call) MoveOf(answer string) string {
	for _, m := range c.Moves {
		if m.Answer == answer {
			return m.To
		}
	}
	return ""
}

func (c Call) movesFit() error {
	named := map[string]bool{}
	for _, m := range c.Moves {
		switch {
		case !slices.Contains(c.Answers(), m.Answer):
			return wrong("a move is for the answer %q, and the answers are %s", m.Answer, strings.Join(c.Answers(), ", "))
		case m.Answer == ReplyBack:
			return wrong("the answer %s asks a question, and moves nothing", ReplyBack)
		case m.Answer == ReplyOnce, m.Answer == ReplyAlways:
			return wrong("the answer %s permits an act in one run of the step, and a move ends that run", m.Answer)
		case blank(m.To):
			return wrong("the move of the answer %s names no step in to", m.Answer)
		case named[m.Answer]:
			return wrong("the answer %s has two moves", m.Answer)
		}
		named[m.Answer] = true
	}
	return nil
}

func (v view) hasRoutes(c Call) error {
	var there []string
	for _, r := range v.routes() {
		there = include(there, v.leads(r))
	}
	for _, m := range c.Moves {
		if slices.Contains(there, m.To) {
			continue
		}
		leads := "from there it leads to " + strings.Join(there, ", ")
		if len(there) == 0 {
			leads = "from there it leads nowhere"
		}
		return refuse("the workflow has no route for %s from %s to %s: %s", v.it.ID, v.it.Step, m.To, leads)
	}
	return nil
}

func (v view) moves(answer, note, to string, by Actor) (entry, error) {
	open := v.it.Call
	note = strings.TrimSpace(note)
	reason := strings.TrimSuffix(fmt.Sprintf("answered action %d, %q, with %s: %s", open.ID, open.Title, Replied{Call: open.Call, Answer: answer}.Says(), note), ": ")
	e, err := v.admit(v.mayMove(to, reason, by))
	return e.answering(open, answer, note, err)
}

func (v view) mayMove(to, reason string, by Actor) (entry, error) {
	if by.Kind != ledger.KindPerson && v.step.For == ForPerson && v.it.Trial == nil {
		return entry{}, refuse("%s waits at %s for a person to move it, and %s is not one", v.it.ID, v.it.Step, by.Name)
	}
	if err := cmp.Or(v.applied.MayWork(by, v.it), v.applied.MayLead(by, v.it)); err != nil {
		return entry{}, err
	}
	return v.take(to, "", reason, by)
}

func Goes(applied Applied, state State, id, answer string, by Actor) (says string, err error) {
	it := state.Items[id]
	if it == nil || it.Call == nil {
		return "", nil
	}
	v := deciding(applied, state, time.Time{}).view(it)
	to := it.Call.MoveOf(answer)
	switch {
	case to == "" && v.step.Park:
		return fmt.Sprintf("It moves nothing: %s stays at %s.", id, it.Step), nil
	case to == "":
		return "", nil
	}
	var gates [][]string
	e, err := v.mayMove(to, "", by)
	if err == nil {
		gates = e.payload.(Action).Gates
	} else if i := slices.IndexFunc(v.routes(), func(r Route) bool { return v.leads(r) == to }); i >= 0 {
		gates = v.routes()[i].Gates
	}
	says = fmt.Sprintf("It moves %s from %s to %s", id, it.Step, to)
	if len(gates) != 0 {
		says += " once these gates pass: " + strings.Join(slices.Concat(gates...), ", ")
	}
	return says + ".", err
}
