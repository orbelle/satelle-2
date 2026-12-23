package engine

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	CallDo     = "do"
	CallDecide = "decide"

	ReplyDone   = "done"
	ReplyCannot = "cannot"
	ReplyNone   = "none"
	ReplyBack   = "back"

	NoRoom = "the limit of actions that are open to the operator at once is reached"
)

type Call struct {
	Kind    string   `toml:"kind"`
	Title   string   `toml:"title"`
	Reason  string   `toml:"reason"`
	Steps   []string `toml:"steps,omitempty" json:",omitempty"`
	Links   []string `toml:"links,omitempty" json:",omitempty"`
	Command string   `toml:"command,omitempty,multiline" json:",omitempty"`
	Value   string   `toml:"value,omitempty" json:",omitempty"`
	Options []Option `toml:"options,omitempty" json:",omitempty"`
	By      string   `toml:"-" json:",omitempty"`
}

type Option struct {
	Title       string `toml:"title"`
	Follows     string `toml:"follows"`
	Recommended bool   `toml:"recommended,omitempty" json:",omitempty"`
}

type OpenCall struct {
	Call
	ID       uint64
	At       time.Time
	Step     string
	For      string
	Added    bool
	Said     string
	Revision string
	Review   Outcome
	Waits    uint64
}

type Replied struct {
	Call   Call
	ID     uint64
	Step   string
	Answer string
	Note   string
	By     string
}

type GivenAnswer struct {
	Event uint64
	At    time.Time
	Replied
	Over   string
	OverAt time.Time

	call    *OpenCall
	replied *Replied
	refused *Replied
	work    *Outcome
}

type takenBack struct {
	ID     uint64
	Reply  uint64
	Reason string `json:",omitempty"`
}

type reply struct {
	ID     uint64
	Answer string
	Note   string `json:",omitempty"`
}

type ruling struct {
	ID     uint64
	Reason string
}

func ReadCall(data []byte) (*Call, error) {
	var c Call
	err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&c)
	var strict *toml.StrictMissingError
	if errors.As(err, &strict) {
		err = fmt.Errorf("unknown key %s", strings.Join(strict.Errors[0].Key(), "."))
	}
	return read(c, err)
}

func CallOf(data []byte) (*Call, error) {
	var c Call
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	err := d.Decode(&c)
	if err == nil && c.By != "" {
		err = errors.New("unknown key by")
	}
	return read(c, err)
}

func read(c Call, err error) (*Call, error) {
	if err != nil {
		return nil, fmt.Errorf("the action cannot be read: %w", err)
	}
	return &c, nil
}

func (c Call) TOML() (string, error) {
	text, err := toml.Marshal(c)
	return string(text), err
}

func (c Call) Changed(change func(string) string) *Call {
	each := func(texts []string) []string {
		texts = slices.Clone(texts)
		for i := range texts {
			texts[i] = change(texts[i])
		}
		return texts
	}
	c.Kind, c.Title, c.Reason, c.Command, c.Value = change(c.Kind), change(c.Title), change(c.Reason), change(c.Command), change(c.Value)
	c.Steps, c.Links, c.Options = each(c.Steps), each(c.Links), slices.Clone(c.Options)
	for i, o := range c.Options {
		c.Options[i].Title, c.Options[i].Follows = change(o.Title), change(o.Follows)
	}
	return &c
}

func (c Call) fault() error {
	blank := func(text string) bool { return strings.TrimSpace(text) == "" }
	wrong := func(format string, args ...any) error {
		return refuse("the action does not fit: "+format, args...)
	}
	switch {
	case c.Kind != CallDo && c.Kind != CallDecide:
		return wrong("its kind is %q, and not %s or %s", c.Kind, CallDo, CallDecide)
	case blank(c.Title):
		return wrong("it has no title")
	case blank(c.Reason):
		return wrong("it has no reason")
	case c.Kind == CallDo && (len(c.Steps) == 0 || slices.ContainsFunc(c.Steps, blank)):
		return wrong("a %s has steps, and none of them is empty", CallDo)
	case c.Kind == CallDo && len(c.Options) != 0:
		return wrong("a %s has no options", CallDo)
	case c.Kind == CallDo:
		return nil
	case len(c.Steps)+len(c.Links) != 0 || c.Command != "" || c.Value != "":
		return wrong("a %s has no steps, links, command or value", CallDecide)
	case len(c.Options) == 0:
		return wrong("a %s has two options or more, and this has none", CallDecide)
	}
	recommended := 0
	for i, o := range c.Options {
		if blank(o.Title) || blank(o.Follows) {
			return wrong("option %d does not have both a title and what follows from it", i+1)
		}
		if o.Recommended {
			recommended++
		}
	}
	switch {
	case len(c.Options) == 1:
		return wrong("with one option this is no decision, and the work goes on with that option: %s", c.Options[0].Title)
	case recommended != 1:
		return wrong("exactly one option is recommended, and here %d are", recommended)
	}
	return nil
}

