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
	CallAllow  = "allow"

	ReplyDone   = "done"
	ReplyCannot = "cannot"
	ReplyNone   = "none"
	ReplyBack   = "back"
	ReplyOnce   = "once"
	ReplyAlways = "always"
	ReplyNo     = "no"
	ReplyYes    = "yes"

	NoRoom = "the limit of actions that are open to the operator at once is reached"

	thePermission = "the permission"
)

var CallKinds = []string{CallDo, CallDecide, CallAllow}

type Call struct {
	Kind    string   `toml:"kind"`
	Title   string   `toml:"title"`
	Reason  string   `toml:"reason"`
	Only    string   `toml:"only,omitempty" json:",omitempty"`
	Steps   []string `toml:"steps,omitempty" json:",omitempty"`
	Links   []string `toml:"links,omitempty" json:",omitempty"`
	Command string   `toml:"command,omitempty,multiline" json:",omitempty"`
	Value   string   `toml:"value,omitempty" json:",omitempty"`
	Options []Option `toml:"options,omitempty" json:",omitempty"`
	Act     string   `toml:"act,omitempty" json:",omitempty"`
	Target  string   `toml:"target,omitempty" json:",omitempty"`
	Refused string   `toml:"refused,omitempty" json:",omitempty"`
	By      string   `toml:"-" json:",omitempty"`
	Gate    string   `toml:"-" json:",omitempty"`
	Station string   `toml:"-" json:",omitempty"`
	Work    bool     `toml:"-" json:",omitempty"`

	Moves []CallMove `toml:"moves,omitempty" json:",omitempty"`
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
	First    bool
	Own      bool
	Mark     string
	Advice   *Advice
	Passed   *Passing
	Before   *Clocks
}

type Passing struct {
	By     string
	Person bool
	At     time.Time
}

type Clocks struct {
	At      time.Time
	Entered time.Time
	Began   time.Time
	Since   time.Time
	Rested  time.Duration
	Idle    time.Duration
}

type Replied struct {
	Call   Call
	ID     uint64
	Step   string
	Answer string
	Note   string
	By     string
	At     time.Time

	Orchestrator bool

	used bool
}

type GivenAnswer struct {
	Event uint64
	Replied
	Over   string
	OverAt time.Time
	BackBy string

	call    *OpenCall
	replied *Replied
	refused *Replied
	work    *Outcome
	undone  bool
}

func (g GivenAnswer) Asked() *OpenCall { return g.call }

type takenBack struct {
	ID     uint64
	Reply  uint64
	Reason string `json:",omitempty"`
}

type recalled struct {
	ID     uint64
	Kind   string
	Title  string
	Reason string
	Ends   bool `json:",omitempty"`

	matter Matter
}

type reply struct {
	ID     uint64
	Answer string
	Note   string `json:",omitempty"`

	Attachments []ledger.Attachment `json:",omitempty"`
}

