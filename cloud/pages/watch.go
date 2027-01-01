package pages

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	pause    = 5 * time.Second
	patience = 10 * time.Second
	unused   = time.Minute
)

var (
	errUnread   = cloud.Refuse(http.StatusServiceUnavailable, "This factory cannot be read now.")
	errUnlisted = cloud.Refuse(http.StatusServiceUnavailable, "The factories cannot be read now.")
)

type Seen struct {
	Head      uint64
	Hosts     []cloud.Host
	Factories []Factory
	Cleared   []uint64
	Reached   store.Reached
	Stamps    []store.Stamp
	Versions  map[string]int64
}

type watched struct{ account, factory string }

type watch struct {
	first chan struct{}
	seen  Seen
	err   error
	used  time.Time
	named map[string]time.Time
}

func (w *watch) names(sections ...string) (anew bool) {
	for _, name := range sections {
		if w.named[name].IsZero() {
			anew = true
		}
		if w.named == nil {
			w.named = map[string]time.Time{}
		}
		w.named[name] = time.Now()
	}
	return anew
}

type watches struct {
	mu sync.Mutex
	of map[watched]*watch
}

func (h *Pages) seen(ctx context.Context, factory string) (Seen, error) {
	return h.seenWith(ctx, factory, false)
}

func (h *Pages) seenWith(ctx context.Context, factory string, now bool, sections ...string) (Seen, error) {
	seen, err := h.look(ctx, factory, h.source.Look(ctx, factory), now, sections...)
	seen.Cleared = h.source.Access(ctx, factory).Cleared
	return seen, err
}

func (all *watches) notes(key watched, section string) {
	all.mu.Lock()
	defer all.mu.Unlock()
	if w := all.of[key]; w != nil {
		w.names(section)
	}
}

func (h *Pages) isWatched(ctx context.Context, factory string) bool {
	h.watches.mu.Lock()
	defer h.watches.mu.Unlock()
	return h.watches.of[watched{h.source.Account(ctx), factory}] != nil
}

func (h *Pages) watchesFrom(ctx context.Context, factory string, seen Seen, shown string) {
	key, w := watched{h.source.Account(ctx), factory}, &watch{first: make(chan struct{}), seen: seen, used: time.Now()}
	if shown != "" {
		w.names(store.SectionOf(shown))
	}
	close(w.first)
	h.watches.mu.Lock()
	defer h.watches.mu.Unlock()
	if h.watches.of[key] == nil {
		h.watches.of[key] = w
		look := h.source.Look(ctx, factory)
		go func() {
			time.Sleep(pause)
			h.watches.keep(key, w, look)
		}()
	}
}

func (h *Pages) look(ctx context.Context, factory string, look func(context.Context, ...string) (Seen, error), now bool, sections ...string) (Seen, error) {
	key := watched{h.source.Account(ctx), factory}
	h.watches.mu.Lock()
	w := h.watches.of[key]
	if w == nil {
		w, now = &watch{first: make(chan struct{})}, false
		w.names(sections...)
		h.watches.of[key] = w
		go h.watches.keep(key, w, look)
	} else if w.names(sections...) {
		now = true
	}
	w.used = time.Now()
	h.watches.mu.Unlock()
	if now {
		h.watches.look(key, w, look)
	}
	select {
	case <-w.first:
	case <-ctx.Done():
		return Seen{}, ctx.Err()
	}
	h.watches.mu.Lock()
	defer h.watches.mu.Unlock()
	return w.seen, w.err
}

func (all *watches) keep(key watched, w *watch, look func(context.Context, ...string) (Seen, error)) {
	for all.look(key, w, look) {
		time.Sleep(pause)
	}
}

func (all *watches) look(key watched, w *watch, look func(context.Context, ...string) (Seen, error)) bool {
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	all.mu.Lock()
	maps.DeleteFunc(w.named, func(_ string, at time.Time) bool { return time.Since(at) >= unused })
	sections := slices.Collect(maps.Keys(w.named))
	all.mu.Unlock()
	seen, err := look(ctx, sections...)
	all.mu.Lock()
	defer all.mu.Unlock()
	w.seen, w.err = seen, err
	select {
	case <-w.first:
	default:
		close(w.first)
	}
	if errors.Is(err, cloud.ErrNotFound) || time.Since(w.used) >= unused {
		delete(all.of, key)
		return false
	}
	return true
}

func mark(seen Seen, all, less, late bool, now time.Time) string {
	said := []any{seen.Head}
	for _, h := range seen.Hosts {
		word, check := checked(h)
		said = append(said, word, h.ID, h.Machine, h.Signed, h.ForWork, h.Principal, h.Does, h.Chose, h.Prime, h.HandedBack, h.Gone, h.Serves, h.Cannot(), h.Given(), h.CanRun(), h.Tags(), h.Runs(), h.Places(), h.Lacks(), h.Agents)
		for _, a := range h.Agents {
			said = append(said, a.Until.After(now))
		}
		if h.Prime {
			said = append(said, h.Waits(), h.Attachments)
		}
		if all || less {
			number, most, limit, ok := h.Takes()
			said = append(said, number, most, limit, ok, h.Stopped())
		}
		if all {
			said = append(said, check, h.TakesLess(), h.HeldBack())
			if l := h.Load(); l != nil {
				said = append(said, l.Measured())
			}
		}
	}
	if less {
		said = append(said, seen.Cleared)
	}
	if late {
		said = append(said, seen.Reached)
	}
	data, _ := json.Marshal(said)
	return digest(data)
}

func progress(seen Seen) string {
	if seen.Reached.Filled {
		return digest([]byte("filled"))
	}
	return digest([]byte(strconv.FormatUint(seen.Reached.Read, 10)))
}

func (h *Pages) changes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	access := h.source.Access(r.Context(), r.PathValue("factory"))
	if !access.May(engine.RightSee) && !access.May(engine.RightFollow) && !access.May(engine.RightManage) {
		h.site.Fault(w, r, ErrNotFound)
		return
	}
	tokens, sections, inPart := dueOf(r)
	seen, err := h.seenWith(r.Context(), r.PathValue("factory"), r.URL.Query().Has("now"), sections...)
	if err != nil {
		fault := error(errUnread)
		if errors.Is(err, cloud.ErrNotFound) {
			fault = ErrNotFound
		}
		h.site.Fault(w, r, fault)
		return
	}
	at := map[string]time.Time{}
	if !access.May(engine.RightSee) {
		tell(w, progress(seen), at, nil)
		return
	}
	for _, host := range seen.Hosts {
		at[strconv.FormatInt(host.ID, 10)] = host.Seen.UTC()
	}
	var due []string
	if now := time.Now(); inPart {
		due = []string{}
		for _, name := range []string{ofContent, ofMenu} {
			if t, asked := tokens[name]; asked && (len(t.Versions) == 0 || t.due(seen, now)) {
				due = append(due, name)
			}
		}
	}
	tell(w, mark(seen, r.URL.Query().Has("all"), r.URL.Query().Has("less"), r.URL.Query().Has("late"), time.Now()), at, due)
}

func tell(w http.ResponseWriter, mark string, seen map[string]time.Time, due []string) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(struct {
		Mark string               `json:"mark"`
		Seen map[string]time.Time `json:"seen"`
		Due  []string             `json:"due,omitzero"`
	}{mark, seen, due})
}