func (c Call) Answers() (answers []string) {
	if c.Kind == CallDo {
		return []string{ReplyDone, ReplyCannot, ReplyBack}
	}
	for i := range c.Options {
		answers = append(answers, strconv.Itoa(i+1))
	}
	return append(answers, ReplyNone, ReplyBack)
}

func (r Replied) Says() string {
	if n, err := strconv.Atoi(r.Answer); err == nil && n > 0 && n <= len(r.Call.Options) {
		return r.Answer + ": " + r.Call.Options[n-1].Title
	}
	return r.Answer
}

func (c OpenCall) awaits() string {
	switch {
	case c.Waits != 0:
		return fmt.Sprintf("waits for room, action %d: %s: %s", c.ID, c.Title, NoRoom)
	case c.For == ForReview:
		return fmt.Sprintf("waits until action %d is reviewed", c.ID)
	case c.For == ForOrchestrator:
		return fmt.Sprintf("waits for the orchestrator, action %d: %s", c.ID, c.Title)
	}
	return fmt.Sprintf("waits for the operator, action %d: %s", c.ID, c.Title)
}

func EndsWork(e ledger.Event) bool {
	if e.Operation != OpAsked {
		return e.Operation == OpFinished
	}
	var r Result
	return json.Unmarshal([]byte(e.Evidence), &r) == nil && r.Attempt != 0
}

func (b *Book) Ask(id string, c Call, by Actor) (action uint64, err error) {
	err = b.on(id, by, func(v view) (entry, error) {
		if !by.is(Orchestrator) {
			return entry{}, refuse("an action is added by a person of the factory or the orchestrator, and %s is neither", by.Name)
		}
		if open := v.it.Call; open != nil {
			return entry{}, refuse("%s has an open action already, %d: %s", id, open.ID, open.Title)
		}
		if err := c.fault(); err != nil {
			return entry{}, err
		}
		c.By = by.Name
		action = b.f.head.Sequence + 1
		return entry{OpAsked, id, v.it.Step, Result{Visit: v.it.Visit, Revision: v.it.Revision.ID, Report: Report{Call: &c}}}, nil
	})
	return action, err
}

func (b *Book) Reply(action uint64, answer, note string, by Actor) error {
	return b.record(by, func() (entry, error) {
		if err := b.f.operator("an action is answered", by); err != nil {
			return entry{}, err
		}
		it, err := b.f.calls(action, ForPerson)
		if err != nil {
			return entry{}, err
		}
		switch blank := strings.TrimSpace(note) == ""; {
		case !slices.Contains(it.Call.Answers(), answer):
			return entry{}, refuse("%q does not answer action %d: the answers are %s", answer, action, strings.Join(it.Call.Answers(), ", "))
		case answer == ReplyBack && blank:
			return entry{}, refuse("an action is sent back with a note that says what is asked")
		case answer == ReplyDone && it.Call.Value != "" && blank:
			return entry{}, refuse("action %d asks for a value, %s, and the note holds it", action, it.Call.Value)
		}
		return entry{OpReplied, it.ID, it.Step, reply{action, answer, note}}, nil
	})
}

func (f *folder) operator(what string, by Actor) error {
	if _, named := f.applied.Person(by.Name); !named || by.Kind != ledger.KindPerson {
		return refuse("%s by the operator, who is a person of this factory, and %s is not one", what, by.Name)
	}
	return nil
}

