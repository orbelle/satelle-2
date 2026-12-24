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

const operator = engine.StandsOperator

var orchestrator = engine.Actor{Name: engine.Orchestrator, Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}

type action struct {
	*engine.OpenCall
	Tags    []chip
	Asker   [][]chip
	Advises string
	Only    string
	Shared  bool
	Passes  bool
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
	Text    string
	Answer  string
	Bare    bool
	Follows string
}

func (e placed) listed() bool {
	return e.kind == engine.InActions || e.kind == engine.InStopped && (e.it == nil || e.it.Trial == nil)
}

func (e placed) action() bool {
	return e.kind == engine.InActions && e.it != nil && e.it.Call != nil && e.it.Call.For == engine.ForPerson
}

func calls(it *engine.Item) (all []*engine.OpenCall) {
	if it == nil || it.Ended {
		return nil
	}
	if it.Call != nil && it.Call.For == engine.ForPerson && it.Paused == nil {
		all = append(all, it.Call)
	}
	for _, open := range it.Open {
		switch {
		case open.Kind != engine.KindPerson:
		case open.Call != nil:
			all = append(all, open.Call)
		default:
			all = append(all, wordless(it, open))
		}
	}
	slices.SortFunc(all, func(a, b *engine.OpenCall) int { return cmp.Compare(a.ID, b.ID) })
	return all
}

func wordless(it *engine.Item, open engine.Attempt) *engine.OpenCall {
	l := personal(it, open)
	what := engine.WorkOf(open.Gate)
	return &engine.OpenCall{ID: l.Ask, Step: it.Step, For: engine.ForPerson, Call: engine.Call{Kind: engine.CallDecide, Title: l.What, Reason: l.Why,
		Options: []engine.Option{{Title: engine.ReplyYes, Follows: capital(what) + " passes."}, {Title: engine.ReplyNo, Follows: capital(what) + " fails, for your reason."}}}}
}

func (k *kept) left(it *engine.Item) (open []*engine.OpenCall) {
	return slices.DeleteFunc(calls(it), func(c *engine.OpenCall) bool { _, answered := k.given[c.ID]; return answered })
}

func (k *kept) first(it *engine.Item) *engine.OpenCall {
	all := k.left(it)
	if len(all) == 0 {
		all = calls(it)
	}
	if len(all) == 0 {
		return nil
	}
	return all[0]
}

func (k *kept) asked(it *engine.Item, id uint64) time.Time { return moment(k.event(it.ID, id)) }

func (k *kept) released(it *engine.Item, id uint64) (on, reviewed bool) {
	for _, e := range k.log[it.ID] {
		var ruling struct{ ID uint64 }
		if e.Operation == engine.OpReleased && json.Unmarshal([]byte(e.Evidence), &ruling) == nil && ruling.ID == id {
			on, reviewed = true, e.ActorKind == ledger.KindAgent
		}
	}
	return on, reviewed
}

func (p page) Questions(it *engine.Item) (all []*action) {
	for _, call := range calls(it) {
		all = append(all, p.action(it, call))
	}
	return all
}

func (p page) Question(l line) *action {
	it := p.state.Items[l.Item]
	for _, call := range calls(it) {
		if call.ID == l.Ask {
			return p.action(it, call)
		}
	}
	return nil
}

func (p page) action(it *engine.Item, call *engine.OpenCall) *action {
	_, given := p.kept.given[call.ID]
	a, answered := &action{OpenCall: call}, given || p.replied(it, call.ID)
	for _, address := range call.Links {
		to := point{Text: address}
		if secure(address) {
			to.Href = address
		}
		a.Leads = append(a.Leads, to)
	}
	if call.By != "" {
		a.Asker = p.asker(it, call)
	}
	judged := call != it.Call
	if a.Buttons = buttons(call.Call, judged); !judged {
		for i, o := range call.Options {
			a.Choices = append(a.Choices, choice{o, strconv.Itoa(i + 1)})
		}
	}
	who := engine.ForOrchestrator
	if !call.Unmarked() && it.Trial == nil {
		who = operator
	}
	if answered {
		who = ""
	}
	if who == engine.ForOrchestrator {
		a.Shared = p.applied.MayLead(orchestrator, it) == nil
		a.Passes = !a.Shared && it.Trial == nil
	}
	on, reviewed := p.kept.released(it, call.ID)
	if advice := call.Advice; advice != nil {
		by := advice.By
		if reviewed {
			by = "The orchestrator"
		}
		a.Advises = by + " recommends " + advice.Answer + ": " + advice.Reason
	} else if on {
		a.Only = call.Mark
	}
	a.Tags = p.tagged(who, call.Kind, p.about(it), p.kept.asked(it, call.ID))
	if reviewed {
		a.Tags = append(a.Tags, chip{Key: "reviewed", Text: engine.ForOrchestrator})
	}
	if answered {
		return a
	}
	what, may := cloud.ActReply, p.named && p.applied.MayReply(p.who, it, call) == nil
	if judged {
		what, may = cloud.ActAnswer, p.judging(it, call.ID)
	}
	if may {
		f := p.form(cloud.Act{What: what, About: it.ID, For: call.ID})
		a.Form = &f
	}
	return a
}

