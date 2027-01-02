package host

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/placing"
)

type sight struct {
	sequence uint64
	hash     string
	hosts    []cloud.Host
	kinds    map[string]*alike
	working  map[string]bool
	refused  map[refusal]bool
}

type alike struct {
	choice decided[chosen]
	lacks  decided[lack]
}

type decided[T any] struct {
	is    bool
	value T
	room  *placing.Answer
}

type chosen struct {
	placing.Decision
	asked *placing.Decision
}

type lack struct {
	machineless
	sat  *placing.Decision
	why  string
	full []string
}

func (k *alike) decision() *decided[chosen] {
	if k == nil {
		return nil
	}
	return &k.choice
}

func (k *alike) lack(why string, full []string) *decided[lack] {
	if k == nil || k.lacks.is && (k.lacks.value.why != why || !slices.Equal(k.lacks.value.full, full)) {
		return nil
	}
	return &k.lacks
}

type roomAsked struct{}

func notesRoom(ctx context.Context, k placing.Answer) {
	if at, ok := ctx.Value(roomAsked{}).(**placing.Answer); ok {
		*at = &k
	}
}

func onceFor[T any](ctx context.Context, f *Factory, a engine.Action, of *decided[T], decide func(context.Context) T) T {
	if of == nil {
		return decide(ctx)
	}
	if of.is && f.hasRoomLike(ctx, a, of.room) {
		return of.value
	}
	var room *placing.Answer
	value := decide(context.WithValue(ctx, roomAsked{}, &room))
	if !of.is {
		*of = decided[T]{true, value, room}
	}
	return value
}

func (f *Factory) hasRoomLike(ctx context.Context, a engine.Action, room *placing.Answer) bool {
	if room == nil {
		return true
	}
	f.counted.Add(1)
	why, is := crowdedOr(f.room(ctx, a))
	return why == room.Why && is == room.Is
}

func (s *sight) alike(ctx context.Context, f *Factory, a engine.Action) *alike {
	c, err := f.Config(ctx)
	if err != nil || c.Parallel != nil || !f.role.many() {
		return nil
	}
	s.follows(f, c)
	key, is := s.keyOf(ctx, f, a)
	if !is {
		return nil
	}
	k := s.kinds[key]
	if k == nil {
		k = &alike{}
		s.kinds[key] = k
	}
	return k
}

func (s *sight) follows(f *Factory, c Config) {
	sequence, hash := f.Book.Head()
	hosts := f.role.known()
	if s.kinds != nil && s.sequence == sequence && s.hash == hash && len(s.hosts) == len(hosts) && (len(hosts) == 0 || &s.hosts[0] == &hosts[0]) {
		return
	}
	*s = sight{sequence, hash, hosts, map[string]*alike{}, f.atWork(c), map[refusal]bool{}}
	now := time.Now()
	f.gaveBack.Range(func(of, b any) bool {
		if r := of.(refusal); r.item != "" && now.Before(b.(back).until) {
			s.refused[refusal{item: r.item, step: r.step}] = true
		}
		return true
	})
}

type likeness struct {
	Action       engine.Action
	Every        engine.Duration
	Judges       bool
	Repository   string
	Queue        string
	Contributors []string
	LeftSince    time.Time
	Overdue      bool
}

func (s *sight) keyOf(ctx context.Context, f *Factory, a engine.Action) (key string, is bool) {
	f.counted.Add(1)
	if !a.Works() || a.Revision.ID == "" || a.Look != nil || a.Second != nil || a.Backlog != nil || a.Request != nil || a.Schedule != "" || len(a.Carries)+len(a.PrimeOffers) != 0 ||
		s.working[a.Item] || s.refused[refusal{item: a.Item, step: a.Step}] || f.runs(a.Item) {
		return "", false
	}
	it, err := f.item(a.Item)
	if err != nil || it.Run != nil || it.Trial != nil || len(it.Carries)+len(it.Open)+len(it.Lacks) != 0 {
		return "", false
	}
	target, err := f.target(a.Item)
	if err != nil || f.unsent(a, target) != "" || f.filesWait(ctx, a) != "" {
		return "", false
	}
	like := likeness{Action: a, Every: a.Every, Judges: len(a.Criteria) != 0, Repository: target, Queue: it.Queue, Contributors: it.Contributors()}
	wants := false
	f.crew(false, func(c query.Crew) {
		wants = len(c.WordsOf(a, false)) != 0
		if c.Applied.LeftByAny(a.Workflow) {
			like.LeftSince, like.Overdue = it.LeftSince, it.Overdue
		}
	})
	if wants {
		return "", false
	}
	slices.Sort(like.Contributors)
	b := &like.Action
	b.Visit, b.Attempt, b.Revision, b.Reason, b.Evidence, b.Sessions, b.Criteria = 0, 0, engine.Revision{}, "", nil, nil, nil
	text, err := json.Marshal(like)
	return string(text), err == nil
}

func (f *Factory) runs(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.live[id]+len(f.quick[id]) != 0
}
