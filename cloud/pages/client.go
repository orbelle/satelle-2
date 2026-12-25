package pages

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	sizeList  = 6000
	sizeMoves = 3000
	sizeAsks  = 1000
	sizeWays  = 300
	flows     = 10
)

var errAct = cloud.Refuse(http.StatusBadRequest, "This act is not whole, and nothing was sent. The answer about the story gives the number that for asks, an answer is yes or no, what is required may not be empty, and no text may hold a zero byte.")

type ActAnswer struct {
	Act      string    `json:"act"`
	What     string    `json:"what"`
	By       string    `json:"by"`
	Proposed string    `json:"proposed_by,omitempty"`
	Sent     time.Time `json:"sent"`
	State    string    `json:"state"`
	Reason   string    `json:"reason,omitempty"`
	Story    string    `json:"story,omitempty"`
	Page     string    `json:"story_page,omitempty"`
	Note     string    `json:"note,omitempty"`
}

type MoveAnswer struct {
	To     string   `json:"to"`
	At     []string `json:"at,omitempty"`
	For    uint64   `json:"for"`
	Person bool     `json:"only_the_person,omitempty"`
}

type AskAnswer struct {
	Gate   string `json:"gate"`
	Of     string `json:"of"`
	For    uint64 `json:"for"`
	Person bool   `json:"only_the_person,omitempty"`
}

type FormAnswer struct {
	Repositories List[string]   `json:"repositories"`
	Categories   List[string]   `json:"categories"`
	Tags         List[string]   `json:"tags"`
	First        []FirstAnswer  `json:"first_gates"`
	Example      *ExampleAnswer `json:"example,omitempty"`
	Note         string         `json:"note,omitempty"`
}

type FirstAnswer struct {
	Workflow string   `json:"workflow"`
	Step     string   `json:"step"`
	Gates    []string `json:"gates"`
}

type ExampleAnswer struct {
	Story      string   `json:"story"`
	Title      string   `json:"title"`
	Text       string   `json:"text"`
	Category   string   `json:"category,omitempty"`
	Tags       []string `json:"tags,omitempty"`
	Repository string   `json:"repository,omitempty"`
	More       more     `json:"more,omitempty"`
}

type actors struct {
	client, person engine.Actor
	named          bool
}

func (h *Pages) actors(ctx context.Context, k *kept) (by actors) {
	client, person := h.source.Who(ctx, k.id)
	by.client = engine.Client(client, person)
	by.person, by.named = k.applied.Person(person)
	return by
}

func (by actors) works(k *kept, it *engine.Item) bool {
	return by.named && k.applied.MayWork(by.person, it) == nil
}

func (k *kept) alone(a cloud.Act, by actors) bool {
	it := k.state.Items[a.About]
	may := func(who engine.Actor) bool {
		switch a.What {
		case cloud.ActMove:
			return it != nil && it.EnteredBy == a.For && slices.ContainsFunc(engine.Routes(k.applied, k.state, it.ID, who), func(w engine.Way) bool { return w.To == a.To })
		case cloud.ActAnswer:
			return it != nil && slices.ContainsFunc(engine.Asks(k.applied, it, who), func(open engine.Attempt) bool { return open.Event() == a.For })
		case cloud.ActStart:
			return slices.ContainsFunc(slices.Concat(k.status.Person, k.status.Early), func(l line) bool {
				return l.Item == "" && l.Queue == a.About && engine.MayStart(k.applied, l.due, who)
			})
		}
		return false
	}
	return by.works(k, it) && may(by.person) && !may(by.client)
}

func (k *kept) may(a *StoryAnswer, it *engine.Item, by actors) {
	if !by.works(k, it) {
		return
	}
	own := engine.Routes(k.applied, k.state, it.ID, by.client)
	size := sizeMoves
	for _, w := range engine.Routes(k.applied, k.state, it.ID, by.person) {
		m := MoveAnswer{To: w.To, For: it.EnteredBy}
		m.At, _ = fitting(w.At, sizeWays)
		m.Person = !slices.ContainsFunc(own, func(o engine.Way) bool { return o.To == w.To })
		if size -= width(w.To) + sizeWays/4; size < 0 {
			a.MovesLeft++
			continue
		}
		a.Moves = append(a.Moves, m)
	}
	if it.Ended {
		return
	}
	size = sizeAsks
	for _, open := range engine.Asks(k.applied, it, by.person) {
		if size -= width(open.Gate) + width(open.Person); size >= 0 {
			a.Asks = append(a.Asks, AskAnswer{open.Gate, open.Person, open.Event(), len(engine.Asks(k.applied, it, by.client)) == 0})
		}
	}
	if err := engine.Rewordable(k.applied, k.state, it.ID, by.person); err != nil {
		a.NoChange = fit(err.Error(), sizeReason)
		return
	}
	a.ChangeFor = it.Said()
}

