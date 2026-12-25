package pages

import (
	"cmp"
	"context"
	"errors"
	"log"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func (h *Pages) clear(w http.ResponseWriter, r *http.Request) {
	f, err := h.find(r.Context(), r.PathValue("factory"), engine.RightSee)
	key, worse := r.PathValue("issue"), false
	if err == nil {
		worse, err = h.clears(r.Context(), f.ID, key, r.PostFormValue("level"))
	}
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	to := Address(f.ID) + atNow
	if worse {
		to += "?" + url.Values{"open": {key}, "stays": {key}}.Encode()
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (h *Pages) clears(ctx context.Context, factory, key, seen string) (worse bool, err error) {
	level, err := strconv.Atoi(seen)
	if err != nil || level < 0 || level > slows {
		return false, errNotWhole
	}
	_, err = h.read(ctx, factory, engine.RightSee, func(_ Factory, k *kept) (Answer, error) {
		if err := h.meets(ctx, k); err != nil {
			return Answer{}, err
		}
		found := k.found(time.Now())
		i := slices.IndexFunc(found, func(i issue) bool { return i.key == key })
		if i < 0 {
			return Answer{}, nil
		}
		if worse = found[i].level() > level; worse {
			return Answer{}, nil
		}
		return Answer{}, h.source.Clear(ctx, factory, cloud.Clear{Key: key, Level: found[i].level()})
	})
	return worse, err
}

func (h *Pages) Run(ctx context.Context, log *log.Logger) {
	looked, failed := map[watched]string{}, false
	for {
		err := h.settles(ctx, looked)
		if ctx.Err() != nil {
			return
		}
		if err != nil && !failed {
			log.Printf("whether the troubles of cleared issues are over cannot be seen now, and is tried again every %s: %v", pause, err)
		}
		failed = err != nil
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

func (h *Pages) settles(ctx context.Context, looked map[watched]string) (err error) {
	clearers := map[watched]bool{}
	listed := h.source.Clearers(ctx, func(ctx context.Context, factory string) {
		key := watched{h.source.Account(ctx), factory}
		clearers[key] = true
		at, fault := h.settle(ctx, factory, looked[key])
		if looked[key] = at; !errors.Is(fault, cloud.ErrNotFound) && !errors.Is(fault, ErrNotFound) {
			err = cmp.Or(err, fault)
		}
	})
	if listed != nil {
		return listed
	}
	maps.DeleteFunc(looked, func(key watched, _ string) bool { return !clearers[key] })
	return err
}

func (h *Pages) settle(ctx context.Context, factory, looked string) (at string, err error) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	seen, err := h.source.Look(ctx, factory)(ctx)
	if err != nil {
		return "", err
	}
	seen.Cleared = h.source.Cleared(ctx, factory)
	now := time.Now()
	if at = now.Format("15:04 ") + mark(seen, false, true, nil, now); at == looked {
		return at, nil
	}
	_, err = h.read(ctx, factory, engine.RightSee, func(_ Factory, k *kept) (Answer, error) {
		k.meet(seen.Hosts)
		ended, lowered := settled(seen.Cleared, k.found(now), k.led)
		if len(ended)+len(lowered) == 0 {
			return Answer{}, nil
		}
		return Answer{}, h.source.Settle(ctx, factory, ended, lowered)
	})
	if err != nil {
		return "", err
	}
	return at, nil
}

func settled(cleared []cloud.Clear, found []issue, led bool) (ended, lowered []cloud.Clear) {
	for _, c := range cleared {
		i := slices.IndexFunc(found, func(i issue) bool { return i.key == c.Key })
		switch {
		case i < 0 && led, i >= 0 && found[i].level() > c.Level:
			ended = append(ended, c)
		case i >= 0 && found[i].level() < c.Level:
			c.Level = found[i].level()
			lowered = append(lowered, c)
		}
	}
	return ended, lowered
}
