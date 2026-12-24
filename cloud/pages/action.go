package pages

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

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
	if p.named && p.applied.MayReply(p.who, it, it.Call) == nil {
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

func (k *kept) event(id string, sequence uint64) (e ledger.Event) {
	log := k.log[id]
	i, found := slices.BinarySearchFunc(log, sequence, func(e ledger.Event, at uint64) int { return cmp.Compare(e.Sequence, at) })
	if found {
		e = log[i]
	}
	return e
}

func (k *kept) answer(it *engine.Item) []string {
	if len(it.Given) == 0 {
		return nil
	}
	act := k.event(it.ID, it.Given[len(it.Given)-1].Event).Session
	if !cloud.ActID(act) {
		return nil
	}
	return withBack(act)
}

type answered struct {
	ID, For, Reply            uint64
	Answer, Note, Asked, What string
	Reason, BackBy            string
	Sent, BackAt              time.Time
}

func answeredBy(e ledger.Event) (a answered) {
	json.Unmarshal([]byte(e.Evidence), &a)
	return a
}

type talked struct {
	Text, Agent, Reason, Draft, Title string
	Drafts                            []struct{}
}

func talkOf(e ledger.Event) (t talked) {
	json.Unmarshal([]byte(e.Evidence), &t)
	return t
}

func (k *kept) history(e ledger.Event) (did, reason string) {
	says := func(action uint64, answer string) string {
		var asked engine.Result
		json.Unmarshal([]byte(k.event(e.Subject, action).Evidence), &asked)
		if asked.Call == nil {
			return fmt.Sprintf("action %d: %s", action, answer)
		}
		return fmt.Sprintf("action %d, %s: %s", action, asked.Call.Title, engine.Replied{Call: *asked.Call, Answer: answer}.Says())
	}
	switch e.Operation {
	case engine.OpCreated:
		if takes := engine.TakenBy(e); takes != nil {
			return "created " + e.Subject + ", which takes up " + strings.Join(takes.Requests, ", "), takes.Reason
		}
	case engine.OpAsked:
		var asked engine.Result
		if json.Unmarshal([]byte(e.Evidence), &asked) == nil && asked.Call != nil {
			if c := asked.Call; c.Kind == engine.CallAllow {
				return fmt.Sprintf("asked for permission by %s, action %d: %s", c.By, e.Sequence, c.Title), fmt.Sprintf("%s; what exactly will happen: %s; to what: %s", c.Reason, c.Act, c.Target)
			}
			return fmt.Sprintf("asked action %d: %s", e.Sequence, asked.Call.Title), asked.Reason
		}
	case engine.OpAlertAdded, engine.OpAlertResolved:
		var words engine.Words
		json.Unmarshal([]byte(e.Evidence), &words)
		return e.Operation, words.Title
	case engine.OpReplied:
		a := answeredBy(e)
		return "answered " + says(a.ID, a.Answer), a.Note
	case engine.OpTakenBack:
		a := answeredBy(e)
		return fmt.Sprintf("took back answer %d to %s", a.Reply, says(a.ID, answeredBy(k.event(e.Subject, a.Reply)).Answer)), a.Reason
	case engine.OpTalkSaid:
		return "wrote to the agent", talkOf(e).Text
	case engine.OpTalkBegun:
		return "gave the word to " + cmp.Or(talkOf(e).Agent, "no agent"), ""
	case engine.OpTalkLapsed:
		return "will give the word to the agent again", talkOf(e).Reason
	case engine.OpTalkAnswered:
		a := talkOf(e)
		if len(a.Drafts) == 0 {
			return "the agent answered", a.Text
		}
		return fmt.Sprintf("the agent answered, with %d drafts", len(a.Drafts)), a.Text
	case engine.OpTalkFailed:
		return "the agent could not answer", talkOf(e).Reason
	case engine.OpTalkWorded:
		a := talkOf(e)
		return "changed " + a.Draft + " in the drafts", a.Title
	case cloud.OpTakenBack:
		if a := answeredBy(e); a.What == cloud.ActReply && a.For != 0 {
			return fmt.Sprintf("answered %s, at %s; %s took it back at %s, before a machine had it", says(a.For, a.Answer), utc(a.Sent), a.BackBy, utc(a.BackAt)), a.Asked
		}
	case cloud.OpRefused:
		if a := answeredBy(e); a.What == cloud.ActTakeBack {
			return "was refused to take back an answer", a.Reason
		}
	}
	return wished(e)
}

func wished(e ledger.Event) (did, reason string) {
	var said struct {
		Message       uint64
		Text, Affects string
	}
	json.Unmarshal([]byte(e.Evidence), &said)
	switch e.Operation {
	case engine.OpWishTold:
		return fmt.Sprintf("message %d to the orchestrator", e.Sequence), said.Text
	case engine.OpWishDeclined:
		return fmt.Sprintf("declined message %d", said.Message), said.Text + "; what else would be affected: " + said.Affects
	case engine.OpWishAnswered:
		return fmt.Sprintf("answered message %d", said.Message), said.Text
	}
	return "", ""
}

func utc(at time.Time) string { return at.UTC().Format("2006-01-02 15:04") + " UTC" }