func (b *Book) TakeBack(answer uint64, reason string, by Actor) (item string, err error) {
	err = b.record(by, func() (entry, error) {
		if err := b.f.operator("an answer is taken back", by); err != nil {
			return entry{}, err
		}
		for _, it := range b.f.state.Items {
			i := it.given(answer)
			if i < 0 {
				continue
			}
			g := it.Given[i]
			if g.Over != "" {
				return entry{}, refuse("answer %d cannot be taken back: %s at %s", answer, g.Over, g.OverAt.UTC().Format(time.RFC3339))
			}
			item = it.ID
			return entry{OpTakenBack, it.ID, it.Step, takenBack{g.ID, answer, reason}}, nil
		}
		return entry{}, refuse("there is no answer %d", answer)
	})
	return item, err
}

func (it *Item) given(answer uint64) int {
	return slices.IndexFunc(it.Given, func(g GivenAnswer) bool { return g.Event == answer })
}

func (it *Item) changesLast(change func(*GivenAnswer)) {
	if len(it.Given) == 0 {
		return
	}
	it.Given = slices.Clone(it.Given)
	change(&it.Given[len(it.Given)-1])
}

func (it *Item) settlesAnswer(what string, at time.Time) {
	it.changesLast(func(g *GivenAnswer) {
		if g.Over == "" {
			g.Over, g.OverAt = what, at
		}
	})
}

func (it *Item) dropsWork() { it.changesLast(func(g *GivenAnswer) { g.work = nil }) }

func (it *Item) takenBack(e ledger.Event, at time.Time, answer uint64) error {
	i := it.given(answer)
	if i < 0 || it.Given[i].Over != "" {
		return fmt.Errorf("%s has no answer %d that can be taken back", it.ID, answer)
	}
	g := it.Given[i]
	it.resume(at)
	it.again(e.Sequence, at)
	it.Call, it.Replied, it.Refused, it.Work = g.call, g.replied, g.refused, g.work
	it.settlesAnswer(e.Actor+" took it back", at)
	return nil
}

func (f *folder) calls(action uint64, of string) (*Item, error) {
	for _, it := range f.state.Items {
		if it.Call == nil || it.Call.ID != action {
			continue
		}
		if it.Call.For != of {
			return nil, refuse("action %d is not for this now: %s %s", action, it.ID, it.Call.awaits())
		}
		return it, nil
	}
	return nil, refuse("there is no open action %d", action)
}

func (b *Book) Release(action uint64, reason string, by Actor) error {
	return b.rule(OpReleased, action, reason, by)
}

func (b *Book) Withdraw(action uint64, reason string, by Actor) error {
	return b.rule(OpWithdrawn, action, reason, by)
}

func (b *Book) rule(op string, action uint64, reason string, by Actor) error {
	return b.record(by, func() (entry, error) {
		if !by.is(Orchestrator) {
			return entry{}, refuse("an action is passed or withdrawn by a person of the factory or the orchestrator, and %s is neither", by.Name)
		}
		if strings.TrimSpace(reason) == "" {
			return entry{}, refuse("an action is passed or withdrawn with a reason")
		}
		it, err := b.f.calls(action, ForOrchestrator)
		if err != nil {
			return entry{}, err
		}
		if op == OpReleased && it.Call.Waits != 0 {
			return entry{}, refuse("action %d needs no pass, and opens in its turn: %s %s", action, it.ID, it.Call.awaits())
		}
		return entry{op, it.ID, it.Step, ruling{action, reason}}, nil
	})
}

func Dealt(events []ledger.Event, n int) (dealt []Replied, err error) {
	var said []uint64
	asked, back := map[uint64]Call{}, map[uint64]bool{}
	for _, e := range events {
		switch e.Operation {
		case OpAsked:
			err = with(e, func(v Result) { asked[e.Sequence] = *v.Call })
		case OpReplied:
			err = with(e, func(v reply) {
				said = append(said, e.Sequence)
				dealt = append(dealt, Replied{Call: asked[v.ID], ID: v.ID, Step: e.Station, Answer: v.Answer, Note: v.Note, By: e.Actor})
			})
		case OpTakenBack:
			err = with(e, func(v takenBack) { back[v.Reply] = true })
		}
		if err != nil {
			return nil, err
		}
	}
	for i, answer := range slices.Backward(said) {
		if back[answer] {
			dealt = slices.Delete(dealt, i, i+1)
		}
	}
	slices.Reverse(dealt)
	return dealt[:min(n, len(dealt))], nil
}

