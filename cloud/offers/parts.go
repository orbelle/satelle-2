package offers

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const AtLimit = "at its limit"

type Agent struct {
	Name     string    `json:"name"`
	Program  string    `json:"program"`
	Model    string    `json:"model"`
	Effort   string    `json:"effort,omitempty"`
	Change   string    `json:"change,omitempty"`
	Fallback string    `json:"fallback,omitempty"`
	State    string    `json:"state"`
	Reason   string    `json:"reason,omitempty"`
	Until    time.Time `json:"until,omitzero"`
	Checked  time.Time `json:"checked,omitzero"`
}

type Head struct {
	Sequence uint64 `json:"sequence"`
	Hash     string `json:"hash"`
}

type Load struct {
	At       time.Time `json:"at"`
	Measures []Measure `json:"measures"`
	Number   int       `json:"number"`
	Most     int       `json:"most"`
	Why      string    `json:"why"`
	By       string    `json:"by,omitempty"`
	Dynamic  bool      `json:"dynamic,omitempty"`
	Fewer    *Fewer    `json:"fewer,omitempty"`
	Short    *Shortage `json:"short,omitempty"`

	Held []Shortage `json:"held,omitempty"`

	Quota *Quota    `json:"quota,omitempty"`
	Uses  *Division `json:"uses,omitempty"`
}

type Quota struct {
	Processors float64  `json:"processors,omitempty"`
	Share      *float64 `json:"share,omitempty"`
	Fault      string   `json:"fault,omitempty"`
}

type Use struct {
	Memory     *int64   `json:"memory,omitempty"`
	Processors *float64 `json:"processors,omitempty"`
}

func (u Use) String() string {
	memory, processors := "memory not known", "processors not known"
	if u.Memory != nil {
		memory = fmt.Sprintf("%d MB of memory", *u.Memory>>20)
		if *u.Memory >= 1<<30 {
			memory = fmt.Sprintf("%.1f GB of memory", float64(*u.Memory)/(1<<30))
		}
	}
	if u.Processors != nil {
		processors = fmt.Sprintf("%.1f processors", *u.Processors)
	}
	return memory + " and " + processors
}

type Division struct {
	Here   Use `json:"here"`
	Others Use `json:"others"`
}

func (d Division) String() string {
	return fmt.Sprintf("this factory uses %s, and the others together %s", d.Here, d.Others)
}

type Fewer struct {
	Most  int       `json:"most"`
	Until time.Time `json:"until"`
	For   []Overran `json:"for"`
	Was   int       `json:"was,omitempty"`
}

type Overran struct {
	Factory string `json:"factory,omitempty"`
	Item    string `json:"item,omitempty"`
	Of      string `json:"of,omitempty"`
	Limit   string `json:"limit"`
}

func (o Overran) String() string {
	if o.Item == "" {
		return fmt.Sprintf("an item of another factory ran out of a limit of %s", o.Limit)
	}
	return fmt.Sprintf("%s ran out of the limit of %s of %s", o.Item, o.Limit, o.Of)
}

func (f *Fewer) String() string {
	var said []string
	for _, o := range f.For {
		said = append(said, o.String())
	}
	return fmt.Sprintf("it takes at most %d until %s, because %s while other work ran here", f.Most, f.Until.Local().Format(time.RFC3339), strings.Join(said, " and "))
}

func (f *Fewer) At(now time.Time) *Fewer {
	if f == nil || !now.Before(f.Until) {
		return nil
	}
	return f
}

func (f *Fewer) With(o *Fewer, now time.Time) *Fewer {
	if f, o = f.At(now), o.At(now); f == nil || o == nil {
		return cmp.Or(f, o)
	}
	both := Fewer{min(f.Most, o.Most), f.Until, slices.Clone(f.For), max(f.Was, o.Was)}
	if o.Until.After(f.Until) {
		both.Until = o.Until
	}
	for _, one := range o.For {
		if !slices.Contains(both.For, one) {
			both.For = append(both.For, one)
		}
	}
	return &both
}