func width(s string) (size int) {
	for _, r := range s {
		size += jsonSize(r)
	}
	return size + len(`"",`)
}

func fitting(all []string, size int) (shown []string, left int) {
	for _, one := range all {
		if size -= width(one); size < 0 {
			return shown, len(all) - len(shown)
		}
		shown = append(shown, one)
	}
	return shown, 0
}

func (h *Pages) Ask(ctx context.Context, factory string, a cloud.Act) (Answer, error) {
	a.Reason = strings.TrimSpace(a.Reason)
	if a.Story != nil && a.What != cloud.ActRequest {
		story := tidy(*a.Story)
		a.Story = &story
	}
	if !a.Whole() {
		return Answer{}, errAct
	}
	if _, err := h.find(ctx, factory, anyRight); err != nil {
		return Answer{}, err
	}
	if err := h.judge(ctx, factory, a); err != nil {
		return Answer{}, err
	}
	return h.read(ctx, factory, anyRight, func(f Factory, k *kept) (Answer, error) {
		if a.What == cloud.ActRequest && !k.applied.TakesRequests() {
			return Answer{}, cloud.Refuse(http.StatusBadRequest, "Nothing was sent: %v.", engine.NoRequests)
		}
		if a.Process {
			if err := k.applied.MayAskProcess((*engine.Code)(a.Code)); err != nil {
				return Answer{}, cloud.Refuse(http.StatusBadRequest, "Nothing was sent: %v.", err)
			}
		}
		if a.Code != nil {
			if err := k.applied.TakesCode(engine.Code(*a.Code)); err != nil {
				return Answer{}, cloud.Refuse(http.StatusBadRequest, "Nothing was sent: %v.", err)
			}
		}
		if err := h.source.SendFor(ctx, f.ID, a, k.alone(a, h.actors(ctx, k))); err != nil {
			return Answer{}, err
		}
		return h.became(ctx, f, k, a.ID)
	})
}

func (h *Pages) Act(ctx context.Context, factory, id string) (Answer, error) {
	right := engine.RightFollow
	if h.source.Access(ctx, factory).May(engine.RightAsk) {
		right = engine.RightAsk
	}
	return h.read(ctx, factory, right, func(f Factory, k *kept) (Answer, error) { return h.became(ctx, f, k, id) })
}

func (h *Pages) Retract(ctx context.Context, factory, id string) (Answer, error) {
	return h.read(ctx, factory, engine.RightAsk, func(f Factory, k *kept) (Answer, error) {
		if err := h.source.TakeBackFor(ctx, f.ID, id); err != nil {
			return Answer{}, err
		}
		return h.became(ctx, f, k, id)
	})
}

func (h *Pages) became(ctx context.Context, f Factory, k *kept, id string) (Answer, error) {
	var acts []cloud.Act
	var err error
	if cloud.ActID(id) {
		acts, err = h.source.Acts(ctx, f.ID, withBack(id)...)
	}
	if err != nil {
		return Answer{}, err
	}
	sees, name := h.source.Access(ctx, f.ID).May(engine.RightSee), h.who(ctx, f.ID)
	act, found := actOf(acts, id)
	if !found || !sees && !ownAct(act, name) {
		return Answer{}, cloud.Refuse(http.StatusNotFound, "There is no such act in this factory.")
	}
	if later(acts, k.head) {
		if err := k.refresh(ctx, h.source, h.grow(k)); err != nil {
			return Answer{}, err
		}
	}
	hosts, err := h.source.Hosts(ctx, f.ID)
	if err != nil {
		return Answer{}, err
	}
	p := page{kept: k, Base: Address(f.ID), Hosts: hosts, applied: k.applied, state: k.state, settled: k.acts, acts: acts}
	became := p.sent(act)
	if !sees {
		became = became.plain(k, name)
	}
	a := became.told()
	if a.Story != "" {
		a.Page = h.site.Base + p.Story(a.Story)
	}
	return Answer{"acts/" + url.PathEscape(id), a}, nil
}

func (s sent) told() ActAnswer {
	a := ActAnswer{Act: s.ID, What: fit(s.Says(), sizeTitle), By: s.By, Sent: s.Made.UTC(), Story: s.Item, Reason: fit(s.Why, sizeText)}
	if !s.Waiting() {
		a.Proposed = s.Proposed
	}
	switch s.State {
	case stateRefused:
		a.State = "refused"
	case stateBack:
		a.State = "taken back"
	case stateMade, stateStands:
		a.State = "carried out"
	case statePerson:
		a.State = "waits for the person"
		a.Note = "Only a person may do this. Give them the address under page: what you proposed is filled in there, and they confirm or decline it."
		if s.What == cloud.ActMove {
			a.Note = "Only a person may do this, and no page moves a story. Give them the address under page: it shows what you proposed, and they can decline it there. To do it, they run satelle move at a terminal."
		}
	default:
		a.State = "waits for a machine"
		a.Note = "It is sent. Read this act by its ID to learn what became of it."
		if s.Back {
			a.State = "is being taken back"
		}
		switch {
		case s.Beyond:
			a.Note = "It is sent, and no machine is prime now. It waits until one is."
		case s.Person != "" && !s.Handed && time.Since(s.Made) > cloud.LeaseLife:
			a.Note = "It is sent, and the prime has not taken it. The satelle that it runs may be too old for acts of AI clients, and then that machine has to be updated."
		}
	}
	return a
}