func (open Attempt) calls(r Result) (*Call, error) {
	if r.Gate != "" || open.Kind != KindAgent && open.Kind != KindCommand {
		return nil, refuse("only the agent or the script of a step ends its work with an action")
	}
	c := *r.Call
	c.By = cmp.Or(open.Agent, open.Command)
	return &c, nil
}

func (f *folder) asked(it *Item, e ledger.Event, at time.Time, v Result) {
	it.settlesAnswer(fmt.Sprintf("action %d was asked", e.Sequence), at)
	if v.Attempt != 0 {
		f.finished(it, e.Sequence, at, v)
		it.Work = nil
	} else {
		it.tally(at, f.applied.set(it.Version).Workflows[it.Workflow].asks(it))
		f.leave(it, at)
		it.resume(at)
		it.Open = map[string]Attempt{}
	}
	it.Call = &OpenCall{Call: *v.Call, ID: e.Sequence, At: at, Step: it.Step, For: ForReview, Added: v.Attempt == 0, Said: v.Reason, Revision: v.Revision}
	if f.applied.set(it.Version).Actions.of(v.Call.Kind) == nil {
		it.lineUp(e.Sequence, at)
	}
}

func (it *Item) hands(to string, at time.Time) *OpenCall {
	open := *it.Call
	open.For, open.At, open.Waits = to, at, 0
	it.Call = &open
	return it.Call
}

func (it *Item) lineUp(seq uint64, at time.Time) {
	it.hands(ForOrchestrator, at).Waits = seq
}

func (f *folder) opens(at time.Time) {
	for {
		var next *Item
		open := 0
		for _, it := range f.called {
			switch {
			case it.Call.For == ForPerson:
				open++
			case it.Call.Waits != 0 && (next == nil || it.Call.Waits < next.Call.Waits):
				next = it
			}
		}
		if next == nil || !f.applied.set(f.applied.Current).Actions.room(open) {
			return
		}
		next.hands(ForPerson, at)
	}
}

func (f *folder) reviewed(it *Item, e ledger.Event, at time.Time, v Result) {
	it.resume(at)
	if v.Verdict == Passed {
		it.lineUp(e.Sequence, at)
		return
	}
	if v.Verdict == Failed && !it.Call.Added {
		if it.Refusals++; it.Refusals < f.applied.set(it.Version).Actions.of(it.Call.Kind).Refusals {
			it.refused(e, at, v.Reason)
			return
		}
	}
	it.hands(ForOrchestrator, at).Review = Outcome{Verdict: v.Verdict, Reason: v.Reason}
}

func (it *Item) refused(e ledger.Event, at time.Time, reason string) {
	it.Refused = &Replied{Call: it.Call.Call, ID: it.Call.ID, Step: it.Step, Note: reason, By: e.Actor}
	it.again(e.Sequence, at)
}

func (it *Item) again(seq uint64, at time.Time) {
	request, requested, asked, refusals := it.Request, it.Requested, it.Asked, it.Refusals
	it.enter(it.Step, seq, at)
	it.Request, it.Requested, it.Asked, it.Refusals = request, requested, asked, refusals
}

func (it *Item) replied(e ledger.Event, at time.Time, v reply) {
	said := Replied{Call: it.Call.Call, ID: v.ID, Step: it.Step, Answer: v.Answer, Note: v.Note, By: e.Actor}
	it.Given = append(slices.Clone(it.Given), GivenAnswer{Event: e.Sequence, At: at, Replied: said, call: it.Call, replied: it.Replied, refused: it.Refused, work: it.Work})
	it.Replied = &said
	it.Refused = nil
	it.again(e.Sequence, at)
}

func (r *Replied) at(step string) *Replied {
	along := *r
	along.Step = step
	return &along
}

func (it *Item) takesAlong(was Step, v Action) {
	for _, had := range []**Replied{&it.Replied, &it.Refused} {
		switch r := *had; {
		case r == nil || r.Step != v.Step:
		case !was.works() || v.Cause == CauseSkip:
			*had = r.at(v.To)
		case v.Cause == CausePass:
			*had = nil
		}
	}
}
