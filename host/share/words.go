package share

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
	"github.com/orbelle/satelle/v2/host/factory"
)

const WordsFile = "words.json"

func NeedOfWord(name string) string { return cloud.OfWord + name }

func IsWord(need string) bool { return strings.HasPrefix(need, cloud.OfWord) }

func (f *Factory) offersInForce() (offers *engine.Offers) {
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		if set := applied.Sets[applied.Current]; set != nil {
			offers = set.Offers
		}
	})
	return offers
}

func (f *Factory) wordsNeeded(a engine.Action) (needs []string) {
	stays := f.offersInForce() != nil && f.StaysOnPrime(a)
	f.Crew(false, func(c query.Crew) {
		for _, n := range c.WordsOf(a, stays) {
			if !n.Prime || a.Prime {
				needs = append(needs, n.Need)
			}
		}
	})
	return needs
}

func (f *Factory) OffersWord(ctx context.Context, c factory.Config, script string) error {
	base, env, signIn, err := f.Signs(c)
	if err != nil {
		return err
	}
	defer os.RemoveAll(signIn)
	return f.ScriptPasses(ctx, c, script, base, env)
}

func (f *Factory) LookAtWords(ctx context.Context, c factory.Config, look factory.Learner) {
	offers := f.offersInForce()
	if offers == nil {
		return
	}
	for _, word := range slices.Sorted(maps.Keys(offers.Scripts)) {
		look(NeedOfWord(word), factory.AccessGood, factory.SecretBad, func() error { return f.OffersWord(ctx, c, offers.Scripts[word]) })
	}
}

func (f *Factory) Unoffered(a engine.Action, own factory.Offer, serving bool) (w query.WordsWait) {
	stays := f.offersInForce() != nil && f.StaysOnPrime(a)
	f.Crew(serving, func(c query.Crew) {
		c.Own.Has, c.Own.Lacks = own.Has, own.Lacks
		w = c.Unoffered(a, stays)
	})
	return w
}

func (f *Factory) WordsDue(due []engine.Action) []query.WordsWait {
	own, all := f.Able.Offer(nil), make([]query.WordsWait, len(due))
	for i, a := range due {
		if a.Works() || a.Kind == engine.KindCheck {
			all[i] = f.Unoffered(a, own, true)
		}
	}
	return all
}

func WordsMissing(w query.WordsWait, open []engine.Trouble, id string, add func(item, why string, missing ...string)) (is bool) {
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

func (f *Factory) NoteWords() error {
	f.Able.Noting.Lock()
	defer f.Able.Noting.Unlock()
	o, kept := f.Able.Offer(nil), keptWords{Lacks: map[string]string{}}
	for _, need := range o.Has {
		if IsWord(need) {
			kept.Has = append(kept.Has, need)
		}
	}
	for need, why := range o.Lacks {
		if IsWord(need) {
			kept.Lacks[need] = why
		}
	}
	text, err := json.Marshal(kept)
	if err != nil || string(text) == f.Able.Words {
		return err
	}
	if err := factory.ReplaceFile(f.Runtime(WordsFile), string(text)); err != nil {
		return err
	}
	f.Able.Words = string(text)
	return nil
}

func (f *Factory) OwnWords() factory.Offer {
	var kept keptWords
	if data, err := os.ReadFile(f.Runtime(WordsFile)); err == nil {
		json.Unmarshal(data, &kept)
	}
	return factory.Offer{Has: kept.Has, Lacks: kept.Lacks}
}