func (h *Pages) Form(ctx context.Context, factory string) (Answer, error) {
	sees := h.source.Access(ctx, factory).May(engine.RightSee)
	right := engine.RightAsk
	if sees {
		right = engine.RightSee
	}
	return h.read(ctx, factory, right, func(_ Factory, k *kept) (Answer, error) {
		offers := k.known
		if !sees {
			offers = k.settings()
		}
		a := FormAnswer{Repositories: known(offers.Repositories), Categories: known(offers.Categories), Tags: known(offers.Tags), First: []FirstAnswer{}}
		set := k.applied.Sets[k.applied.Current]
		if set == nil {
			a.Note = "No workflow is applied in this factory, so it takes no story."
			return Answer{"", a}, nil
		}
		names := []string{}
		for _, r := range set.Rules.Rule {
			names = append(names, r.Workflow)
		}
		for i, name := range append(names, set.Rules.Default) {
			if flow, ok := set.Workflows[name]; ok && !slices.Contains(names[:i], name) && len(a.First) < flows {
				gates, _ := fitting(slices.Concat(flow.Steps[flow.Start].Gates...), sizeWays)
				a.First = append(a.First, FirstAnswer{name, flow.Start, append([]string{}, gates...)})
			}
		}
		if !sees {
			return Answer{"", a}, nil
		}
		if a.Example = k.example(set); a.Example == nil {
			a.Note = "No story of this factory has passed its first gates as they are now, so there is no example."
		}
		return Answer{atStories, a}, nil
	})
}

func known(all []string) List[string] {
	shown, _ := fitting(all, sizeList)
	return List[string]{Total: len(all), Number: 1, Items: append([]string{}, shown...)}
}

func (k *kept) example(set *engine.Set) *ExampleAnswer {
	for _, id := range slices.Backward(k.state.Order) {
		it := k.state.Items[id]
		if it.IsTask() || set.Choose(it.Category, it.Tags, it.Repository) != it.Workflow || !k.passed(it, set) {
			continue
		}
		a := &ExampleAnswer{Story: id, Category: it.Category, Repository: it.Repository}
		a.Title = a.More.cut(it.Title, sizeTitle, "title")
		a.Text = a.More.cut(it.Text, sizeText, "text")
		var left int
		if a.Tags, left = fitting(it.Tags, sizeReason); left != 0 {
			a.More.all("tags")
		}
		return a
	}
	return nil
}

func (k *kept) passed(it *engine.Item, set *engine.Set) bool {
	flow := set.Workflows[it.Workflow]
	start := flow.Steps[flow.Start]
	gates := slices.Concat(start.Gates...)
	verdicts := map[string]map[int]string{}
	return slices.ContainsFunc(k.log[it.ID], func(e ledger.Event) bool {
		if e.Sequence <= it.Worded || e.Station != flow.Start {
			return false
		}
		s := read(e)
		switch e.Operation {
		case engine.OpFinished, engine.OpSkipped, engine.OpStood:
			if e.Operation == engine.OpSkipped {
				s.Verdict = string(engine.Skipped)
			}
			if e.Operation == engine.OpStood {
				s.Verdict = string(engine.Passed)
			}
			if verdicts[s.Gate] == nil {
				verdicts[s.Gate] = map[int]string{}
			}
			verdicts[s.Gate][s.Part] = s.Verdict
			return false
		case engine.OpMoved:
		default:
			return false
		}
		then := k.applied.Sets[s.Version]
		if then == nil || then.Workflows[it.Workflow].Start != flow.Start || !reflect.DeepEqual(then.Workflows[it.Workflow].Steps[flow.Start], start) {
			return false
		}
		to := flow.Steps[s.To]
		let := start.Pass == "" && !to.End && !to.Park && !slices.ContainsFunc(gates, func(gate string) bool {
			said := slices.Collect(maps.Values(verdicts[gate]))
			return len(said) == 0 || slices.ContainsFunc(said, func(v string) bool { return v != string(engine.Passed) && v != string(engine.Skipped) })
		})
		return (s.Cause == engine.CausePass || let) && !slices.ContainsFunc(gates, func(gate string) bool { return !reflect.DeepEqual(then.Gates[gate], set.Gates[gate]) })
	})
}