type ruling struct {
	ID     uint64
	Reason string `json:",omitempty"`
	Kind   string `json:",omitempty"`
	Only   string `json:",omitempty"`
	Answer string `json:",omitempty"`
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
	switch {
	case err == nil && c.By != "":
		err = errors.New("unknown key by")
	case err == nil && c.Gate != "":
		err = errors.New("unknown key gate")
	case err == nil && c.Station != "":
		err = errors.New("unknown key station")
	case err == nil && c.Work:
		err = errors.New("unknown key work")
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
	c.Kind, c.Title, c.Reason, c.Only = change(c.Kind), change(c.Title), change(c.Reason), change(c.Only)
	c.Command, c.Value = change(c.Command), change(c.Value)
	c.Act, c.Target, c.Refused = change(c.Act), change(c.Target), change(c.Refused)
	c.Steps, c.Links, c.Options = each(c.Steps), each(c.Links), slices.Clone(c.Options)
	for i, o := range c.Options {
		c.Options[i].Title, c.Options[i].Follows = change(o.Title), change(o.Follows)
	}
	c.Moves = slices.Clone(c.Moves)
	for i, m := range c.Moves {
		c.Moves[i] = CallMove{Answer: change(m.Answer), To: change(m.To)}
	}
	return &c
}

func severalLines(text string) bool { return strings.ContainsAny(strings.TrimSpace(text), "\r\n") }

func wrong(format string, args ...any) error {
	return refuse("the action does not fit: "+format, args...)
}

func blank(text string) bool { return strings.TrimSpace(text) == "" }

func (c Call) fault() error {
	if err := c.misfit(); err != nil {
		return err
	}
	return c.movesFit()
}

func (c Call) misfit() error {
	switch {
	case !slices.Contains(CallKinds, c.Kind):
		return wrong("its kind is %q, and not %s, %s or %s", c.Kind, CallDo, CallDecide, CallAllow)
	case blank(c.Title):
		return wrong("it has no title")
	case blank(c.Reason):
		return wrong("it has no reason")
	case c.Kind == CallAllow && (len(c.Steps)+len(c.Links)+len(c.Options) != 0 || c.Value != "" || c.Only != ""):
		return wrong("an %s has no steps, links, value, options or only", CallAllow)
	case c.Kind == CallAllow && blank(c.Act):
		return wrong("an %s names in act exactly what is allowed", CallAllow)
	case c.Kind == CallAllow && blank(c.Target):
		return wrong("an %s names in target what the act is applied to", CallAllow)
	case c.Kind == CallAllow && blank(c.Refused):
		return wrong("an %s says in refused what happens without it", CallAllow)
	case c.Kind == CallAllow:
		return nil
	case c.Act != "" || c.Target != "" || c.Refused != "":
		return wrong("a %s has no act, target or refused", c.Kind)
	case severalLines(c.Only):
		return wrong("what only the operator has for it is one line")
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

func (c Call) Judges() bool { return c.Gate != "" || c.Work }

func (c Call) Answers() (answers []string) {
	switch {
	case c.Judges():
		return []string{ReplyYes, ReplyNo}
	case c.Kind == CallDo:
		return []string{ReplyDone, ReplyCannot, ReplyBack}
	case c.Kind == CallAllow:
		return []string{ReplyOnce, ReplyAlways, ReplyNo, ReplyBack}
	}
	for i := range c.Options {
		answers = append(answers, strconv.Itoa(i+1))
	}
	if c.Station != "" {
		return answers
	}
	return append(answers, ReplyNone, ReplyBack)
}

func (r Replied) Says() string {
	if n, err := strconv.Atoi(r.Answer); err == nil && n > 0 && n <= len(r.Call.Options) {
		return r.Answer + ": " + r.Call.Options[n-1].Title
	}
	means := map[string]string{ReplyOnce: "allowed for this one run", ReplyAlways: "allowed for this one run, and wanted as a rule", ReplyNo: "refused"}
	if said := means[r.Answer]; r.Call.Kind == CallAllow && said != "" {
		return r.Answer + ": " + said
	}
	return r.Answer
}

func (r *Replied) allows() bool {
	return r != nil && r.Call.Kind == CallAllow && (r.Answer == ReplyOnce || r.Answer == ReplyAlways)
}

func (r *Replied) Permission(item string) string {
	if !r.allows() {
		return ""
	}
	text := fmt.Sprintf("action %d\nallowed: %s\nto what: %s", r.ID, r.Call.Act, r.Call.Target)
	if command := strings.Trim(r.Call.Command, "\n"); command != "" {
		text += "\ncommand: " + command
	}
	return text + fmt.Sprintf("\nallowed by: %s, %s\nit covers this act on %s for this one run of step %s, and nothing else", r.By, r.At.UTC().Format(time.RFC3339), item, r.Step)
}

func (it *Item) usesPermission() {
	if !it.Replied.allows() {
		return
	}
	if it.Replied.used {
		it.Replied = nil
		return
	}
	now := *it.Replied
	now.used = true
	it.Replied = &now
}

func (it *Item) dropsPermission() {
	if it.Replied.allows() {
		it.Replied = nil
	}
}

func (c Call) sameAct(other Call) bool {
	words := func(text string) string { return strings.Join(strings.Fields(text), " ") }
	return strings.EqualFold(words(c.Act), words(other.Act)) && strings.EqualFold(words(c.Target), words(other.Target)) && words(c.Command) == words(other.Command)
}

func (v view) mayAsk(c Call) error {
	if err := cmp.Or(c.fault(), v.hasRoutes(c)); err != nil || c.Kind != CallAllow {
		return err
	}
	for _, g := range slices.Backward(v.it.Given) {
		if !g.undone && g.Call.Kind == CallAllow && g.Answer == ReplyNo && g.Call.sameAct(c) {
			return refuse("%s", strings.TrimSuffix(fmt.Sprintf("the same act was refused before: %s answered action %d with %s at %s: %s", g.By, g.ID, g.Answer, g.At.UTC().Format(time.RFC3339), g.Note), ": "))
		}
	}
	return nil
}

func (c OpenCall) Unmarked() bool { return c.First && c.Mark == "" && c.For == ForPerson }

func (c OpenCall) orchestrators() bool { return c.First && c.Mark == "" && !c.Own }

func (c OpenCall) awaits() string {
	switch {
	case c.Waits != 0:
		return fmt.Sprintf("waits for room, action %d: %s: %s", c.ID, c.Title, c.NoRoom())
	case c.For == ForReview:
		return fmt.Sprintf("waits until action %d is reviewed", c.ID)
	case c.For == ForOrchestrator, c.Unmarked():
		return fmt.Sprintf("waits for the orchestrator, action %d: %s", c.ID, c.Title)
	}
	return fmt.Sprintf("waits for the operator, action %d: %s", c.ID, c.Title)
}

func (c Call) NoRoom() string {
	if c.Kind == CallAllow {
		return NoRoom + ", of all kinds or of " + CallAllow + " alone"
	}
	return NoRoom
}

func StartsWork(e ledger.Event) bool {
	var a Action
	return e.Operation == OpStarted && json.Unmarshal([]byte(e.Evidence), &a) == nil && a.Works()
}

func EndsWork(e ledger.Event) bool {
	if e.Operation != OpAsked {
		return e.Operation == OpFinished
	}
	var r Result
	return json.Unmarshal([]byte(e.Evidence), &r) == nil && r.Attempt != 0
}

func (b *Book) Ask(id string, c Call, by Actor) (action uint64, err error) {
	err = b.on(id, by, RightChange, func(v view) (entry, error) {
		if !by.is(Orchestrator) {
			return entry{}, refuse("an action is added by a person of the factory or the orchestrator, and %s is neither", by.Name)
		}
		if open := v.it.Call; open != nil {
			return entry{}, refuse("%s has an open action already, %d: %s", id, open.ID, open.Title)
		}
		if r := v.it.Request; r != nil && r.Answered.toAction() {
			return entry{}, refuse("the answer to action %d asks to move %s to %s, and the gates of that move are judged first", r.Answered.ID, id, r.To)
		}
		if err := v.mayAsk(c); err != nil {
			return entry{}, err
		}
		c.By, c.Only = by.Name, strings.TrimSpace(c.Only)
		action = b.f.head.Sequence + 1
		first := b.f.applied.set(b.f.applied.Current).Actions.OrchestratorFirst()
		return entry{OpAsked, id, v.it.Step, Result{Visit: v.it.Visit, Revision: v.it.Revision.ID, First: first, Report: Report{Call: &c}}}, nil
	})
	return action, err
}

func (b *Book) Reply(action uint64, answer, note string, by Actor) error {
	return b.ReplyWith(action, answer, note, nil, by)
}

func (b *Book) ReplyWith(action uint64, answer, note string, with []ledger.Attachment, by Actor) error {
	if err := attachable(with); err != nil {
		return err
	}
	var it *Item
	var about *Trouble
	var question, station *OpenCall
	var first bool
	var err error
	may := func() (string, error) {
		if it, question, err = b.f.question(action); question != nil || err != nil {
			return b.f.applied.works(by, it)
		}
		if it, station = b.f.station(action); station != nil {
			return b.f.applied.role(by, RightAnswer)
		}
		about = nil
		if t, open := b.f.state.trouble(action); open && t.Asked() {
			about, first = &t, false
			return b.f.applied.role(by, RightAnswer)
		}
		it, first, err = b.asking(action)
		return b.f.applied.role(by, b.f.applied.toAnswer(by, first && (it == nil || it.Call.orchestrators())))
	}
	return b.judged(by, may, b.lifts(attaching(with, func() (entry, error) {
		if question != nil {
			return b.judges(it, question, answer, note, by)
		}
		if it != nil && err != nil {
			return entry{}, err
		}
		if station != nil {
			return b.decides(it, station, answer, note, by)
		}
		person, denied := b.f.mayAnswer("an action is answered", first, by)
		if denied != nil {
			return entry{}, denied
		}
		switch {
		case err != nil:
			return entry{}, err
		case about != nil && len(with) != 0:
			return entry{}, refuse("the answer to a question about a %s has no attachments", about.Kind)
		case about != nil:
			return about.answers(answer, note)
		}
		switch blank := strings.TrimSpace(note) == ""; {
		case !person && it.Call.Mark != "":
			return entry{}, it.Call.onlyOperator()
		case it.Call.For != ForPerson:
			return entry{}, it.notNow()
		case !person && it.Call.Own:
			return entry{}, refuse("the orchestrator asked for action %d itself, and can only pass it on or take it back", action)
		case !slices.Contains(it.Call.Answers(), answer):
			return entry{}, refuse("%q does not answer action %d: the answers are %s", answer, action, strings.Join(it.Call.Answers(), ", "))
		case answer == ReplyBack && blank:
			return entry{}, refuse("an action is sent back with a note that says what is asked")
		case !person && blank:
			return entry{}, refuse("the orchestrator answers with its reason, and the note holds it")
		}
		if to := it.Call.MoveOf(answer); to != "" {
			v, err := b.view(it.ID)
			if err != nil {
				return entry{}, err
			}
			return v.moves(answer, note, to, by)
		}
		return entry{OpReplied, it.ID, it.Step, reply{ID: action, Answer: answer, Note: note}}, nil
	})))
}

func (f *folder) mayAnswer(what string, first bool, by Actor) (person bool, err error) {
	_, named := f.applied.PersonOf(by.account(), by.Maker)
	person = named && by.Kind == ledger.KindPerson
	if !person && !(first && by.Kind == ledger.KindAgent && by.is(Orchestrator)) {
		return false, refuse("%s by the operator, who is a person of this factory, and %s is not one", what, by.Name)
	}
	return person, nil
}

func (b *Book) TakeBack(answer uint64, reason string, by Actor) (item string, err error) {
	var it *Item
	var g GivenAnswer
	may := func() (string, error) {
		it, g = nil, GivenAnswer{}
		for _, of := range b.f.state.Items {
			if i := of.given(answer); i >= 0 {
				it = b.f.item(of.ID)
				g = it.Given[i]
			}
		}
		return b.f.applied.role(by, b.f.applied.toAnswer(by, it != nil && g.call.orchestrators()))
	}
	err = b.judged(by, may, one(func() (entry, error) {
		person, err := b.f.mayAnswer("an answer is taken back", it != nil && g.call.First, by)
		switch {
		case err != nil:
			return entry{}, err
		case it == nil:
			return entry{}, refuse("there is no answer %d", answer)
		case !person && g.call.Mark != "":
			return entry{}, g.call.onlyOperator()
		case !person && g.call.Own:
			return entry{}, refuse("the orchestrator asked for action %d itself, and only a person takes back an answer to it", g.ID)
		case g.Over != "":
			return entry{}, refuse("answer %d cannot be taken back: %s at %s", answer, g.Over, g.OverAt.UTC().Format(time.RFC3339))
		}
		item = it.ID
		return entry{OpTakenBack, it.ID, it.Step, takenBack{g.ID, answer, reason}}, nil
	}))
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
	it.changesLast(func(g *GivenAnswer) { g.undone = true })
	it.resume(at)
	it.again(e.Sequence, at)
	it.Call, it.Replied, it.Refused, it.Work = g.call, g.replied, g.refused, g.work
	it.settlesAnswer(e.Actor+" took it back", at)
	it.changesLast(func(g *GivenAnswer) { g.BackBy = e.Actor })
	return nil
}

func (b *Book) asking(action uint64) (it *Item, first bool, err error) {
	for _, it := range b.f.state.Items {
		if it.Call != nil && it.Call.ID == action {
			return it, it.Call.First, nil
		}
	}
	if t, open := b.f.state.trouble(action); open {
		return nil, true, t.noAnswer()
	}
	none := refuse("there is no open action %d", action)
	if action == 0 || action > b.f.head.Sequence {
		return nil, false, none
	}
	events, err := b.following(action)
	if err != nil {
		return nil, false, err
	}
	if len(events) != 0 && events[0].Operation == OpTroubleRaised {
		why, err := over(events)
		return nil, true, cmp.Or(err, refuse("%v: %s", none, why))
	}
	var asked Result
	if len(events) == 0 || events[0].Operation != OpAsked {
		return nil, false, none
	}
	if err := with(events[0], func(v Result) { asked = v }); err != nil {
		return nil, false, err
	}
	given, err := answersIn(events)
	if err != nil {
		return nil, false, err
	}
	for _, g := range slices.Backward(given) {
		if g.ID == action {
			return nil, asked.First, refuse("%v: %s answered it first, with %s", none, g.By, Replied{Call: *asked.Call, Answer: g.Answer}.Says())
		}
	}
	return nil, asked.First, refuse("%v: it has ended", none)
}

func (b *Book) following(event uint64) ([]ledger.Event, error) {
	if s, ok := b.store.(interface {
		Following(event uint64) ([]ledger.Event, error)
	}); ok {
		return s.Following(event)
	}
	return b.store.Read(event - 1)
}

func (it *Item) notNow() error {
	return refuse("action %d is not for this now: %s %s", it.Call.ID, it.ID, it.Call.awaits())
}

func (c OpenCall) onlyOperator() error {
	return refuse("action %d is only for the operator: only a person of this factory answers it, who has %s", c.ID, c.Mark)
}

func (b *Book) Release(action uint64, reason string, by Actor) error {
	return b.rule(OpReleased, action, reason, by)
}

func (b *Book) Withdraw(action uint64, reason string, by Actor) error {
	return b.rule(OpWithdrawn, action, reason, by)
}

func (b *Book) rule(op string, action uint64, reason string, by Actor) error {
	return b.record(by, RightChange, func() (entry, error) {
		if !by.is(Orchestrator) {
			return entry{}, refuse("an action is passed or withdrawn by a person of the factory or the orchestrator, and %s is neither", by.Name)
		}
		it, question, err := b.f.question(action)
		switch {
		case err != nil:
			return entry{}, err
		case question != nil && op == OpReleased && it.Trial != nil:
			return entry{}, it.asksNobody()
		case question != nil:
			return it.passesOn(op, question, reason)
		}
		it, _, err = b.asking(action)
		switch blank := strings.TrimSpace(reason) == ""; {
		case err == nil && op == OpReleased && it.Trial != nil:
			return entry{}, it.asksNobody()
		case err == nil && it.Call.Unmarked() && it.Trial == nil:
			return it.settles(op, strings.TrimSpace(reason))
		case blank:
			return entry{}, refuse("an action is passed or withdrawn with a reason")
		case err != nil:
			return entry{}, err
		case op == OpWithdrawn && it.Call.Kind == CallAllow && it.Call.For != ForPerson:
		case op == OpWithdrawn && it.Trial != nil && it.Call.For != ForReview:
		case op == OpWithdrawn && it.Call.Mark != "" && by.Kind != ledger.KindPerson:
			return entry{}, it.Call.onlyOperator()
		case it.Call.For != ForOrchestrator:
			return entry{}, it.notNow()
		case op == OpReleased && it.Call.Waits != 0:
			return entry{}, refuse("action %d needs no pass, and opens in its turn: %s %s", action, it.ID, it.Call.awaits())
		}
		return entry{op, it.ID, it.Step, ruling{ID: action, Reason: reason}}, nil
	})
}

func (b *Book) Recall(action uint64, reason string, by Actor) error {
	return b.record(by, RightChange, func() (entry, error) {
		if !by.is(Orchestrator) {
			return entry{}, refuse("an action is taken back from the operator by a person of the factory or the orchestrator, and %s is neither", by.Name)
		}
		reason := strings.TrimSpace(reason)
		if t, open := b.f.state.trouble(action); open {
			return t.recalls(reason)
		}
		it, open, err := b.f.question(action)
		if open == nil && err == nil {
			it, open = b.f.station(action)
		}
		if open == nil && err == nil {
			if it, _, err = b.asking(action); err == nil {
				open = it.Call
			}
		}
		if err != nil {
			return entry{}, err
		}
		if err := open.recallable(reason); err != nil {
			return entry{}, err
		}
		if open.Judges() && !b.f.applied.set(it.Version).Gates[open.Gate].Orchestrator {
			return entry{}, refuse("action %d asks for %s, and the orchestrator only recommends an answer to it", action, verdictOf(open.Call, open.Step))
		}
		if err := open.passedByOrchestrator(action); err != nil {
			return entry{}, err
		}
		return entry{OpRecalled, it.ID, it.Step, open.recalled(action, it.ID, open.Title, reason, open.Own)}, nil
	})
}

func (c OpenCall) recallable(reason string) error {
	switch {
	case c.Kind == CallAllow:
		return refuse("action %d asks for a permission, and only a person gives one", c.ID)
	case reason == "":
		return refuse("an action is taken back from the operator with a reason")
	}
	return nil
}

func (c OpenCall) passedByOrchestrator(action uint64) error {
	switch {
	case c.Passed != nil && c.Passed.Person:
		return refuse("action %d was passed on by %s, who is a person, and stays with the operator", action, c.Passed.By)
	case c.Passed == nil && !c.Own:
		return refuse("action %d was neither asked nor passed on by the orchestrator", action)
	}
	return nil
}

func (c OpenCall) recalled(action uint64, item, title, reason string, ends bool) recalled {
	since := c.At
	if c.Passed != nil && c.Passed.At.After(since) {
		since = c.Passed.At
	}
	return recalled{ID: action, Kind: c.Kind, Title: title, Reason: reason, Ends: ends,
		matter: Matter{What: strconv.FormatUint(action, 10), Item: item, Title: title, Since: since, operators: true}}
}

func passedBy(e ledger.Event, at time.Time) *Passing {
	return &Passing{By: e.Actor, Person: e.ActorKind == ledger.KindPerson, At: at}
}

func (it *Item) recalled(at time.Time, v recalled) error {
	if it.recallsQuestion(v.ID) {
		return nil
	}
	if it.Call == nil || it.Call.ID != v.ID {
		return fmt.Errorf("%s has no open action %d", it.ID, v.ID)
	}
	if !v.Ends {
		to := ForOrchestrator
		if it.Call.First {
			to = ForPerson
		}
		open := it.hands(to, at)
		open.Mark, open.Passed = "", nil
		return nil
	}
	review, before := key(ReviewGate, 0), it.Call.Before
	it.resume(at)
	it.Call, it.Open = nil, map[string]Attempt{}
	delete(it.Spoiled, review)
	delete(it.Spent, review)
	it.goesBack(before, at)
	return nil
}

func (it *Item) clocks(at time.Time) *Clocks {
	if it.Paused != nil {
		at = it.pausedSince()
	}
	return &Clocks{At: at, Entered: it.Entered, Began: it.Began, Since: it.Since, Rested: it.Rested, Idle: it.Idle}
}

func (it *Item) pausedSince() time.Time {
	if it.Entered.After(it.Paused.At) {
		return it.Entered
	}
	return it.Paused.At
}

func (it *Item) goesBack(to *Clocks, at time.Time) {
	until := at
	if it.Paused != nil {
		until = it.Paused.At
	}
	asked := max(0, until.Sub(to.At))
	it.Entered, it.Rested, it.Idle, it.Began = to.Entered, to.Rested+asked, to.Idle, to.Began
	if !to.Began.IsZero() {
		it.Began = to.Began.Add(asked)
	}
	if since := to.Since.Add(asked); since.After(it.Since) {
		it.Since = since
	}
	it.yieldsFrom(at)
}

func (it *Item) asksNobody() error {
	return refuse("%s is a trial, and nothing of it is asked of the operator", it.ID)
}

func (it *Item) settles(op, only string) (entry, error) {
	switch {
	case op == OpWithdrawn:
		return entry{}, refuse("action %d is not withdrawn: it is answered or passed on", it.Call.ID)
	case only == "":
		return entry{}, refuse("action %d is passed on with what only the operator has: say in one line what only the operator has for it", it.Call.ID)
	case severalLines(only):
		return entry{}, refuse("what only the operator has for action %d is one line", it.Call.ID)
	}
	return entry{op, it.ID, it.Step, ruling{ID: it.Call.ID, Kind: it.Call.Kind, Only: only}}, nil
}

func Dealt(events []ledger.Event, n int) ([]Replied, error) {
	dealt, err := answersIn(events)
	if err != nil {
		return nil, err
	}
	slices.Reverse(dealt)
	return dealt[:min(n, len(dealt))], nil
}

func answersIn(events []ledger.Event) (given []Replied, err error) {
	var said []uint64
	asked, wishes := map[uint64]Call{}, map[string]uint64{}
	drops := func(answer uint64) {
		if i := slices.Index(said, answer); i >= 0 {
			said, given = slices.Delete(said, i, i+1), slices.Delete(given, i, i+1)
		}
	}
	for _, e := range events {
		answered := func(c Call, v reply) {
			said = append(said, e.Sequence)
			given = append(given, Replied{Call: c, ID: v.ID, Step: e.Station, Answer: v.Answer, Note: v.Note, By: e.Actor, Orchestrator: e.ActorKind == ledger.KindAgent})
		}
		switch e.Operation {
		case OpAsked:
			err = with(e, func(v Result) { asked[e.Sequence] = *v.Call })
		case OpReplied:
			err = with(e, func(v reply) { answered(asked[v.ID], v) })
		case OpTakenBack:
			err = with(e, func(v takenBack) { drops(v.Reply) })
		case OpMoved, OpRequested:
			err = with(e, func(v Action) {
				delete(wishes, e.Subject)
				if a := v.Answered; a.toAction() {
					answered(a.Question, reply{ID: a.ID, Answer: a.Answer, Note: a.Note})
					if e.Operation == OpRequested {
						wishes[e.Subject] = e.Sequence
					}
				}
			})
		case OpDeclined:
			drops(wishes[e.Subject])
		case OpReworded:
			err = with(e, func(v Created) {
				if v.Withdrawn {
					drops(wishes[e.Subject])
				}
			})
		}
		if err != nil {
			return nil, err
		}
	}
	return given, nil
}

func (open Attempt) calls(r Result) (*Call, error) {
	if r.Gate != "" || open.Kind != KindAgent && open.Kind != KindCommand {
		return nil, refuse("only the agent or the script of a step ends its work with an action")
	}
	c := *r.Call
	c.By, c.Only = cmp.Or(open.Agent, open.Command), strings.TrimSpace(c.Only)
	return &c, nil
}

func (f *folder) asked(it *Item, e ledger.Event, at time.Time, v Result) {
	it.settlesAnswer(fmt.Sprintf("action %d was asked", e.Sequence), at)
	if v.Attempt != 0 {
		f.finished(it, e, at, v)
		it.Work = nil
	} else {
		it.tally(at, f.applied.set(it.Version).Workflows[it.Workflow].asks(it))
		f.leave(it, at)
		it.resume(at)
		it.Open = map[string]Attempt{}
	}
	var before *Clocks
	if v.Attempt == 0 {
		before = it.clocks(at)
	}
	it.Call = &OpenCall{Call: *v.Call, ID: e.Sequence, At: at, Before: before, Step: it.Step, For: ForReview, Added: v.Attempt == 0, Said: v.Reason, Revision: v.Revision,
		First: v.First, Own: v.Attempt == 0 && e.ActorKind == ledger.KindAgent}
	if v.Call.Kind == CallAllow {
		it.Call.Mark = thePermission
	}
	if f.applied.set(it.Version).Actions.Of(v.Call.Kind) == nil {
		it.goesOn(e.Sequence, at)
	}
}

func (it *Item) hands(to string, at time.Time) *OpenCall {
	it.Call = it.Call.handed(to, at)
	return it.Call
}

func (c OpenCall) handed(to string, at time.Time) *OpenCall {
	c.For, c.At, c.Waits = to, at, 0
	return &c
}

func (it *Item) lineUp(seq uint64, at time.Time) *OpenCall {
	open := it.hands(ForOrchestrator, at)
	if it.Trial == nil {
		open.Waits = seq
	}
	return open
}

func (it *Item) goesOn(seq uint64, at time.Time) {
	switch {
	case it.Call.First && it.Call.Kind != CallAllow:
		it.hands(ForPerson, at)
	case it.Call.First && !it.Call.Added:
		it.hands(ForOrchestrator, at)
	default:
		it.lineUp(seq, at)
	}
}

func (f *folder) opens(at time.Time) {
	f.asking()
	for {
		open, allows := 0, 0
		for _, it := range f.called {
			if it.Trial == nil && it.Call.For == ForPerson && !it.Call.Unmarked() {
				open++
				if it.Call.Kind == CallAllow {
					allows++
				}
			}
		}
		for _, t := range f.state.Troubles {
			if t.Asked() {
				open++
			}
		}
		var next *OpenCall
		var hands func()
		waits := func(c *OpenCall, then func()) {
			if c != nil && c.Waits != 0 && (next == nil || c.Waits < next.Waits) && f.applied.set(f.applied.Current).Actions.room(c.Kind, open, allows) {
				next, hands = c, then
			}
		}
		for _, it := range f.called {
			waits(it.Call, func() { it.hands(ForPerson, at) })
		}
		for i, t := range f.state.Troubles {
			waits(t.Call, func() {
				f.state.Troubles = slices.Clone(f.state.Troubles)
				f.state.Troubles[i].Call = t.Call.handed(ForPerson, at)
			})
		}
		if next == nil {
			return
		}
		hands()
	}
}

func (f *folder) reviewed(it *Item, e ledger.Event, at time.Time, v Result) {
	it.resume(at)
	if v.Verdict == Passed {
		it.goesOn(e.Sequence, at)
		return
	}
	if f.sendsBack(it, v) {
		it.Refusals++
		it.refused(e, at, v.Reason)
		return
	}
	if v.Verdict == Failed && !it.Call.Added {
		it.Refusals++
	}
	to := ForOrchestrator
	if it.Call.First && it.Call.Kind != CallAllow {
		to = ForPerson
	}
	it.hands(to, at).Review = Outcome{Verdict: v.Verdict, Reason: v.Reason}
}

func (f *folder) sendsBack(it *Item, v Result) bool {
	return v.Verdict == Failed && !it.Call.Added && it.Refusals+1 < f.applied.set(it.Version).Actions.Of(it.Call.Kind).Refusals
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
	it.gives(e, at, v)
	it.again(e.Sequence, at)
}

func (it *Item) gives(e ledger.Event, at time.Time, v reply) {
	said := Replied{Call: it.Call.Call, ID: v.ID, Step: it.Step, Answer: v.Answer, Note: v.Note, By: e.Actor, At: at, Orchestrator: e.ActorKind == ledger.KindAgent}
	it.Given = append(slices.Clone(it.Given), GivenAnswer{Event: e.Sequence, Replied: said, call: it.Call, replied: it.Replied, refused: it.Refused, work: it.Work})
	it.Replied = &said
	it.Refused = nil
}

func (r *Replied) at(step string) *Replied {
	if r.allows() && r.Step != step {
		return nil
	}
	along := *r
	along.Step = step
	return &along
}

func (it *Item) takesAlong(was Step, v Action) {
	it.dropsPermission()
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
