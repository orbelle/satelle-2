package pages

import (
	queue "container/list"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud/store"
)

const (
	keptFor  = time.Second
	keptMost = 16 << 20
)

type made struct {
	value any
	turn  time.Time
	stays bool
}

type makes func(context.Context) (made, error)

type shares struct {
	mu   sync.Mutex
	of   map[string]*shared
	kept queue.List
	size int
}

type shared struct {
	made
	err     error
	key     string
	stand   store.Stand
	began   time.Time
	done    chan struct{}
	over    bool
	waiting int
	cancel  context.CancelFunc
	size    int
	at      *queue.Element
	ends    *time.Timer
}

func (e *shared) covers(stand store.Stand) bool {
	return e.stand.Event >= stand.Event && e.stand.Versions >= stand.Versions && e.stand.Machines == stand.Machines && e.stand.Seen == stand.Seen
}

func (e *shared) passed(stand store.Stand) bool {
	return e.stand.Event > stand.Event || e.stand.Versions > stand.Versions
}

func (m made) holds(at time.Time) bool { return m.turn.IsZero() || at.Before(m.turn) }

func (s *shares) get(ctx context.Context, key string, stand store.Stand, do makes) (any, error) {
	if stand == (store.Stand{}) {
		m, err := do(ctx)
		return m.value, err
	}
	asked := time.Now()
	for {
		e, own := s.joins(ctx, key, stand, asked, do)
		select {
		case <-e.done:
		case <-ctx.Done():
			s.leaves(e)
			return nil, ctx.Err()
		}
		if own || e.holds(asked) {
			return e.value, e.err
		}
	}
}

func (s *shares) joins(ctx context.Context, key string, stand store.Stand, asked time.Time, do makes) (e *shared, own bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	there := s.of[key]
	if there != nil && there.covers(stand) && (!there.over || asked.Sub(there.began) < keptFor && there.holds(asked)) {
		there.waiting++
		return there, false
	}
	e = &shared{key: key, stand: stand, began: time.Now(), done: make(chan struct{}), waiting: 1}
	ctx, e.cancel = context.WithCancel(context.WithoutCancel(ctx))
	if there == nil || !there.passed(stand) {
		s.drops(there)
		if s.of == nil {
			s.of = map[string]*shared{}
		}
		s.of[key] = e
	}
	go s.works(ctx, e, do)
	return e, true
}

func (s *shares) leaves(e *shared) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.waiting--; e.waiting == 0 && !e.over {
		e.cancel()
		s.drops(e)
	}
}

func (s *shares) works(ctx context.Context, e *shared, do makes) {
	defer e.cancel()
	m, err := safely(ctx, do)
	size := 0
	if err == nil && m.stays {
		size = len(e.key) + weigh(m.value)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e.made, e.err, e.over = m, err, true
	close(e.done)
	if s.of[e.key] != e {
		return
	}
	left := keptFor - time.Since(e.began)
	if err != nil || !m.stays || left <= 0 || size > keptMost {
		s.drops(e)
		return
	}
	e.size, e.at = size, s.kept.PushBack(e)
	e.ends = time.AfterFunc(left, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.drops(e)
	})
	for s.size += size; s.size > keptMost; {
		s.drops(s.kept.Front().Value.(*shared))
	}
}

func (s *shares) drops(e *shared) {
	if e == nil || s.of[e.key] != e {
		return
	}
	delete(s.of, e.key)
	if e.at != nil {
		e.ends.Stop()
		s.kept.Remove(e.at)
		s.size -= e.size
	}
}

func safely(ctx context.Context, do makes) (m made, err error) {
	defer func() {
		if fault := recover(); fault != nil {
			m, err = made{}, fmt.Errorf("the section was not worked out: %v\n%s", fault, debug.Stack())
		}
	}()
	return do(ctx)
}

func keyOf(access Access, of ...any) string {
	rights := slices.Sorted(slices.Values(access.Rights))
	key, _ := json.Marshal(append(of, rights))
	return string(key)
}

func weigh(v any) int {
	return weighed(reflect.ValueOf(v), map[uintptr]bool{})
}

func weighed(v reflect.Value, seen map[uintptr]bool) (size int) {
	if !v.IsValid() {
		return 0
	}
	size = int(v.Type().Size())
	inner := func(of reflect.Value) { size += weighed(of, seen) - int(of.Type().Size()) }
	if v.Type() == reflect.TypeFor[time.Time]() {
		return size
	}
	switch v.Kind() {
	case reflect.String:
		size += v.Len()
	case reflect.Pointer:
		if !v.IsNil() && !seen[v.Pointer()] {
			seen[v.Pointer()] = true
			size += weighed(v.Elem(), seen)
		}
	case reflect.Interface:
		size += weighed(v.Elem(), seen)
	case reflect.Slice:
		size += v.Cap() * int(v.Type().Elem().Size())
		for i := range v.Len() {
			if flat(v.Type().Elem().Kind()) {
				break
			}
			inner(v.Index(i))
		}
	case reflect.Array:
		for i := range v.Len() {
			inner(v.Index(i))
		}
	case reflect.Struct:
		for i := range v.NumField() {
			inner(v.Field(i))
		}
	case reflect.Map:
		for at := v.MapRange(); at.Next(); {
			size += 2 * (weighed(at.Key(), seen) + weighed(at.Value(), seen))
		}
	}
	return size
}

func flat(kind reflect.Kind) bool { return kind >= reflect.Bool && kind <= reflect.Complex128 }
