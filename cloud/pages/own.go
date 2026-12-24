package pages

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

type Access struct {
	Name    string
	Rights  []string
	Members []staff.Member
	Out     map[string]bool
}

func (a Access) May(right string) bool { return slices.Contains(a.Rights, right) }

const noRoom = "no new request is taken now"

type request struct {
	ID    string
	Title string
	Text  string
	Step  string
	Asked time.Time
	Moved time.Time
	Ended bool

	Process bool
	Became  string
}

type OwnAnswer struct {
	Story string    `json:"story"`
	Title string    `json:"title,omitempty"`
	Step  string    `json:"step"`
	Asked time.Time `json:"asked"`
	Moved time.Time `json:"moved,omitzero"`
	Ended bool      `json:"ended,omitempty"`
	Text  string    `json:"text,omitempty"`
	More  more      `json:"more,omitempty"`

	Process bool   `json:"process,omitempty"`
	Became  string `json:"became,omitempty"`
}

type owned struct {
	page
	Requests []request
	Request  request
	Act      sent
}

func (k *kept) raisedBy(it *engine.Item, name string) bool {
	return it != nil && !it.IsTask() && it.Trial == nil && name != "" && (it.Raised.For == name || it.Raised.Kind == ledger.KindPerson && it.Raised.By == name)
}

func (k *kept) requestOf(it *engine.Item) request {
	return request{it.ID, cmp.Or(it.Title, it.ID), it.Text, it.Step, it.Raised.At, it.Entered, it.Ended, it.Process, engine.Became(k.state, it)}
}

func (k *kept) requests(name string) (own []request) {
	for _, id := range slices.Backward(k.state.Order) {
		if it := k.state.Items[id]; k.raisedBy(it, name) {
			own = append(own, k.requestOf(it))
		}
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
		s.Why = noRoom
	}
	if !k.raisedBy(k.state.Items[s.Item], name) {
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
		var body []byte
		_, err := h.read(r.Context(), r.PathValue("factory"), right, func(f Factory, k *kept) (Answer, error) {
			l := h.layout(r, "")
			l.Factory.Href, l.Factory.Label = Address(f.ID), f.Name
			o := &owned{page: page{Layout: l, kept: k, Name: f.Name, Base: Address(f.ID), applied: k.applied, state: k.state, settled: k.acts, access: h.source.Access(r.Context(), f.ID)}}
			title, err := fill(o, r, k, h.who(r.Context(), f.ID))
			if err != nil {
				return Answer{}, err
			}
			o.Layout.Title = title + " · " + f.Name
			body, err = render(template, o)
			return Answer{}, err
		})
		if err != nil {
			h.site.Fault(w, r, err)
			return
		}
		answer(w, r, body, tagOf(body))
	}
}

func ownList(o *owned, _ *http.Request, k *kept, name string) (string, error) {
	o.Requests = k.requests(name)
	return "Your requests", nil
}

func (h *Pages) ownStory(o *owned, r *http.Request, k *kept, name string) (string, error) {
	it := k.state.Items[r.PathValue("item")]
	if !k.raisedBy(it, name) {
		return "", ErrNotFound
	}
	acts, err := h.source.Acts(r.Context(), k.id, it.ID)
	if err != nil {
		return "", err
	}
	o.Request, o.acts = k.requestOf(it), acts
	if o.Account != nil {
		o.who, o.named = k.applied.Person(name)
	}
	return o.Request.Title, nil
}

func (h *Pages) ownAct(o *owned, r *http.Request, k *kept, name string) (string, error) {
	id := r.PathValue("act")
	if !cloud.ActID(id) {
		return "", ErrNotFound
	}
	acts, err := h.source.Acts(r.Context(), k.id, withBack(id)...)
	if err != nil {
		return "", err
	}
	if a, found := actOf(acts, id); !found || !ownAct(a, name) {
		return "", ErrNotFound
	}
	if later(acts, k.head) {
		if err := k.refresh(r.Context(), h.source, h.grow(k)); err != nil {
			return "", err
		}
		o.applied, o.state, o.settled = k.applied, k.state, k.acts
	}
	o.Content, o.acts = asked{id}, acts
	o.who, o.named = k.applied.Person(name)
	o.Act = o.Asked().plain(k, name)
	if o.Act.State == stateWaits {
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
	case cloud.ActNew, cloud.ActRequest:
		if !access.May(engine.RightAsk) {
			return lacks(engine.RightAsk)
		}
		return nil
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
			it := k.state.Items[a.About]
			if it == nil || it.Call == nil || it.Call.ID != a.For {
				return Answer{}, nil
			}
			if k.applied.MayReply(h.actors(ctx, k).person, it, it.Call) != nil {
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
		err := may(k.applied, h.actors(ctx, k).person, k.state.Items[a.About])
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
		return Answer{"", pick(own, perSearch, page, func(r request) OwnAnswer { return r.answer(false) })}, nil
	})
}

func (h *Pages) ownRequest(ctx context.Context, factory, id string, do func(r request) (Answer, error)) (Answer, error) {
	return h.read(ctx, factory, engine.RightFollow, func(f Factory, k *kept) (Answer, error) {
		it := k.state.Items[id]
		if !k.raisedBy(it, h.who(ctx, f.ID)) {
			return Answer{}, noStory
		}
		return do(k.requestOf(it))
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