func (f *Fewer) Same(o *Fewer) bool {
	if f == nil || o == nil {
		return f == o
	}
	return f.Most == o.Most && f.Until.Equal(o.Until) && f.Was == o.Was && slices.Equal(f.For, o.For)
}

type Shortage struct {
	Measure string    `json:"measure"`
	Why     string    `json:"why"`
	Since   time.Time `json:"since"`
}

func (s Shortage) String() string { return "short of memory: " + s.Why }

const (
	MeasureSwap = "swap"
	MeasureDisk = "memory disk"
	MeasureLoad = "load"
)

func (s Shortage) OfRoom() bool { return s.Measure != MeasureLoad }

func (l Load) HeldBy() string {
	var whys []string
	for _, s := range l.Held {
		whys = append(whys, s.Why)
	}
	return strings.Join(whys, "; ")
}

func (l Load) OutOfRoom() (held []Shortage) {
	for _, s := range l.Held {
		if s.OfRoom() {
			held = append(held, s)
		}
	}
	return held
}

type Measure struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
	Fault string  `json:"fault,omitempty"`
	Of    string  `json:"of,omitempty"`
}

func (m Measure) Called() string {
	if m.Name == MeasureDisk && m.Of != "" {
		return m.Name + " " + m.Of
	}
	return m.Name
}

func (m Measure) Amount() string {
	if m.Name == MeasureLoad {
		return fmt.Sprintf("%v for each of %s processors", m.Value, m.Of)
	}
	return fmt.Sprintf("%v%%", m.Value)
}

func (l Load) AndFewer(why string) string {
	if l.Fewer == nil || !l.Dynamic {
		return why
	}
	return why + "; " + l.Fewer.String()
}

func (l Load) HeldByQuota() string {
	switch {
	case l.Quota == nil:
		return ""
	case l.Quota.Fault != "":
		return "whether its processor quota holds it back is not known: " + l.Quota.Fault
	}
	share := "a share of the periods that is not known,"
	if l.Quota.Share != nil {
		share = fmt.Sprintf("%v%% of the periods", *l.Quota.Share)
	}
	return fmt.Sprintf("its processor quota held it back in %s since the measurement before (processors: %v)", share, l.Quota.Processors)
}

func (l Load) Takes() string {
	if l.Short != nil {
		return "takes no new work, " + l.AndFewer(l.Short.String())
	}
	if len(l.Held) != 0 {
		return "takes no further item, held back: " + l.AndFewer(l.HeldBy())
	}
	if l.Dynamic && l.Number == l.Most {
		items := "items"
		if l.Number == 1 {
			items = "item"
		}
		return fmt.Sprintf("takes %d %s at once, dynamic: %s", l.Number, items, l.Why)
	}
	return fmt.Sprintf("takes %d of %d items at once: %s", l.Number, l.Most, l.Why)
}

func (l Load) Measured() string {
	if len(l.Measures) == 0 {
		return "not measured yet"
	}
	var said []string
	for _, m := range l.Measures {
		if m.Fault != "" {
			said = append(said, m.Name+" cannot be read")
		} else {
			said = append(said, m.Called()+" "+m.Amount())
		}
	}
	return strings.Join(said, ", ")
}

type Room struct {
	Items int       `json:"items"`
	Since time.Time `json:"since"`
	Full  []int64   `json:"full"`
}

type Turn struct {
	Host    int64     `json:"host"`
	Release string    `json:"release"`
	Since   time.Time `json:"since"`
}

type Program struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Build   string `json:"build"`
	Unread  string `json:"unread,omitempty"`
	Stays   string `json:"stays,omitempty"`
	Waits   bool   `json:"waits,omitempty"`
}

