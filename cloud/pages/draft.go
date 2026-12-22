package pages

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	offered = 100
	spare   = 4
)

type offers struct{ Categories, Repositories, Tags []string }

func (o *offers) add(category, repository string, tags ...string) {
	know := func(list *[]string, value string) {
		if len(*list) < offered && value != "" && len(value) <= offered && !slices.Contains(*list, value) {
			*list = append(*list, value)
		}
	}
	know(&o.Categories, category)
	know(&o.Repositories, repository)
	for _, tag := range tags {
		know(&o.Tags, tag)
	}
}

func (k *kept) offers() (o offers) {
	if set := k.applied.Sets[k.applied.Current]; set != nil {
		for _, name := range set.Repositories {
			o.add("", name)
		}
		for _, r := range set.Rules.Rule {
			o.add(r.Category, r.Repository, r.Tag)
		}
		if w := set.Waiting; w != nil {
			for _, category := range w.Categories {
				o.add(category, "")
			}
			o.add("", "", w.Tags...)
		}
		when := func(w engine.When) { o.add(w.Category, w.Repository, w.Tag) }
		for _, name := range slices.Sorted(maps.Keys(set.Workflows)) {
			flow := set.Workflows[name]
			for _, step := range slices.Sorted(maps.Keys(flow.Steps)) {
				when(flow.Steps[step].When)
			}
			for _, r := range flow.Routes {
				when(r.When)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(set.Gates)) {
			when(set.Gates[name].When)
		}
	}
	for _, id := range slices.Backward(k.state.Order) {
		it := k.state.Items[id]
		o.add(it.Category, it.Repository, it.Tags...)
	}
	return o
}

type draft struct {
	cloud.Story
	About  string
	For    uint64
	Seed   string
	Posted bool
	Why    string
	Action string
	Token  string
	Offers offers
}

func (draft) Spare() []struct{} { return make([]struct{}, spare) }

func (d draft) Shown() template.HTML { return markdown(d.Text) }

func (p page) Named() bool { return p.named }

func (p page) dress(d draft) *draft {
	d.Action = p.Base + "new"
	if d.About != "" {
		d.Action = p.Story(d.About)
	}
	d.Token, d.Offers = p.Account.Form, p.offers
	if d.Repository != "" && !slices.Contains(d.Offers.Repositories, d.Repository) {
		d.Offers.Repositories = append(slices.Clone(d.Offers.Repositories), d.Repository)
	}
	return &d
}

type fresh struct{ typed *draft }

func (p page) New(f fresh) *draft {
	if !p.named {
		return nil
	}
	return p.dress(*cmp.Or(f.typed, &draft{Seed: rand.Text()}))
}

func (p page) Change(t told) *draft {
	if !p.named {
		return nil
	}
	if t.typed != nil {
		return p.dress(*t.typed)
	}
	if err := engine.Rewordable(p.applied, p.state, t.Item.ID); err != nil {
		return &draft{Why: err.Error()}
	}
	return p.dress(p.wording(t.Item, p.form(cloud.Act{What: cloud.ActChange, About: t.Item.ID, For: t.Item.Worded}).ID))
}

func (page) wording(it *engine.Item, seed string) draft {
	return draft{Story: cloud.Story{Title: it.Title, Text: it.Text, Category: it.Category, Tags: it.Tags, Repository: it.Repository}, About: it.ID, For: it.Worded, Seed: seed}
}

func (p page) Again(s sent) *draft {
	if s.Story == nil || p.Account == nil || s.State != stateRefused && s.State != stateBack {
		return nil
	}
	d := draft{Story: *s.Story, About: s.About, For: s.For, Seed: s.ID}
	if it := p.state.Items[s.About]; it != nil {
		d.For = it.Worded
	}
	return p.dress(d)
}

func written(r *http.Request) (*draft, error) {
	entered, err := strconv.ParseUint(r.PostFormValue("for"), 10, 63)
	if err != nil {
		entered = 0
	}
	line := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	d := &draft{About: r.PathValue("item"), For: entered, Seed: r.PostFormValue("seed"), Posted: true,
		Story: cloud.Story{Title: line("title"), Category: line("category"), Repository: r.PostFormValue("repository"),
			Text: strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(r.PostFormValue("text"))}}
	for _, tag := range r.PostForm["tag"] {
		if tag = strings.TrimSpace(tag); tag != "" {
			d.Tags = append(d.Tags, tag)
		}
	}
	whole := (d.About == "") == (d.For == 0)
	for _, text := range append([]string{d.About, d.Title, d.Category, d.Repository, d.Text}, d.Tags...) {
		whole = whole && utf8.ValidString(text) && !strings.Contains(text, "\x00")
	}
	if !whole {
		return nil, errNotWhole
	}
	return d, nil
}

func (d draft) act(who string) (cloud.Act, error) {
	a := cloud.Act{What: cloud.ActNew, About: d.About, For: d.For, Story: &d.Story}
	if d.About != "" {
		a.What = cloud.ActChange
	}
	data, err := json.Marshal([]any{who, d.Seed, a})
	sum := sha256.Sum256(data)
	a.ID = "act_" + hex.EncodeToString(sum[:16])
	return a, err
}

func blank(_ *kept, r *http.Request) (string, any, bool) {
	return "New story", fresh{typed(r)}, true
}

func typed(r *http.Request) *draft {
	if r.Method != http.MethodPost {
		return nil
	}
	d, _ := written(r)
	return d
}

func (h *handler) write(template string, build build) http.HandlerFunc {
	show, send := h.page(template, build), h.change(h.propose)
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := written(r); err != nil {
			h.site.Fault(w, r, err)
			return
		}
		if r.PostFormValue("do") == "send" {
			send(w, r)
			return
		}
		show(w, r)
	}
}

func (h *handler) propose(ctx context.Context, factory string, r *http.Request) error {
	d, err := written(r)
	if err != nil {
		return err
	}
	who := ""
	if account := h.layout(r, "").Account; account != nil {
		who = account.Name
	}
	a, err := d.act(who)
	if err != nil {
		return err
	}
	r.SetPathValue("act", a.ID)
	return h.source.Send(ctx, factory, a)
}
