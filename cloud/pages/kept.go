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
	status  status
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
	Kind                                                            engine.Kind
	Gate, Command, Agent, Family, To, Verdict, Reason, Rule, Worker string
	Part                                                            int
}

func newKept(id string) *kept {
	k := &kept{id: id, log: map[string][]ledger.Event{}, judges: map[string]map[string]judge{}}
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
	return nil
}

func (k *kept) follow(grow func(int64)) error {
	if len(k.fresh) == 0 {
		return nil
	}
	if err := k.book.Follow(); err != nil {
		return err
	}
	k.book.View(func(applied engine.Applied, state engine.State) { k.applied, k.state = applied, state })
	size := int64(0)
	for _, e := range k.fresh {
		k.head = e.Sequence
		size += weight(e)
		if k.state.Items[e.Subject] != nil {
			k.log[e.Subject] = append(k.log[e.Subject], e)
			k.judged(e)
		}
	}
	k.fresh = nil
	grow(size)
	return nil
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
	Intake  string
}

type line struct {
	Item    string
	Title   string
	Queue   string
	Step    string
	Gate    string
	Part    int
	What    string
	Why     string
	Since   time.Time
	Worker  string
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
	Busy  int
	Over  int
	Full  int
	State string
	Tone  string
}

func (k *kept) summary(due []engine.Action) status {
	s := status{}
	if i := k.applied.Intake(k.state, time.Now()); i != nil {
		s.Intake = sentence(*i)
	}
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
		l := line{Item: a.Item, Title: it.Title, Step: a.Step, Gate: a.Gate, Part: a.Part, What: a.Reason}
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
	l := line{Item: it.ID, Title: it.Title, Step: it.Step, Gate: open.Gate, Part: open.Part, What: "the work of the step", Since: open.Started, Worker: open.Worker}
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
	l := load{Group: g.Name, Busy: g.Busy, Over: g.Over, Full: cmp.Or(g.Over, g.Busy)}
	for _, it := range k.state.Items {
		if !it.Ended && slices.Contains(g.Steps, it.Step) {
			l.Items++
		}
	}
	l.State = l.level(l.Items)
	l.Tone = map[string]string{"normal": "running", "busy": "waiting", "over": "held"}[l.State]
	return l
}
