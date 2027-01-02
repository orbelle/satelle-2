package pages

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

type Access struct {
	Name    string
	Rights  []string
	Members []staff.Member
	Out     map[string]bool
	Cleared []uint64
	Stand   store.Stand
}

func (a Access) May(right string) bool { return slices.Contains(a.Rights, right) }

type request struct {
	ID    string
	Title string
	Text  string
	Step  string
	Asked time.Time
	Moved time.Time
	Ended bool

	code    *handed
	Process bool
	Became  string
	Came    []attached
}

func (r request) Brought() []field { return r.code.fields() }

func (r request) StepWord() chip { return stepWord(r.Step) }

type OwnAnswer struct {
	Story string    `json:"story"`
	Title string    `json:"title,omitempty"`
	Step  string    `json:"step"`
	Asked time.Time `json:"asked"`
	Moved time.Time `json:"moved,omitzero"`
	Ended bool      `json:"ended,omitempty"`
	Text  string    `json:"text,omitempty"`
	More  more      `json:"more,omitempty"`

	Code    *CodeAnswer `json:"handed_in,omitempty"`
	Process bool        `json:"process,omitempty"`
	Became  string      `json:"became,omitempty"`
}

type owned struct {
	page
	Requests []request
	Request  request
	Spoken   []spoken
	Act      sent
	item     *engine.Item
	mine     string
}

func (k *kept) requestOf(it *engine.Item) request {
	return request{ID: it.ID, Title: cmp.Or(it.Title, it.ID), Text: it.Text, Step: it.Step, Asked: it.Raised.At, Moved: it.Entered, Ended: it.Ended,
		code: k.handed(it), Process: it.Process, Became: engine.Became(k.state, it)}
}

func (k *kept) requests(name string) (own []request) {
	ids, err := k.live.RaisedBy(name)
	k.fails(err)
	k.worded(ids...)
	for _, it := range k.items(ids...) {
		own = append(own, k.requestOf(it))
	}
	return own
}

func (h *Pages) who(ctx context.Context, factory string) string {
	_, person := h.source.Who(ctx, factory)
	return person
}

func ownAct(a cloud.Act, name string) bool {
	return name != "" && (a.Person == name || a.Person == "" && a.By == name)
}

func (s sent) plain(k *kept, name string) sent {
	if s.State == stateRefused && read(k.acts[s.ID]).Full {
		s.Why = cloud.NoRoom
	}
	if !k.item(s.Item).RaisedBy(name) {
		s.Item = ""
	}
	switch {
	case s.State == stateStands && s.Begun != "":
		s.Why = "it is too late to take it back: work on it began at " + utc(s.BegunAt)
	case s.State == stateStands:
		s.Why = "it could not be taken back"
	case s.Begun != "":
		s.Begun = "it began"
	}
	s.Beyond, s.Handed = false, true
	return s
}

func (h *Pages) either(all, own http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a := h.source.Access(r.Context(), r.PathValue("factory")); !a.May(engine.RightSee) && a.May(engine.RightFollow) {
			own(w, r)
			return
		}
		all(w, r)
	}
}

func (h *Pages) own(template, right string, fill func(o *owned, r *http.Request, k *kept, name string) (title string, err error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f, list, err := h.locate(r.Context(), r.PathValue("factory"), right)
		if err != nil {
			h.site.Fault(w, r, err)
			return
		}
		seen, unseen := h.seen(r.Context(), f.ID)
		var body []byte
		_, err = h.of(r.Context(), f, true, func(f Factory, k *kept) (Answer, error) {
			l := h.layout(r, "")
			h.heads(r, &l, f, list)
			name := h.who(r.Context(), f.ID)
			o := &owned{page: page{Layout: l, kept: k, Name: f.Name, Base: Address(f.ID), applied: k.applied, state: k.state, settled: k.acts, access: h.source.Access(r.Context(), f.ID), person: name, files: h.site.Files}}
			title, err := fill(o, r, k, name)
			if err != nil {
				return Answer{}, err
			}
			o.Layout.Title, o.Layout.Keep = title+" · "+f.Name, keptAs(w, r, template)
			shown := template
			if !strings.HasPrefix(shown, "own") {
				section, err := draw(template, o)
				if err != nil {
					return Answer{}, err
				}
				o.Section, shown = htmlOf(section), "page"
			}
			body, err = render(shown, o)
			return Answer{}, err
		})
		if far := (underway{}); errors.As(err, &far) {
			last := ""
			if unseen == nil && !seen.Reached.Filled {
				last = progress(seen)
			}
			body, _, err = h.reading(w, r, f, list, template, far, last)
		}
		if err != nil {
			h.fault(w, r, err)
			return
		}
		answer(w, r, body, untimed(body, ""))
	}
}