func (p Program) String() string {
	line := "satelle " + p.Version
	if p.Commit != "" {
		line += " commit " + p.Commit
	}
	if p.Build != "" {
		line += " " + p.Build
	}
	return line
}

func (p Program) Same(o Program) bool {
	return p.Version == o.Version && (p.Build == "" || o.Build == "" || p.Commit == o.Commit && p.Build == o.Build)
}

const (
	CheckRuns   = "running"
	CheckPassed = "passed"
	CheckFailed = "failed"
	CheckAgain  = "checked again"
)

type Part struct {
	Name   string    `json:"name"`
	Passed bool      `json:"passed"`
	Narrow bool      `json:"narrow,omitempty"`
	Due    bool      `json:"due,omitempty"`
	Why    string    `json:"why,omitempty"`
	At     time.Time `json:"at,omitzero"`
}

type Check struct {
	State    string    `json:"state"`
	At       time.Time `json:"at,omitzero"`
	Parts    []Part    `json:"parts,omitempty"`
	Answered []string  `json:"answered,omitempty"`
}

func (c Check) Lacks() (parts []Part) {
	for _, p := range c.Parts {
		if !p.Passed && !p.Narrow && p.Why != "" {
			parts = append(parts, p)
		}
	}
	return parts
}

func (c Check) Says() string {
	var said []string
	switch c.State {
	case CheckPassed:
		return ""
	case CheckRuns:
		return "its machine check has not ended"
	case CheckAgain:
		for _, p := range c.Parts {
			if p.Due && !p.Narrow {
				said = append(said, p.Name)
			}
		}
		return strings.TrimSuffix("its machine check waits for what is checked again: "+strings.Join(said, ", "), ": ")
	}
	for _, p := range c.Lacks() {
		said = append(said, p.Name+": "+p.Why)
	}
	return "its machine check has not passed: " + strings.Join(said, "; ")
}

type Unheard struct {
	Machine int64
	Since   time.Time
	Until   time.Time
}

type PoolRole struct {
	Role    string
	Waiting int
	There   int
	Coming  int
	Wanted  int
	Fewest  int
	Most    int
}

type PoolFailure struct {
	Call string
	Why  string
	Next time.Time
}

type PoolDue struct {
	Machine string
	Reason  string
}

type PoolTurn struct {
	PoolDue
	Since  time.Time
	Holds  string `json:",omitempty"`
	Called bool   `json:",omitempty"`
	New    string `json:",omitempty"`
}

type PoolStatus struct {
	At      time.Time    `json:",omitzero"`
	Roles   []PoolRole   `json:",omitempty"`
	Used    string       `json:",omitempty"`
	Lost    []string     `json:",omitempty"`
	Call    string       `json:",omitempty"`
	Since   *time.Time   `json:",omitempty"`
	Why     string       `json:",omitempty"`
	Failure *PoolFailure `json:",omitempty"`

	Replaces *PoolTurn `json:",omitempty"`
	Due      []PoolDue `json:",omitempty"`
}

type Outcome struct {
	Item   string
	Step   string
	Gate   string `json:",omitempty"`
	Event  string
	Act    string         `json:",omitempty"`
	Asks   bool           `json:",omitempty"`
	For    uint64         `json:",omitempty"`
	Start  *engine.Action `json:",omitempty"`
	Result *engine.Result `json:",omitempty"`
	Why    string         `json:",omitempty"`
	Left   bool           `json:",omitempty"`
}

func (o Outcome) What() string {
	switch {
	case o.Act != "":
		return o.Act
	case o.Gate != "":
		return "the result of " + engine.WorkOf(o.Gate)
	}
	return "the result of the step"
}

type Aside struct {
	File    string
	Results []Outcome
}

type Doing struct {
	Event uint64 `json:"event"`
	What  string `json:"what,omitempty"`
	Ago   int64  `json:"ago"`
	Heard int64  `json:"heard"`
}