func (p page) judging(it *engine.Item, question uint64) bool {
	return it != nil && p.works(it) && !p.replied(it, question) &&
		slices.ContainsFunc(engine.Asks(p.applied, it, p.who), func(open engine.Attempt) bool { return open.Event() == question })
}

func (p page) about(it *engine.Item) chip {
	return chip{Key: "story", Text: it.ID, Href: p.Story(it.ID)}
}

func (p page) tagged(who, kind string, about chip, since time.Time) (tags []chip) {
	if who != "" {
		tags = append(tags, chip{Key: "who", Text: who})
	}
	tags = append(tags, chip{Key: "kind", Text: kind}, about)
	if !since.IsZero() {
		at := p.age(since)
		tags = append(tags, chip{Key: "waiting", Aged: &at})
	}
	return tags
}

func (p page) demand(e placed) *action {
	who := operator
	if p.kept.turn(e) == engine.ForOrchestrator {
		who = engine.ForOrchestrator
	}
	about := chip{Key: ofQueue.name(), Text: e.queue, Href: p.leads(e)}
	if e.it != nil {
		about = p.about(e.it)
	}
	title, _ := shorten(p.asks(e), longest)
	return &action{OpenCall: &engine.OpenCall{Call: engine.Call{Kind: engine.CallDo, Title: title}}, Tags: p.tagged(who, engine.CallDo, about, p.kept.stood(e))}
}

func buttons(c engine.Call, judged bool) []button {
	back := button{Text: "Send back", Answer: engine.ReplyBack, Follows: "The step begins again with your question, and can ask anew."}
	switch {
	case judged:
		return []button{{Text: capital(engine.ReplyYes), Answer: engine.ReplyYes, Bare: true, Follows: c.Options[0].Follows}, {Text: capital(engine.ReplyNo), Answer: engine.ReplyNo, Follows: c.Options[1].Follows}}
	case c.Kind == engine.CallDo:
		return []button{
			{Text: capital(engine.ReplyDone), Answer: engine.ReplyDone, Bare: true, Follows: "The step begins again, and is told that you did it."},
			{Text: "Cannot do it", Answer: engine.ReplyCannot, Follows: "The step begins again, and is told that you cannot do it, and why."},
			back,
		}
	case c.Kind == engine.CallAllow:
		return []button{
			{Text: "Allow once", Answer: engine.ReplyOnce, Bare: true, Follows: "The step begins again, and may do this in that one run."},
			{Text: "Always allow", Answer: engine.ReplyAlways, Bare: true, Follows: "This one run may do it, and it asks for a rule of the factory, which comes into force only once it is reviewed."},
			{Text: "Refuse", Answer: engine.ReplyNo, Follows: c.Refused},
			back,
		}
	}
	return []button{{Text: "Choose", Bare: true}, {Text: "None of these", Answer: engine.ReplyNone, Follows: "The step begins again, and is told that no option fits, and why."}, back}
}

func (a action) Names() string { return cmp.Or(a.Value, "Reason") }

func (a action) Needed() string {
	var names []string
	for _, b := range a.Buttons {
		if !b.Bare {
			names = append(names, b.Text)
		}
	}
	return "Needed for " + strings.Join(names, " and ")
}

func secure(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Scheme == "https" && u.Hostname() != ""
}

func (p page) asker(it *engine.Item, call *engine.OpenCall) [][]chip {
	who := []chip{{Look: "name", Text: call.By}}
	log := p.kept.log[it.ID]
	i := slices.IndexFunc(log, func(e ledger.Event) bool { return e.Sequence == call.ID })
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
