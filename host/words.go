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

type wordNeed struct {
	need    string
	items   []string
	prime   bool
	script  bool
	offered bool
	nowhere bool
}

type wordsWait struct {
	why   string
	needs []wordNeed
}

func needOfWord(name string) string { return cloud.OfWord + name }

func (n wordNeed) name() string {
	if n.prime {
		return n.need + cloud.OnPrime
	}
	return n.need
}

func isWord(need string) bool { return strings.HasPrefix(need, cloud.OfWord) }

func (f *Factory) wordsOf(a engine.Action) (needs []wordNeed) {
	f.Book.View(func(applied engine.Applied, state engine.State) {
		set, it := applied.Sets[applied.Current], state.Items[a.Item]
		if set == nil || set.Offers == nil || it == nil {
			return
		}
		items := []string{it.ID}
		for _, c := range it.Carries {
			items = append(items, c.Item)
		}
		for _, id := range items {
			if state.Items[id] == nil {
				continue
			}
			for _, word := range set.Words(state.Items[id].Tags) {
				i := slices.IndexFunc(needs, func(n wordNeed) bool { return n.need == needOfWord(word) })
				if i < 0 {
					i = len(needs)
					needs = append(needs, wordNeed{need: needOfWord(word), script: set.Offers.Scripts[word] != ""})
				}
				needs[i].items = append(needs[i].items, id)
			}
		}
	})
	if len(needs) != 0 && f.staysOnPrime(a) {
		needs = nil
	}
	if len(a.PrimeOffers) == 0 {
		return needs
	}
	offers := f.offersInForce()
	for _, word := range a.PrimeOffers {
		needs = append(needs, wordNeed{need: needOfWord(word), items: []string{a.Item}, prime: true, script: offers != nil && offers.Scripts[word] != ""})
	}
	return needs
}

func (f *Factory) offersInForce() (offers *engine.Offers) {
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		if set := applied.Sets[applied.Current]; set != nil {
			offers = set.Offers
		}
	})
	return offers
}

func (f *Factory) wordsNeeded(a engine.Action) (needs []string) {
	for _, n := range f.wordsOf(a) {
		if !n.prime || a.Prime {
			needs = append(needs, n.need)
		}
	}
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

func (f *Factory) unoffered(a engine.Action, own offer, serving bool) (w wordsWait) {
	if w.needs = f.wordsOf(a); len(w.needs) == 0 {
		return w
	}
	var whys []string
	surely := false
	for i := range w.needs {
		n := &w.needs[i]
		if why := f.offeredWhere(n, own, serving); n.nowhere || n.prime && !n.offered {
			whys = append(whys, why)
		}
		surely = surely || n.nowhere
	}
	w.why = strings.Join(whys, "; and ")
	if surely {
		w.why = nobody + w.why
	}
	return w
}

func (f *Factory) offeredWhere(n *wordNeed, own offer, serving bool) (why string) {
	needs := " needs "
	if len(n.items) > 1 {
		needs = " need "
	}
	why = strings.Join(n.items, ", ") + needs + n.name()
	if !n.script {
		n.nowhere = true
		return why + ", and offers.scripts names no script for it"
	}
	if n.prime {
		return why + ": " + f.primeOffers(n, own)
	}
	var lacks []string
	unsaid, many, hosts := false, f.role.many(), f.role.known()
	for _, h := range f.there(serving) {
		o, name := own, here
		if many {
			name = cloud.Short(h.Worker(), hosts)
		}
		if !h.This {
			o, _ = offered(h)
		}
		switch {
		case !h.This && h.Cannot() != "":
		case o.Lacks[n.need] != "":
			lacks = append(lacks, name+": it has not got it: "+o.Lacks[n.need])
		case slices.Contains(o.Has, n.need):
			n.offered = true
		default:
			unsaid = true
		}
	}
	n.nowhere = len(lacks) != 0 && !unsaid && !n.offered
	return why + ": " + strings.Join(lacks, "; ")
}

func (f *Factory) primeOffers(n *wordNeed, own offer) (why string) {
	o, name := own, here
	if f.role.many() {
		hosts := f.role.known()
		prime, found := cloud.PrimeOf(hosts)
		if !found {
			return "no machine is the orchestrator now"
		}
		name = cloud.Short(prime.Worker(), hosts)
		if !prime.This {
			o, _ = offered(prime)
		}
	}
	why, n.nowhere = o.hasNot([]string{n.need})
	n.offered = why == ""
	return name + ": " + why
}

func (f *Factory) wordsDue(due []engine.Action) []wordsWait {
	own, all := f.able.offer(nil), make([]wordsWait, len(due))
	for i, a := range due {
		if a.Works() || a.Kind == engine.KindCheck {
			all[i] = f.unoffered(a, own, true)
		}
	}
	return all
}

func (w wordsWait) missing(open []engine.Trouble, id string, add func(item, why string, missing ...string)) (is bool) {
	for _, n := range w.needs {
		why := w.why
		if !n.nowhere {
			i := slices.IndexFunc(open, func(t engine.Trouble) bool {
				return t.Key == query.LackKey(n.name()) && (slices.Contains(t.Items, id) || slices.ContainsFunc(n.items, func(item string) bool { return slices.Contains(t.Items, item) }))
			})
			if n.offered || i < 0 {
				continue
			}
			why = open[i].Reason
		}
		is = true
		add(id, why, n.name())
		for _, item := range n.items {
			if item != id {
				add(item, why, n.name())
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

func (f *Factory) ownWords() offer {
	var kept keptWords
	if data, err := os.ReadFile(f.runtime(wordsFile)); err == nil {
		json.Unmarshal(data, &kept)
	}
	return offer{Has: kept.Has, Lacks: kept.Lacks}
}

func (o offer) words() (words []string) {
	for _, need := range o.Has {
		if word, is := strings.CutPrefix(need, cloud.OfWord); is {
			words = append(words, word)
		}
	}
	return words
}