type Unbrought struct {
	Event   uint64
	Machine int64 `json:",omitempty"`
	Item    string
	Step    string
	Commit  string
	For     string
	Until   time.Time
}

type Cut struct {
	Item   string `json:"item"`
	Event  uint64 `json:"event"`
	Reason string `json:"reason"`
}

func (c Cut) Of(a engine.Action) bool { return a.Prime && a.Item == c.Item && a.Event() == c.Event }

type ScriptAt struct {
	Event uint64 `json:"event"`
	Ended bool   `json:"ended,omitempty"`
}

type Ask struct {
	ID   string    `json:"id"`
	Host int64     `json:"host"`
	At   time.Time `json:"at"`
}

type Lately struct {
	Agent
	Named    bool `json:"named,omitempty"`
	Head     Head `json:"head,omitzero"`
	Answered bool `json:"answered,omitempty"`

	Ran *RanCommand `json:"ran,omitempty"`
}

func (n Lately) Ended(p engine.Probe, holds func(Head) bool) bool {
	return n.State == AtLimit && p.Ended != 0 && (n.Head.Sequence < p.Ended || !holds(n.Head))
}

type RanCommand struct {
	At  time.Time `json:"at"`
	Why string    `json:"why,omitempty"`
}

type RefusedAct struct {
	ID       string `json:",omitempty"`
	By       string
	Kind     string `json:",omitempty"`
	Act      string
	Item     string `json:",omitempty"`
	Reason   string
	SignedIn string `json:",omitempty"`
}

type GivenNote struct {
	ID      string
	Item    string
	Message uint64
	Session string
	At      time.Time
}

type KeptActor struct {
	engine.Actor
	SignedIn string `json:",omitempty"`
}

type KeptOpening struct {
	engine.NewException
	For KeptActor
}

type KeptEnd struct {
	engine.ExceptionEnded
	For KeptActor
}

type KeptException struct {
	ID    string
	Begun *KeptOpening      `json:",omitempty"`
	Ran   []engine.OwnedRun `json:",omitempty"`
	Ended *KeptEnd          `json:",omitempty"`
}

func (k KeptException) Empty() bool { return k.Begun == nil && len(k.Ran) == 0 && k.Ended == nil }

func (k KeptException) Without(all []engine.Exception, refused func(mark string) bool) KeptException {
	x := cmp.Or(engine.ExceptionIn(all, k.ID), &engine.Exception{})
	if x.ID != "" || refused(k.ID) {
		k.Begun = nil
	}
	k.Ran = slices.DeleteFunc(slices.Clone(k.Ran), func(r engine.OwnedRun) bool { return x.Has(r.Mark) || refused(r.Mark) })
	if k.Ended != nil && (x.Ended != nil && x.Ended.Mark == k.Ended.Mark || refused(k.Ended.Mark)) {
		k.Ended = nil
	}
	return k
}

type PoolAsk struct {
	ID     string `json:"id"`
	Act    string `json:"act"`
	Object string `json:"object,omitempty"`
	Host   int64  `json:"host"`
}

func (a PoolAsk) String() string { return strings.TrimSpace(a.Act + " " + a.Object) }

type PoolSaid struct {
	ID      string         `json:"id"`
	Verdict engine.Verdict `json:"verdict"`
	Text    string         `json:"text"`
}

type Pool struct {
	Led   string      `json:"led,omitempty"`
	Asks  *PoolAsk    `json:"asks,omitempty"`
	Runs  string      `json:"runs,omitempty"`
	Said  *PoolSaid   `json:"said,omitempty"`
	Shows *PoolStatus `json:"shows,omitempty"`
}

type Still struct {
	Term  uint64    `json:"term"`
	Since time.Time `json:"since,omitzero"`
	Led   []string  `json:"led,omitempty"`
}

type Others struct {
	Places int  `json:"places,omitempty"`
	Runs   bool `json:"runs,omitempty"`
}
