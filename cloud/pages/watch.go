package pages

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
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
	Issues    []cloud.Issue
}

type watched struct{ account, factory string }

type watch struct {
	first chan struct{}
	seen  Seen
	err   error
	used  time.Time
}

type watches struct {
	mu sync.Mutex
	of map[watched]*watch
}

func (h *Pages) seen(ctx context.Context, factory string) (Seen, error) {
	seen, err := h.look(ctx, factory, h.source.Look(ctx, factory))
	seen.Issues = h.source.Issues(ctx, factory)
	return seen, err
}

func (h *Pages) look(ctx context.Context, factory string, look func(context.Context) (Seen, error)) (Seen, error) {
	key := watched{h.source.Account(ctx), factory}
	h.watches.mu.Lock()
	w := h.watches.of[key]
	if w == nil {
		w = &watch{first: make(chan struct{})}
		h.watches.of[key] = w
		go h.watches.keep(key, w, look)
	}
	w.used = time.Now()
	h.watches.mu.Unlock()
	select {
	case <-w.first:
	case <-ctx.Done():
		return Seen{}, ctx.Err()
	}
	h.watches.mu.Lock()
	defer h.watches.mu.Unlock()
	return w.seen, w.err
}

func (all *watches) keep(key watched, w *watch, look func(context.Context) (Seen, error)) {
	for all.look(key, w, look) {
		time.Sleep(pause)
	}
}

func (all *watches) look(key watched, w *watch, look func(context.Context) (Seen, error)) bool {
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	seen, err := look(ctx)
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

func dueIn(lates []int64) string {
	var all []string
	for _, at := range lates {
		all = append(all, strconv.FormatInt(at, 10))
	}
	return "due=" + strings.Join(all, ",")
}

func latesOf(r *http.Request) (all []int64) {
	for text := range strings.SplitSeq(r.URL.Query().Get("due"), ",") {
		if at, err := strconv.ParseInt(text, 10, 64); err == nil {
			all = append(all, at)
		}
	}
	return all
}

func overdue(lates []int64, now time.Time) (said []any) {
	n := 0
	for _, at := range lates {
		if at <= now.Unix() {
			n++
		}
	}
	if n != 0 {
		said = append(said, n)
	}
	return said
}

func mark(seen Seen, all, less bool, lates []int64, now time.Time) string {
	said := []any{seen.Head}
	for _, h := range seen.Hosts {
		said = append(said, h.ID, h.Machine, h.Signed, h.Principal, h.Does, h.Chose, h.Prime, h.HandedBack, h.Gone, h.Serves, h.Cannot(), h.Remote(), h.Given(), h.Runs(), h.Places(), h.Lacks(), h.Agents)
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
		if less {
			said = append(said, h.Room())
		}
		if all {
			said = append(said, h.TakesLess())
			if l := h.Load(); l != nil {
				said = append(said, l.Measured())
			}
		}
	}
	if less {
		said = append(said, noted(seen.Issues))
	}
	said = append(said, overdue(lates, now)...)
	data, _ := json.Marshal(said)
	return digest(data)
}

func noted(issues []cloud.Issue) (said []any) {
	for _, i := range issues {
		said = append(said, i.ID, i.Key, i.Level, i.Cleared)
	}
	return said
}

func troublesOf(h cloud.Host, now time.Time) []any {
	said := []any{h.ID, h.Prime, h.Gone, h.Serves, h.Cannot() != "", h.Remote(), h.Stopped(), len(h.Lacks()) != 0, h.Room() != nil, h.Nowhere()}
	for _, a := range h.Agents {
		said = append(said, a.Name, a.Program, a.Model, a.Effort, a.State, a.Until.After(now))
	}
	return said
}

func (h *Pages) changes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !h.source.Access(r.Context(), r.PathValue("factory")).May(engine.RightSee) {
		h.site.Fault(w, r, ErrNotFound)
		return
	}
	seen, err := h.seen(r.Context(), r.PathValue("factory"))
	if err != nil {
		fault := error(errUnread)
		if errors.Is(err, cloud.ErrNotFound) {
			fault = ErrNotFound
		}
		h.site.Fault(w, r, fault)
		return
	}
	at := map[string]time.Time{}
	for _, host := range seen.Hosts {
		at[strconv.FormatInt(host.ID, 10)] = host.Seen.UTC()
	}
	tell(w, mark(seen, r.URL.Query().Has("all"), r.URL.Query().Has("less"), latesOf(r), time.Now()), at)
}

func tell(w http.ResponseWriter, mark string, seen map[string]time.Time) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(struct {
		Mark string               `json:"mark"`
		Seen map[string]time.Time `json:"seen"`
	}{mark, seen})
}

func (p page) opensMachine() bool {
	return slices.ContainsFunc(machines(p.Hosts, nil, p.state), func(m machine) bool { return slices.Contains(p.query["open"], m.key()) })
}