func (h *Pages) ownList(o *owned, _ *http.Request, k *kept, name string) (string, error) {
	o.Requests, o.now = k.requests(name), time.Now()
	return "Your requests", nil
}

func (o *owned) Own() table {
	t := o.table("Your requests", "You have raised no request here.")
	for _, of := range o.Requests {
		r := o.row(cell{ID: of.ID}, of.ID, cloud.StoryAt(of.ID), of.Title)
		r.Key, r.Stands, r.Updated = "s-"+of.ID, []cell{plain(ofStep.chip(of.Step))}, o.age(of.Moved)
		if of.Ended {
			r.Stands = append(r.Stands, cell{Text: "ended"})
		}
		if r.Under = []cell{o.since("asked ", of.Asked, " ago")}; of.Became != "" {
			r.under("About the process: " + of.Became)
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (h *Pages) ownStory(o *owned, r *http.Request, k *kept, name string) (string, error) {
	id := r.PathValue("item")
	if !k.item(id).RaisedBy(name) {
		return "", ErrNotFound
	}
	if err := h.ownActs(o, r, k, name, id); err != nil {
		return "", err
	}
	var err error
	if o.away, err = h.away(r.Context(), k.id); err != nil {
		return "", err
	}
	o.item, o.mine = k.inFull(id), name
	o.Request, o.Spoken = k.requestOf(o.item), o.Exchange(o.item, ownExchange(o.item))
	o.Request.Came = o.Enclosed(o.item)
	if t := o.Talk(); t != nil && t.Busy && len(o.Contributors(id).Add) == 0 {
		o.Layout.Again = again
	}
	return o.Request.Title, nil
}

func (h *Pages) ownActs(o *owned, r *http.Request, k *kept, name string, about ...string) (err error) {
	if o.acts, err = h.source.Acts(r.Context(), k.id, about...); err != nil {
		return err
	}
	if later(o.acts, k.head) {
		if err := h.renews(r.Context(), k); err != nil {
			return err
		}
		o.applied, o.state, o.settled = k.applied, k.state, k.acts
	}
	k.knows(o.acts)
	o.who, o.named = k.applied.Person(name)
	return nil
}

func (h *Pages) ownAct(o *owned, r *http.Request, k *kept, name string) (string, error) {
	id := r.PathValue("act")
	if !cloud.ActID(id) {
		return "", ErrNotFound
	}
	if err := h.ownActs(o, r, k, name, withBack(id)...); err != nil {
		return "", err
	}
	if a, found := actOf(o.acts, id); !found || !ownAct(a, name) {
		return "", ErrNotFound
	}
	o.Content = asked{id}
	o.Act = o.Asked().plain(k, name)
	if o.Act.State == stateWaits && o.Act.Takes == nil {
		o.Layout.Again = again
	}
	return "An act", nil
}

func lacks(right string) error {
	return cloud.Refuse(http.StatusForbidden, "This needs the right %s in this factory, and you do not have it.", right)
}

func (h *Pages) judge(ctx context.Context, factory string, a cloud.Act) error {
	access := h.source.Access(ctx, factory)
	switch a.What {
	case cloud.ActNew, cloud.ActRequest, cloud.ActTell:
		if !access.May(engine.RightAsk) {
			return lacks(engine.RightAsk)
		}
		if a.What != cloud.ActRequest {
			return nil
		}
		_, err := h.read(ctx, factory, engine.RightAsk, func(_ Factory, k *kept) (Answer, error) {
			if !k.applied.TakesRequests() {
				return Answer{}, cloud.Refuse(http.StatusBadRequest, "Nothing was sent: %v.", engine.NoRequests)
			}
			return Answer{}, nil
		})
		return err
	case cloud.ActTalk, cloud.ActWording, cloud.ActRaise:
		return h.judgeTalk(ctx, factory, a, access)
	case cloud.ActSetting:
		return errNoSetting
	case cloud.ActHandIn:
		if access.May(engine.RightChange) {
			return nil
		}
		if !access.May(engine.RightAsk) {
			return lacks(engine.RightAsk)
		}
		_, err := h.read(ctx, factory, engine.RightAsk, func(f Factory, k *kept) (Answer, error) {
			if !k.item(a.About).RaisedBy(h.who(ctx, f.ID)) {
				return Answer{}, lacks(engine.RightChange)
			}
			return Answer{}, nil
		})
		return err
	case cloud.ActReply, cloud.ActTakeBack:
		if access.May(engine.RightAnswer) {
			return nil
		}
		if !access.May(engine.RightChange) {
			return lacks(engine.RightAnswer)
		}
		if a.What == cloud.ActTakeBack {
			return nil
		}
		_, err := h.read(ctx, factory, engine.RightChange, func(_ Factory, k *kept) (Answer, error) {
			it := k.item(a.About)
			open := k.asking(it, a.For)
			if open == nil {
				return Answer{}, nil
			}
			if k.applied.MayReply(h.actors(ctx, k).person, it, open) != nil {
				return Answer{}, lacks(engine.RightAnswer)
			}
			return Answer{}, nil
		})
		return err
	}
	right := engine.RightChange
	if a.What == cloud.ActTake || a.What == cloud.ActDecline {
		right = engine.RightManage
	}
	if access.May(right) {
		return nil
	}
	may := engine.Applied.MayWork
	switch a.What {
	case cloud.ActMove, cloud.ActAnswer, cloud.ActChange, cloud.ActHold, cloud.ActUnhold:
	case cloud.ActContributor:
		may = engine.Applied.MayAdd
	default:
		return lacks(right)
	}
	if !access.May(engine.RightFollow) {
		return lacks(engine.RightChange)
	}
	_, err := h.read(ctx, factory, anyRight, func(_ Factory, k *kept) (Answer, error) {
		err := may(k.applied, h.actors(ctx, k).person, k.item(a.About))
		switch {
		case err == nil:
			return Answer{}, nil
		case !access.May(engine.RightSee):
			return Answer{}, lacks(engine.RightChange)
		}
		return Answer{}, cloud.Refuse(http.StatusForbidden, "%s.", capital(err.Error()))
	})
	return err
}

func (r request) answer(whole bool) OwnAnswer {
	a := OwnAnswer{Story: r.ID, Step: r.Step, Asked: r.Asked.UTC(), Moved: r.Moved.UTC(), Ended: r.Ended, Process: r.Process}
	a.Title = a.More.cut(r.Title, sizeTitle, "title")
	a.Became = a.More.cut(r.Became, sizeReason, "became")
	if whole {
		a.Text = a.More.cut(r.Text, sizeText, "text")
		a.Code = r.code.answer()
	}
	return a
}

func (h *Pages) ownStories(ctx context.Context, factory string, by Filter, page int) (Answer, error) {
	return h.read(ctx, factory, engine.RightFollow, func(f Factory, k *kept) (Answer, error) {
		if by.Category != "" || by.Workflow != "" || by.Assignee != "" || by.Repository != "" || by.Machine != "" || len(by.Tags) != 0 {
			return Answer{}, refuse("Your requests are listed by words and step, and with those that ended.")
		}
		words := strings.Fields(strings.ToLower(by.Words))
		own := slices.DeleteFunc(k.requests(h.who(ctx, f.ID)), func(r request) bool {
			text := strings.ToLower(r.ID + "\n" + r.Title + "\n" + r.Text)
			return r.Ended && !by.Ended || by.Step != "" && r.Step != by.Step || slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) })
		})
		return Answer{Page: "", Data: pick(own, perSearch, page, func(r request) OwnAnswer { return r.answer(false) })}, nil
	})
}

func (h *Pages) ownRequest(ctx context.Context, factory, id string, do func(r request) (Answer, error)) (Answer, error) {
	return h.read(ctx, factory, engine.RightFollow, func(f Factory, k *kept) (Answer, error) {
		it := k.item(id)
		if !it.RaisedBy(h.who(ctx, f.ID)) {
			return Answer{}, noStory
		}
		return do(k.requestOf(k.inFull(id)))
	})
}

func (h *Pages) ownText(ctx context.Context, factory, id, of string, from int) (Answer, error) {
	return h.ownRequest(ctx, factory, id, func(r request) (Answer, error) {
		texts := map[string]string{"text": r.Text, "title": r.Title, "became": r.Became}
		whole, ok := texts[of]
		if !ok {
			return Answer{}, noText
		}
		return partOf(cloud.StoryAt(id), whole, of, from)
	})
}

func (h *Pages) only(ctx context.Context, factory string) bool {
	a := h.source.Access(ctx, factory)
	return !a.May(engine.RightSee) && a.May(engine.RightFollow)
}
