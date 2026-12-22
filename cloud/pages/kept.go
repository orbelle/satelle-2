package pages

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type kept struct {
	mu      sync.Mutex
	id      string
	head    uint64
	told    uint64
	at      time.Time
	fresh   []ledger.Event
	book    *engine.Book
	applied engine.Applied
	state   engine.State
	log     map[string][]ledger.Event
	judges  map[string]map[string]judge
	trails  map[string][]*box
	status  status
	now     map[string][]line
	sent    map[[32]byte]string
	idle    *time.Timer
	used    uint64
	users   int
	size    int64
}

type judge struct {
	asked said
	Who   string
	At    time.Time
}

type said struct {
	Kind                                                                             engine.Kind
	Gate, Command, Agent, Family, To, Verdict, Reason, Rule, Worker, Cause, Workflow string
	Part                                                                             int
}

type box struct {
	Step    string
	Back    int
	Aside   int
	Skipped bool
	gates   []engine.Standing
}

func newKept(id string) *kept {
	k := &kept{id: id, log: map[string][]ledger.Event{}, judges: map[string]map[string]judge{}, trails: map[string][]*box{}}
	k.book, _ = engine.Open(k, "", time.Now)
	return k
}

func weight(e ledger.Event) int64 { return 1024 + int64(len(e.Evidence))*5/4 }

func (k *kept) Read(after uint64) ([]ledger.Event, error) {
	i := slices.IndexFunc(k.fresh, func(e ledger.Event) bool { return e.Sequence > after })
	if i < 0 {
		return nil, nil
	}
	return k.fresh[i:], nil
}

func (k *kept) Append([]ledger.Event) error {
	return errors.New("the pages do not write to a ledger")
}

func (k *kept) refresh(ctx context.Context, source Source, grow func(int64)) error {
	k.fresh = nil
	err := source.Events(ctx, k.id, k.head, func(e ledger.Event) error {
		if k.fresh = append(k.fresh, e); len(k.fresh) < batch {
			return nil
		}
		return k.follow(grow)
	})
	if err := cmp.Or(err, k.follow(grow)); err != nil {
		return err
	}
	at := time.Now().Truncate(time.Minute)
	if k.head == k.told && at.Equal(k.at) {
		return nil
	}
	due, err := k.book.Due()
	if err != nil {
		return err
	}
	k.at, k.told = at, k.head
	k.status = k.summary(due)
	k.now = map[string][]line{}
	for _, l := range slices.Concat(k.status.Runs, k.status.Person, k.status.Waits) {
		if l.Item != "" {
			k.now[l.Item] = append(k.now[l.Item], l)
		}
	}
	k.sent = map[[32]byte]string{}
	return nil
}

func (k *kept) follow(grow func(int64)) error {
	batch := k.fresh
	size := int64(0)
	defer func() {
		if k.fresh = nil; size != 0 {
			grow(size)
		}
	}()
	for i, e := range batch {
		k.fresh = batch[i : i+1]
		if err := k.take(e); err != nil {
			return err
		}
		k.head = e.Sequence
		size += weight(e)
		if k.state.Items[e.Subject] != nil {
			k.log[e.Subject] = append(k.log[e.Subject], e)
			k.judged(e)
		}
	}
	return nil
}

func (k *kept) take(e ledger.Event) error {
	var was engine.Item
	if it := k.state.Items[e.Subject]; it != nil {
		was = *it
		if e.Operation == engine.OpMoved || e.Operation == engine.OpAdopted {
			k.box(it.ID, it.Step).gates = k.book.Standing(it.ID)
		}
	}
	if err := k.book.Follow(); err != nil {
		return err
	}
	k.book.View(func(applied engine.Applied, state engine.State) { k.applied, k.state = applied, state })
	if it := k.state.Items[e.Subject]; it != nil {
		k.trace(e, was, it)
	}
	return nil
}

func (k *kept) box(id, step string) *box {
	i := slices.IndexFunc(k.trails[id], func(b *box) bool { return b.Step == step })
	if i < 0 {
		i = len(k.trails[id])
		k.trails[id] = append(k.trails[id], &box{Step: step})
	}
	return k.trails[id][i]
}

func (k *kept) trace(e ledger.Event, was engine.Item, it *engine.Item) {
	switch e.Operation {
	case engine.OpCreated:
	case engine.OpReworded:
		if read(e).Workflow == "" {
			return
		}
		delete(k.trails, it.ID)
	case engine.OpStayed:
		if read(e).Cause == engine.CauseFail && !was.Counted {
			k.box(it.ID, it.Step).Back++
		}
		return
	case engine.OpMoved:
		left, cause := k.box(it.ID, was.Step), read(e).Cause
		if cause == engine.CauseFail || cause == engine.CauseHold {
			left.Back++
		}
		left.Skipped = cause == engine.CauseSkip
		if k.workflow(it).Steps[it.Step].Park && !k.workflow(&was).Steps[was.Step].Park {
			left.Aside++
		}
	case engine.OpAdopted:
	default:
		return
	}
	k.box(it.ID, it.Step).gates = nil
}

func read(e ledger.Event) said {
	var s said
	json.Unmarshal([]byte(e.Evidence), &s)
	return s
}

func moment(e ledger.Event) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, e.At)
	return at
}

