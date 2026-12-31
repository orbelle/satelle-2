package host

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

const wordsFile = "words.json"

func needOfWord(name string) string { return cloud.OfWord + name }

func isWord(need string) bool { return strings.HasPrefix(need, cloud.OfWord) }

func (f *Factory) offersInForce() (offers *engine.Offers) {
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		if set := applied.Sets[applied.Current]; set != nil {
			offers = set.Offers
		}
	})
	return offers
}

func (f *Factory) wordsNeeded(a engine.Action) (needs []string) {
	stays := f.offersInForce() != nil && f.staysOnPrime(a)
	f.crew(false, func(c query.Crew) {
		for _, n := range c.WordsOf(a, stays) {
			if !n.Prime || a.Prime {
				needs = append(needs, n.Need)
			}
		}
	})
	return needs
}

func (f *Factory) offersWord(ctx context.Context, c Config, script string) error {
	base, env, signIn, err := f.signs(c)
	if err != nil {
		return err
	}
	defer os.RemoveAll(signIn)
	return f.scriptPasses(ctx, c, script, base, env)
}

func (f *Factory) lookAtWords(ctx context.Context, c Config, look learner) {
	offers := f.offersInForce()
	if offers == nil {
		return
	}
	for _, word := range slices.Sorted(maps.Keys(offers.Scripts)) {
		look(needOfWord(word), accessGood, secretBad, func() error { return f.offersWord(ctx, c, offers.Scripts[word]) })
	}
}

func (f *Factory) unoffered(a engine.Action, own offer, serving bool) (w query.WordsWait) {
	stays := f.offersInForce() != nil && f.staysOnPrime(a)
	f.crew(serving, func(c query.Crew) {
		c.Own.Has, c.Own.Lacks = own.Has, own.Lacks
		w = c.Unoffered(a, stays)
	})
	return w
}

func (f *Factory) wordsDue(due []engine.Action) []query.WordsWait {
	own, all := f.able.offer(nil), make([]query.WordsWait, len(due))
	for i, a := range due {
		if a.Works() || a.Kind == engine.KindCheck {
			all[i] = f.unoffered(a, own, true)
		}
	}
	return all
}

func wordsMissing(w query.WordsWait, open []engine.Trouble, id string, add func(item, why string, missing ...string)) (is bool) {
	for _, n := range w.Needs {
		why := w.Why
		if !n.Nowhere {
			i := slices.IndexFunc(open, func(t engine.Trouble) bool {
				return t.Key == query.LackKey(n.Name()) && (slices.Contains(t.Items, id) || slices.ContainsFunc(n.Items, func(item string) bool { return slices.Contains(t.Items, item) }))
			})
			if n.Offered || i < 0 {
				continue
			}
			why = open[i].Reason
		}
		is = true
		add(id, why, n.Name())
		for _, item := range n.Items {
			if item != id {
				add(item, why, n.Name())
			}
		}
	}
	return is
}

type keptWords struct {
	Has   []string          `json:",omitempty"`
	Lacks map[string]string `json:",omitempty"`
}

func (f *Factory) noteWords() error {
	f.able.noting.Lock()
	defer f.able.noting.Unlock()
	o, kept := f.able.offer(nil), keptWords{Lacks: map[string]string{}}
	for _, need := range o.Has {
		if isWord(need) {
			kept.Has = append(kept.Has, need)
		}
	}
	for need, why := range o.Lacks {
		if isWord(need) {
			kept.Lacks[need] = why
		}
	}
	text, err := json.Marshal(kept)
	if err != nil || string(text) == f.able.words {
		return err
	}
	if err := replaceFile(f.runtime(wordsFile), string(text)); err != nil {
		return err
	}
	f.able.words = string(text)
	return nil
}

func (o offer) words() []string { return query.WordsIn(o.Has) }

func (f *Factory) ownWords() offer {
	var kept keptWords
	if data, err := os.ReadFile(f.runtime(wordsFile)); err == nil {
		json.Unmarshal(data, &kept)
	}
	return offer{Has: kept.Has, Lacks: kept.Lacks}
}
