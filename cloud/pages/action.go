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

const operator = engine.Operator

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
	Who     []string
	Else    []string
	Change  string

	Declined string
	Over     string
}

type choice struct {
	engine.Option
	Answer string
}

type button struct {
	Text    string
	Answer  string
	Bare    bool
	Closed  bool
	Follows string
	Keeps   bool

	Recommended bool
}

func (e placed) listed() bool {
	return e.kind == engine.InActions || e.kind == engine.InStopped && (e.it == nil || e.it.Trial == nil)
}

func (e placed) action() bool {
	return e.kind == engine.InActions && e.it != nil && e.it.Call != nil && e.it.Call.For == engine.ForPerson
}

func (k *kept) calls(it *engine.Item) (all []*engine.OpenCall) {
	if it == nil || it.Ended {
		return nil
	}
	if it.Call != nil && it.Call.For == engine.ForPerson && it.Paused == nil {
		all = append(all, it.Call)
	}
	if question := k.station(it); question != nil {
		all = append(all, question)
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

func (k *kept) station(it *engine.Item) *engine.OpenCall {
	if it == nil || it.Call != nil {
		return nil
	}
	return engine.Question(k.applied, k.state, it.ID)
}

func (k *kept) asking(it *engine.Item, id uint64) *engine.OpenCall {
	if it == nil {
		return nil
	}
	if open := cmp.Or(it.Call, k.station(it)); open != nil && open.ID == id {
		return open
	}
	return nil
}

func wordless(it *engine.Item, open engine.Attempt) *engine.OpenCall {
	l := personal(it, open)
	what := engine.WorkOf(open.Gate)
	return &engine.OpenCall{ID: l.Ask, Step: it.Step, For: engine.ForPerson, Call: engine.Call{Kind: engine.CallDecide, Title: l.What, Reason: l.Why,
		Options: []engine.Option{{Title: engine.ReplyYes, Follows: capital(what) + " passes."}, {Title: engine.ReplyNo, Follows: capital(what) + " fails, for your reason."}}}}
}

func (k *kept) left(it *engine.Item) (open []*engine.OpenCall) {
	return slices.DeleteFunc(k.calls(it), func(c *engine.OpenCall) bool { _, answered := k.given[c.ID]; return answered })
}

func (k *kept) first(it *engine.Item) *engine.OpenCall {
	all := k.left(it)
	if len(all) == 0 {
		all = k.calls(it)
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

func (p page) Question(l line) *action {
	it := p.state.Items[l.Item]
	all := p.kept.calls(it)
	for _, call := range all {
		if call.ID == l.Ask {
			return p.action(it, call)
		}
	}
	if e := p.kept.placed[l.Item]; l.Ask == 0 && len(all) == 0 && e.it != nil && e.listed() && p.kept.turn(e) == operator {
		a := p.demand(e)
		if a.Title != l.What {
			a.Reason = l.What
		}
		return a
	}
	return nil
}

func (p page) action(it *engine.Item, call *engine.OpenCall) *action {
	_, given := p.kept.given[call.ID]
	a, answered := &action{OpenCall: call}, given || p.replied(it, call.ID)
	a.Leads = linked(call.Links)
	if call.By != "" {
		a.Asker = p.asker(it, call)
	}
	station := call.Station != ""
	judged := call != it.Call && !station
	if a.Buttons = buttons(call.Call, judged); station {
		for i := range a.Buttons {
			a.Buttons[i].Closed = !p.named || engine.MayAnswer(p.applied, p.state, it.ID, i+1, p.who) != nil
		}
	} else if !judged {
		if len(call.Moves) != 0 {
			a.Declined = it.Declined
		} else {
			for i, o := range call.Options {
				a.Choices = append(a.Choices, choice{o, strconv.Itoa(i + 1)})
			}
		}
		p.going(a, it)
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
	a.Tags = p.tagged(who, call.Kind, p.kept.asked(it, call.ID), p.about(it))
	if reviewed {
		a.Tags = append(a.Tags, chip{Key: "reviewed", Text: engine.ForOrchestrator})
	}
	if answered {
		return a
	}
	what, may := cloud.ActReply, func(by engine.Actor) bool { return p.applied.MayReply(by, it, call) == nil }
	switch {
	case station:
		may = func(by engine.Actor) bool {
			return slices.ContainsFunc(a.Buttons, func(b button) bool {
				n, _ := strconv.Atoi(b.Answer)
				return engine.MayAnswer(p.applied, p.state, it.ID, n, by) == nil
			})
		}
	case judged:
		what, may = cloud.ActAnswer, func(by engine.Actor) bool { return p.judging(it, call.ID, by) }
	}
	if p.named && may(p.who) {
		f := p.form(cloud.Act{What: what, About: it.ID, For: call.ID})
		a.Form = &f
		return a
	}
	if a.Who = p.applied.Who(may); station && len(a.Who) == 0 {
		p.elsewhere(a, it)
	}
	return a
}

func (p page) going(a *action, it *engine.Item) {
	replies := p.named && p.applied.MayReply(p.who, it, a.OpenCall) == nil
	for i := range a.Buttons {
		b := &a.Buttons[i]
		says, err := engine.Goes(p.applied, p.state, it.ID, b.Answer, p.who)
		if says == "" {
			continue
		}
		if b.Keeps {
			says = strings.TrimSpace(b.Follows + " " + says)
		}
		if b.Closed = replies && err != nil; b.Closed {
			says += " You cannot give this answer: " + err.Error() + "."
		}
		b.Follows = says
	}
}

func (p page) elsewhere(a *action, it *engine.Item) {
	changes := func(by engine.Actor) bool {
		return it.Stay != "" && engine.Rewordable(p.applied, p.state, it.ID, by) == nil
	}
	may := func(by engine.Actor) bool {
		return p.applied.MayWork(by, it) == nil && (changes(by) || len(engine.Routes(p.applied, p.state, it.ID, by)) != 0)
	}
	by := p.who
	if !p.named || !may(by) {
		if a.Who = p.applied.Who(may); len(a.Who) == 0 {
			return
		}
		by, _ = p.applied.Person(a.Who[0])
	}
	for _, way := range engine.Routes(p.applied, p.state, it.ID, by) {
		command := "satelle move " + it.ID + " " + way.To
		if len(way.At) == 0 {
			a.Else = append(a.Else, command)
		}
		for _, at := range way.At {
			a.Else = append(a.Else, command+" --at "+at)
		}
	}
	if changes(by) {
		a.Else, a.Change = append(a.Else, "satelle story revise "+it.ID+" FILE"), p.Story(it.ID)
	}
}

func (p page) judging(it *engine.Item, question uint64, by engine.Actor) bool {
	return it != nil && p.applied.MayWork(by, it) == nil && !p.replied(it, question) &&
		slices.ContainsFunc(engine.Asks(p.applied, it, by), func(open engine.Attempt) bool { return open.Event() == question })
}

func (p page) about(it *engine.Item) chip {
	return chip{Key: "story", ID: it.ID, Href: p.Story(it.ID)}
}

func (p page) tagged(who, kind string, since time.Time, about ...chip) (tags []chip) {
	if who != "" {
		tags = append(tags, chip{Key: "who", Text: who})
	}
	tags = append(append(tags, chip{Key: "kind", Text: kind}), about...)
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
	a := &action{OpenCall: &engine.OpenCall{Call: engine.Call{Kind: engine.CallDo, Title: p.asks(e)}}, Tags: p.tagged(who, engine.CallDo, p.kept.stood(e), about)}
	switch {
	case who != operator:
	case e.it != nil:
		p.elsewhere(a, e.it)
	case !slices.ContainsFunc(e.lines, func(l line) bool { return len(p.Starts(l)) != 0 }):
		a.Who = p.applied.Who(func(by engine.Actor) bool {
			return slices.ContainsFunc(e.lines, func(l line) bool { return p.starts(l, by) })
		})
	}
	return a
}

func buttons(c engine.Call, judged bool) []button {
	back := button{Text: "Send back", Answer: engine.ReplyBack, Follows: "The step begins again with your question, and can ask anew."}
	none := button{Text: "None of these", Answer: engine.ReplyNone, Follows: "The step begins again, and is told that no option fits, and why."}
	var options []button
	for i, o := range c.Options {
		options = append(options, button{Text: o.Title, Answer: strconv.Itoa(i + 1), Bare: true, Follows: o.Follows, Keeps: true, Recommended: o.Recommended})
	}
	switch {
	case c.Station != "":
		return options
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
			{Text: "Always allow", Answer: engine.ReplyAlways, Bare: true, Keeps: true, Follows: "This one run may do it, and it asks for a rule of the factory, which comes into force only once it is reviewed."},
			{Text: "Refuse", Answer: engine.ReplyNo, Follows: c.Refused, Keeps: true},
			back,
		}
	case len(c.Moves) != 0:
		return append(options, none, back)
	}
	return []button{{Text: "Choose", Bare: true}, none, back}
}

func (a action) Names() string { return cmp.Or(a.Value, "Reason") }

func (a action) Needed() string {
	var names []string
	for _, b := range a.Buttons {
		if !b.Bare && !b.Closed {
			names = append(names, b.Text)
		}
	}
	if len(names) == 0 {
		return "It may be left empty"
	}
	return "Needed for " + strings.Join(names, " and ")
}

func linked(addresses []string) (leads []point) {
	for _, address := range addresses {
		to := point{Text: address}
		if secure(address) {
			to.Href = address
		}
		leads = append(leads, to)
	}
	return leads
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
			return [][]chip{append(who, chip{Look: "name", Text: p.kept.short(s.where()), Whole: p.On(s.where())})}
		}
	}
	return [][]chip{who}
}

func (k *kept) replied(about string, action uint64) (r engine.Replied, at uint64) {
	var asks engine.Call
	var asksToMove uint64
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
		case at != 0 && at == asksToMove && (e.Operation == engine.OpDeclined || e.Operation == engine.OpReworded && read(e).Withdrawn):
			r, at = engine.Replied{Call: asks}, 0
		default:
			if e.Operation == engine.OpMoved {
				asksToMove = 0
			}
			if said := answeredIn(e); said != nil && said.ID == action {
				asks, asksToMove = said.Question, 0
				r, at = engine.Replied{Call: asks, ID: said.ID, Step: e.Station, Answer: said.Answer, Note: said.Note, By: e.Actor}, e.Sequence
				if e.Operation == engine.OpRequested {
					asksToMove = at
				}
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

func answeredIn(e ledger.Event) *engine.Answered {
	if e.Operation != engine.OpMoved && e.Operation != engine.OpRequested {
		return nil
	}
	var a engine.Action
	json.Unmarshal([]byte(e.Evidence), &a)
	return a.Answered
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
	case engine.OpMoved, engine.OpRequested:
		if a := answeredIn(e); a != nil {
			goes := "which moved it to "
			if e.Operation == engine.OpRequested {
				goes = "which asks for the move to "
			}
			return fmt.Sprintf("answered action %d, %s: %s, %s%s", a.ID, a.Question.Title, engine.Replied{Call: a.Question, Answer: a.Answer}.Says(), goes, read(e).To), a.Note
		}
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
		if engine.IsNote(e) {
			return fmt.Sprintf("note %d for the agent", e.Sequence), said.Text
		}
		return fmt.Sprintf("message %d to the orchestrator", e.Sequence), said.Text
	case engine.OpWishDeclined:
		return fmt.Sprintf("declined message %d", said.Message), said.Text + "; what else would be affected: " + said.Affects
	case engine.OpWishAnswered:
		return fmt.Sprintf("answered message %d", said.Message), said.Text
	}
	return "", ""
}

func utc(at time.Time) string { return at.UTC().Format("2006-01-02 15:04") + " UTC" }