func (k *kept) judged(e ledger.Event) {
	if !slices.Contains([]string{engine.OpStarted, engine.OpFinished, engine.OpSkipped}, e.Operation) {
		return
	}
	s := read(e)
	if s.Gate == "" {
		return
	}
	if k.judges[e.Subject] == nil {
		k.judges[e.Subject] = map[string]judge{}
	}
	key := fmt.Sprintf("%s#%d", s.Gate, s.Part)
	j := k.judges[e.Subject][key]
	switch e.Operation {
	case engine.OpStarted:
		j.asked = s
	case engine.OpSkipped:
		j.Who, j.At = e.Actor, moment(e)
	case engine.OpFinished:
		j.Who, j.At = e.Actor, moment(e)
		if j.asked.Kind != engine.KindPerson {
			j.Who = cmp.Or(j.asked.Agent, j.asked.Command, e.Actor)
		}
		if s.Family != "" {
			j.Who += " (" + s.Family + ")"
		}
	}
	k.judges[e.Subject][key] = j
}

func (k *kept) workflow(it *engine.Item) engine.Workflow {
	return k.applied.Sets[it.Version].Workflows[it.Workflow]
}

type status struct {
	Applied string
	Runs    []line
	Waits   []line
	Person  []line
	Queues  []line
	Load    []load
	Intake  *engine.Intake
}

type line struct {
	Item    string
	Title   string
	Queue   string
	Step    string
	What    string
	Why     string
	Since   time.Time
	Worker  string
	Due     bool
	Carries []engine.Carried
	Do      []choice
}

type choice struct {
	Command string
	By      string
	When    string
}

type load struct {
	Group string
	Items int
	Full  int
	State string
	Tone  string
}

func (k *kept) summary(due []engine.Action) status {
	s := status{Intake: k.applied.Intake(k.state, time.Now())}
	shown := map[string]bool{}
	for _, id := range k.state.Order {
		it := k.state.Items[id]
		for _, key := range slices.Sorted(maps.Keys(it.Open)) {
			shown[id] = s.open(it, it.Open[key]) || shown[id]
		}
	}
	for _, a := range due {
		if a.Item == "" {
			l := line{Queue: a.Queue, What: a.Reason, Carries: a.Carries}
			s.Queues = append(s.Queues, l)
			if a.Kind == engine.KindOffer {
				l.Do = []choice{{Command: "satelle start " + a.Queue, By: a.Person}}
				s.Person = append(s.Person, l)
			}
			continue
		}
		it := k.state.Items[a.Item]
		l := line{Item: a.Item, Title: it.Title, Step: a.Step, What: a.Reason, Due: a.Kind != engine.KindWait}
		flow := k.workflow(it)
		switch {
		case a.Kind == engine.KindCheck:
		case a.Kind == engine.KindWait && (flow.Steps[it.Step].Park || it.Stay != ""):
			l.Do = moves(flow, it)
			s.Person = append(s.Person, l)
			shown[a.Item] = true
		case a.Kind != engine.KindWait || a.Attempt == 0 && !shown[a.Item]:
			s.Waits = append(s.Waits, l)
		}
	}
	if set := k.applied.Sets[k.applied.Current]; set != nil {
		s.Applied = cmp.Or(set.Source, k.applied.Current)
		for _, g := range set.Groups {
			s.Load = append(s.Load, k.load(g))
		}
	}
	return s
}

func (s *status) open(it *engine.Item, open engine.Attempt) (shown bool) {
	l := line{Item: it.ID, Title: it.Title, Step: it.Step, What: "the work of the step", Since: open.Started, Worker: open.Worker}
	if open.Gate != "" {
		l.What = "gate " + open.Gate
	}
	switch {
	case open.Kind == engine.KindPerson:
		l.What += " asks " + open.Person
		l.Why = open.Reason
		if r := it.Request; r != nil {
			l.Why = fmt.Sprintf("%s asks for the move to %s: %s", r.By, r.To, r.Reason)
		}
		for _, word := range []string{"yes", "no"} {
			l.Do = append(l.Do, choice{Command: fmt.Sprintf("satelle answer %s %s %s REASON", it.ID, cmp.Or(open.Gate, it.Step), word), By: open.Person})
		}
		s.Person = append(s.Person, l)
	case open.Worker == "":
		l.What += " waits for an answer from outside"
		s.Waits = append(s.Waits, l)
		return false
	default:
		s.Runs = append(s.Runs, l)
	}
	return true
}

func moves(flow engine.Workflow, it *engine.Item) []choice {
	var out []choice
	for _, r := range flow.Routes {
		if !slices.Contains(r.From, it.Step) && (flow.Steps[it.Step].Park || !slices.Contains(r.From, engine.Any)) {
			continue
		}
		to := r.To
		if to == engine.Prior {
			to = it.Prior
		}
		var when []string
		if r.When.Category != "" {
			when = append(when, "category = "+r.When.Category)
		}
		if r.When.Tag != "" {
			when = append(when, "tag = "+r.When.Tag)
		}
		if r.When.Repository != "" {
			when = append(when, "repository = "+r.When.Repository)
		}
		if len(r.When.Paths) != 0 {
			when = append(when, "paths = "+strings.Join(r.When.Paths, ", "))
		}
		if to != "" {
			out = append(out, choice{fmt.Sprintf("satelle move %s %s REASON", it.ID, to), strings.Join(r.By, " or "), strings.Join(when, " and ")})
		}
	}
	return out
}

func (k *kept) load(g engine.Group) load {
	l := load{Group: g.Name, State: "normal", Tone: "running"}
	for _, it := range k.state.Items {
		if !it.Ended && slices.Contains(g.Steps, it.Step) {
			l.Items++
		}
	}
	if g.Busy != 0 && l.Items >= g.Busy {
		l.State, l.Tone = "busy", "waiting"
	}
	if g.Over != 0 && l.Items >= g.Over {
		l.State, l.Tone = "over", "held"
	}
	l.Full = cmp.Or(g.Over, g.Busy)
	return l
}
