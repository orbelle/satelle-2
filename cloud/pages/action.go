package pages

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type action struct {
	*engine.OpenCall
	Leads   []point
	Choices []choice
	Buttons []button
	Form    *form
}

type choice struct {
	engine.Option
	Answer string
}

type button struct {
	Text   string
	Answer string
	Bare   bool
	Beside string
}

func (e placed) action() bool {
	return e.kind == engine.InActions && e.it != nil && e.it.Call != nil && e.it.Call.For == engine.ForPerson
}

func (p page) action(it *engine.Item) *action {
	a := &action{OpenCall: it.Call}
	for _, address := range it.Call.Links {
		to := point{Text: address}
		if secure(address) {
			to.Href = address
		}
		a.Leads = append(a.Leads, to)
	}
	for i, o := range it.Call.Options {
		a.Choices = append(a.Choices, choice{o, strconv.Itoa(i + 1)})
	}
	if p.named && p.applied.MayReply(p.who, it.Call) == nil {
		f := p.form(cloud.Act{What: cloud.ActReply, About: it.ID, For: it.Call.ID})
		a.Form, a.Buttons = &f, buttons(it.Call.Call)
	}
	return a
}

func buttons(c engine.Call) []button {
	back := button{Text: "Send back", Answer: engine.ReplyBack}
	switch c.Kind {
	case engine.CallDo:
		return []button{{Text: capital(engine.ReplyDone), Answer: engine.ReplyDone, Bare: c.Value == ""}, {Text: "Cannot do it", Answer: engine.ReplyCannot, Bare: true}, back}
	case engine.CallAllow:
		return []button{
			{Text: "Allow once", Answer: engine.ReplyOnce, Bare: true},
			{Text: "Always allow", Answer: engine.ReplyAlways, Bare: true, Beside: "asks for a rule of the factory, which comes into force only once it is reviewed"},
			{Text: "Refuse", Answer: engine.ReplyNo, Bare: true},
			back,
		}
	}
	return []button{{Text: "Choose", Bare: true}, {Text: "None of these", Answer: engine.ReplyNone, Bare: true}, back}
}

func secure(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Scheme == "https" && u.Hostname() != ""
}

func (a action) Names() string { return cmp.Or(a.Value, "Note or question") }

func (p page) asker(it *engine.Item) [][]chip {
	who := []chip{{Look: "name", Text: it.Call.By}}
	log := p.kept.log[it.ID]
	i := slices.IndexFunc(log, func(e ledger.Event) bool { return e.Sequence == it.Call.ID })
	if i < 0 || !engine.EndsWork(log[i]) {
		return [][]chip{who}
	}
	for _, e := range slices.Backward(log[:i]) {
		if s := read(e); e.Operation == engine.OpStarted && s.Gate == "" {
			return [][]chip{append(who, chip{Look: "name", Text: cloud.Short(s.Worker, p.Hosts), Whole: p.On(s.Worker)})}
		}
	}
	return [][]chip{who}
}

func (k *kept) replied(about string, action uint64) (r engine.Replied, at uint64) {
	var asks engine.Call
	for _, e := range k.log[about] {
		switch {
		case e.Operation == engine.OpAsked && e.Sequence == action:
			var asked engine.Result
			if json.Unmarshal([]byte(e.Evidence), &asked) == nil && asked.Call != nil {
				asks = *asked.Call
				r = engine.Replied{Call: asks}
			}
		case e.Operation == engine.OpReplied && at == 0:
			var said engine.Replied
			if json.Unmarshal([]byte(e.Evidence), &said) == nil && said.ID == action {
				said.Call, said.By = asks, e.Actor
				r, at = said, e.Sequence
			}
		case e.Operation == engine.OpTakenBack:
			var back struct{ Reply uint64 }
			if at != 0 && json.Unmarshal([]byte(e.Evidence), &back) == nil && back.Reply == at {
				r, at = engine.Replied{Call: asks}, 0
			}
		}
	}
	return r, at
}

func (k *kept) permission(e ledger.Event) (did, reason string) {
	var said engine.Replied
	id := e.Sequence
	switch e.Operation {
	case engine.OpAsked:
	case engine.OpReplied:
		if json.Unmarshal([]byte(e.Evidence), &said) != nil {
			return "", ""
		}
		id = said.ID
	default:
		return "", ""
	}
	asked, _ := k.replied(e.Subject, id)
	c := asked.Call
	switch {
	case c.Kind != engine.CallAllow:
		return "", ""
	case e.Operation == engine.OpAsked:
		return fmt.Sprintf("asked for permission by %s, action %d: %s", c.By, id, c.Title), fmt.Sprintf("%s; what exactly will happen: %s; to what: %s", c.Reason, c.Act, c.Target)
	}
	said.Call = c
	return fmt.Sprintf("answered action %d, %s: %s", id, c.Title, said.Says()), said.Note
}
