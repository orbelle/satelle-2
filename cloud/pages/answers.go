package pages

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	flat "github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	perList   = 5
	perDetail = 10
	perSearch = 20
	farthest  = 1_000_000

	sizeText   = 6000
	sizeReason = 300
	sizeTitle  = 200
	sizeBrief  = 160
	sizeName   = 60
	tagsShown  = 5
)

type Answer struct {
	Page   string
	Data   any
	Behind string
}

type List[T any] struct {
	Total  int    `json:"total"`
	Number int    `json:"number"`
	Next   int    `json:"next,omitempty"`
	Page   string `json:"page,omitempty"`
	Items  []T    `json:"items"`
}

type Rest struct {
	Of   string `json:"of"`
	From int    `json:"from"`
}

type more []Rest

type FactoryAnswer struct {
	Factory string `json:"factory"`
	Needs   *int   `json:"needs_a_person,omitempty"`
	Fault   string `json:"fault,omitempty"`
	Page    string `json:"page"`
}

type OverviewAnswer struct {
	Applied      string            `json:"applied,omitempty"`
	Intake       string            `json:"intake,omitempty"`
	Ready        int               `json:"ready_to_start"`
	Dependent    int               `json:"waiting_for_another_story"`
	Full         *FullAnswer       `json:"full,omitempty"`
	Next         List[NextAnswer]  `json:"finish_next"`
	Above        List[AboveAnswer] `json:"let_in_above_the_limit"`
	Runs         List[LineAnswer]  `json:"runs"`
	Waits        List[LineAnswer]  `json:"waits"`
	Person       List[LineAnswer]  `json:"needs_a_person"`
	Orchestrator List[LineAnswer]  `json:"for_the_orchestrator"`
	OnHold       List[LineAnswer]  `json:"on_hold"`
	Held         List[HeldAnswer]  `json:"held"`
	Wishes       List[WishAnswer]  `json:"messages_to_the_orchestrator"`
	Queues       List[QueueAnswer] `json:"queues"`
	Groups       List[GroupAnswer] `json:"groups"`
}

type FullAnswer struct {
	Step   string `json:"step"`
	Gate   string `json:"gate"`
	Reason string `json:"reason"`
	Waits  int    `json:"wait_for_room"`
	More   more   `json:"more,omitempty"`
}

type NextAnswer struct {
	Story   string    `json:"story"`
	Step    string    `json:"step"`
	Holds   int       `json:"holds_back"`
	Since   time.Time `json:"since,omitzero"`
	Stopped bool      `json:"stopped_or_needs_a_person,omitempty"`
	More    more      `json:"more,omitempty"`
}

type AboveAnswer struct {
	Story  string `json:"story"`
	Reason string `json:"reason"`
	More   more   `json:"more,omitempty"`
}

type LineAnswer struct {
	Story  string    `json:"story,omitempty"`
	Queue  string    `json:"queue,omitempty"`
	Title  string    `json:"title,omitempty"`
	Step   string    `json:"step,omitempty"`
	What   string    `json:"what"`
	Why    string    `json:"why,omitempty"`
	Since  time.Time `json:"since,omitzero"`
	Worker string    `json:"worker,omitempty"`
	Who    string    `json:"who,omitempty"`
	More   more      `json:"more,omitempty"`
}

type HeldAnswer struct {
	Story    string    `json:"story"`
	Title    string    `json:"title,omitempty"`
	Step     string    `json:"step"`
	By       string    `json:"raised_by"`
	Through  string    `json:"raised_through"`
	At       time.Time `json:"raised,omitzero"`
	Said     string    `json:"validation,omitempty"`
	Awaits   string    `json:"now"`
	Declined string    `json:"declined,omitempty"`
	More     more      `json:"more,omitempty"`
}

type WishAnswer struct {
	Number uint64    `json:"number"`
	Story  string    `json:"story"`
	Title  string    `json:"title,omitempty"`
	Step   string    `json:"step"`
	From   string    `json:"from"`
	Role   string    `json:"role,omitempty"`
	At     time.Time `json:"at,omitzero"`
	Text   string    `json:"text"`
	More   more      `json:"more,omitempty"`
}

type QueueAnswer struct {
	Queue   string `json:"queue"`
	What    string `json:"what"`
	Carries int    `json:"carries"`
	More    more   `json:"more,omitempty"`
}

type GroupAnswer struct {
	Group string `json:"group"`
	Items int    `json:"items"`
	Full  int    `json:"full,omitempty"`
	State string `json:"state"`
}

type StoriesAnswer struct {
	List[RowAnswer]
	Hidden int `json:"ended_and_not_listed"`
}

type RowAnswer struct {
	Story      string    `json:"story"`
	Title      string    `json:"title,omitempty"`
	Step       string    `json:"step"`
	Ended      bool      `json:"ended,omitempty"`
	Moved      time.Time `json:"moved,omitzero"`
	Workflow   string    `json:"workflow"`
	Category   string    `json:"category,omitempty"`
	Repository string    `json:"repository,omitempty"`
	Assignee   string    `json:"assignee,omitempty"`
	Tags       []string  `json:"tags,omitempty"`
	TagsTotal  int       `json:"tags_total,omitempty"`
	Carries    int       `json:"carries,omitempty"`
	Now        string    `json:"now,omitempty"`
	Outside    []string  `json:"words_from_outside,omitempty"`
	More       more      `json:"more,omitempty"`
}

type StoryAnswer struct {
	RowAnswer
	Text     string              `json:"text"`
	Last     string              `json:"last_move,omitempty"`
	Revision string              `json:"revision,omitempty"`
	Task     string              `json:"carried_by,omitempty"`
	Gates    List[GateAnswer]    `json:"gates"`
	Ledger   List[EventAnswer]   `json:"ledger"`
	Carried  List[CarriedAnswer] `json:"carried"`

	Moves     []MoveAnswer `json:"moves,omitempty"`
	MovesLeft int          `json:"moves_left_out,omitempty"`
	Asks      []AskAnswer  `json:"asks,omitempty"`
	ChangeFor uint64       `json:"change_for,omitempty"`
	NoChange  string       `json:"no_change,omitempty"`

	Code    *CodeAnswer `json:"handed_in,omitempty"`
	Process bool        `json:"process,omitempty"`
	Became  string      `json:"became,omitempty"`
}

type GateAnswer struct {
	Gate    string    `json:"gate"`
	Who     string    `json:"judged_by,omitempty"`
	Verdict string    `json:"verdict"`
	Reason  string    `json:"reason,omitempty"`
	At      time.Time `json:"at,omitzero"`
	More    more      `json:"more,omitempty"`
}

type EventAnswer struct {
	Event  uint64    `json:"event"`
	At     time.Time `json:"at,omitzero"`
	Actor  string    `json:"actor"`
	Did    string    `json:"did"`
	Reason string    `json:"reason,omitempty"`
	More   more      `json:"more,omitempty"`
}

type CarriedAnswer struct {
	Queue string `json:"queue,omitempty"`
	Story string `json:"story"`
	Title string `json:"title,omitempty"`
	More  more   `json:"more,omitempty"`
}

type ReleasesAnswer struct {
	Queues  List[QueueAnswer]   `json:"queues"`
	Carried List[CarriedAnswer] `json:"carried"`
	Tasks   List[RowAnswer]     `json:"tasks"`
}

type MachinesAnswer struct {
	Machines  List[MachineAnswer]  `json:"machines"`
	Agents    List[AgentAnswer]    `json:"agents"`
	Remotes   string               `json:"remotes,omitempty"`
	Schedules List[ScheduleAnswer] `json:"schedules"`
	More      more                 `json:"more,omitempty"`
}

type MachineAnswer struct {
	ID         int64     `json:"id"`
	Machine    string    `json:"machine"`
	Short      string    `json:"short,omitempty"`
	Role       string    `json:"role"`
	SignedIn   string    `json:"signed_in_as"`
	Program    string    `json:"program"`
	Differs    bool      `json:"differs_from_the_prime,omitempty"`
	Fault      string    `json:"fault,omitempty"`
	Load       string    `json:"load,omitempty"`
	Remote     string    `json:"remote,omitempty"`
	Seen       time.Time `json:"seen,omitzero"`
	Works      []string  `json:"works_on"`
	WorksTotal int       `json:"works_on_total"`
	More       more      `json:"more,omitempty"`

	still string
}

type AgentAnswer struct {
	Agent    string    `json:"agent"`
	Program  string    `json:"program"`
	Model    string    `json:"model"`
	Fallback string    `json:"stands_in,omitempty"`
	Machine  int64     `json:"machine"`
	State    string    `json:"state"`
	Until    time.Time `json:"until,omitzero"`
	Checked  time.Time `json:"checked,omitzero"`
	Reason   string    `json:"reason,omitempty"`
	More     more      `json:"more,omitempty"`
}

type TextAnswer struct {
	Of    string `json:"of"`
	From  int    `json:"from"`
	Bytes int    `json:"bytes"`
	Next  int    `json:"next,omitempty"`
	Text  string `json:"text"`
}

type Filter struct {
	Words      string
	Step       string
	Category   string
	Workflow   string
	Assignee   string
	Repository string
	Tags       []string
	Machine    string
	Ended      bool
}

func refuse(format string, args ...any) error {
	return cloud.Refuse(http.StatusBadRequest, format, args...)
}

func jsonSize(r rune) int {
	switch {
	case strings.ContainsRune("\"\\\b\f\n\r\t", r):
		return 2
	case r < ' ', r == '\u2028', r == '\u2029', r == utf8.RuneError:
		return 6
	}
	return utf8.RuneLen(r)
}

func fit(s string, size int) string {
	for i, r := range s {
		if size -= jsonSize(r); size < 0 {
			return s[:i]
		}
	}
	return s
}

func (m *more) cut(s string, size int, of string) string {
	short := fit(s, size)
	if len(short) < len(s) {
		*m = append(*m, Rest{of, len(short)})
	}
	return short
}

func (m *more) part(s string, size int, of string) string {
	short := fit(s, size)
	if len(short) < len(s) {
		m.all(of)
	}
	return short
}

func (m *more) all(of string) {
	if !slices.Contains(*m, Rest{Of: of}) {
		*m = append(*m, Rest{Of: of})
	}
}

func number(asked, total, size int) int {
	return min(max(asked, 1), max(1, (total+size-1)/size))
}

func outer(asked, size, whole int) string {
	return strconv.Itoa((min(max(asked, 1), farthest)-1)*size/whole + 1)
}

func listOf[A, B any](shown []A, total, skipped, size, asked int, show func(A) B) List[B] {
	l := List[B]{Total: total, Number: number(asked, total, size), Items: []B{}}
	if l.Number*size < total {
		l.Next = l.Number + 1
	}
	from := (l.Number-1)*size - skipped
	for _, one := range shown[from:min(from+size, len(shown))] {
		l.Items = append(l.Items, show(one))
	}
	return l
}

func pick[A, B any](all []A, size, asked int, show func(A) B) List[B] {
	return listOf(all, len(all), 0, size, asked, show)
}

func inside[A, B any](shown []A, p part, whole, size, asked int, show func(A) B) List[B] {
	return listOf(shown, p.Count, (p.Number-1)*whole, size, asked, show)
}

func (h *Pages) read(ctx context.Context, factory, right string, do func(f Factory, k *kept) (Answer, error)) (Answer, error) {
	f, err := h.find(ctx, factory, right)
	if err != nil {
		return Answer{}, err
	}
	return h.of(ctx, f, func(f Factory, k *kept) (Answer, error) {
		a, err := do(f, k)
		return a, cmp.Or(err, k.reader.err)
	})
}

func (h *Pages) of(ctx context.Context, f Factory, do func(f Factory, k *kept) (Answer, error)) (Answer, error) {
	k := h.begin(ctx, f)
	defer k.closes()
	if err := h.refresh(ctx, k); err != nil {
		return Answer{}, err
	}
	a, err := do(f, k)
	if errors.Is(k.broke, flat.ErrDamaged) {
		o := k.origin
		k.closes()
		return Answer{}, cmp.Or(o.MakeAgain(), errReading)
	}
	a.Behind, err = k.lags(), cmp.Or(err, k.broke)
	a.Page = h.site.Base + Address(f.ID) + a.Page
	return a, err
}

func (h *Pages) named(ctx context.Context, factory, story string, do func(f Factory, k *kept) (Answer, error)) (Answer, error) {
	return h.read(ctx, factory, engine.RightSee, func(f Factory, k *kept) (a Answer, err error) {
		if story == "" || k.worked(story) {
			if err := h.meets(ctx, k); err != nil {
				return Answer{}, err
			}
		}
		return do(f, k)
	})
}

func asking(ctx context.Context, item string, q url.Values) *http.Request {
	r, _ := http.NewRequestWithContext(ctx, http.MethodGet, "?"+q.Encode(), nil)
	r.SetPathValue("item", item)
	return r
}

func (h *Pages) Factories(ctx context.Context, page int) (Answer, error) {
	list, err := h.source.Factories(ctx)
	if err != nil {
		return Answer{}, err
	}
	of, err := h.numbers(ctx)
	if err != nil {
		return Answer{}, err
	}
	return Answer{Page: h.site.Base + Root, Data: pick(list, perDetail, page, func(f Factory) FactoryAnswer {
		if !h.source.Access(ctx, f.ID).May(engine.RightSee) {
			return FactoryAnswer{Factory: f.ID, Page: h.site.Base + Address(f.ID)}
		}
		n, a := of[f.ID], FactoryAnswer{Factory: f.ID, Page: h.site.Base + Address(f.ID)}
		switch {
		case n.Fault:
			a.Fault = "its ledger cannot be read now"
		case !n.Made:
			a.Fault = "it is being read"
		}
		a.Needs = &n.Needs
		return a
	})}, nil
}

func (k *kept) lineOf(l line) LineAnswer {
	a := LineAnswer{Story: l.Item, Since: l.Since.UTC()}
	if l.Item == "" {
		of := "queue " + l.Queue
		a.Queue = a.More.part(l.Queue, sizeName, of)
		a.What = a.More.cut(l.What, sizeBrief, of)
		return a
	}
	a.Title = a.More.cut(l.Title, sizeTitle, "title")
	a.Step = a.More.cut(l.Step, sizeName, facets[0].name())
	a.What = a.More.part(l.Says(), sizeBrief, "now")
	a.Worker = a.More.part(l.Worker, sizeName, "now")
	if l.Who != "" {
		a.Who = a.More.part(k.whoOf(l), sizeName, "now")
	}
	a.Why = a.More.cut(l.Why, sizeBrief, fmt.Sprintf("ask %d", l.Ask))
	return a
}

func heldOf(h engine.Held) HeldAnswer {
	a := HeldAnswer{Story: h.ID, Through: cloud.Means(h.Raised.Kind, h.Raised.Host), At: h.Raised.At.UTC()}
	a.Title = a.More.cut(h.Title, sizeTitle, "title")
	a.Step = a.More.cut(h.Step, sizeName, facets[0].name())
	a.By = a.More.part(h.Raised.By, sizeName, "held")
	a.Said = a.More.part(h.Said, sizeBrief, "held")
	a.Awaits = a.More.part(h.Awaits, sizeBrief, "held")
	a.Declined = a.More.part(h.Declined, sizeBrief, "held")
	return a
}

func wishOf(w engine.Unanswered) WishAnswer {
	of := fmt.Sprintf("event %d", w.ID)
	a := WishAnswer{Number: w.ID, Story: w.Item, At: w.At.UTC()}
	a.Title = a.More.cut(w.Title, sizeTitle, "title")
	a.Step = a.More.cut(w.Step, sizeName, facets[0].name())
	a.From = a.More.part(w.From, sizeName, of)
	a.Role = a.More.part(w.Role, sizeName, of)
	a.Text = a.More.part(w.Text, sizeReason, of)
	return a
}

func fullOf(f *engine.Full) *FullAnswer {
	if f == nil {
		return nil
	}
	a := FullAnswer{Waits: len(f.Waits)}
	a.Step = a.More.part(f.Step, sizeName, "full")
	a.Gate = a.More.part(f.Gate, sizeName, "full")
	a.Reason = a.More.part(f.Reason, sizeBrief, "full")
	return &a
}

func nextOf(b engine.Blocker) NextAnswer {
	a := NextAnswer{Story: b.ID, Holds: b.Holds, Since: b.Since.UTC(), Stopped: b.Stopped}
	a.Step = a.More.cut(b.Step, sizeName, facets[0].name())
	return a
}

func aboveOf(e engine.Above) AboveAnswer {
	a := AboveAnswer{Story: e.ID}
	a.Reason = a.More.cut(e.Reason, sizeBrief, "above")
	return a
}

func queueOf(l line) QueueAnswer {
	a := QueueAnswer{Carries: len(l.Carries)}
	of := "queue " + l.Queue
	a.Queue = a.More.part(l.Queue, sizeName, of)
	a.What = a.More.cut(l.What, sizeBrief, of)
	return a
}

func (h *Pages) Overview(ctx context.Context, factory string, runs, waits, person, held, queues, groups, orchestrator, hold, next, above, wishes int) (Answer, error) {
	return h.named(ctx, factory, "", func(f Factory, k *kept) (Answer, error) {
		o := OverviewAnswer{
			Applied:      k.status.Applied,
			Intake:       k.status.Intake,
			Ready:        k.status.Next.Ready,
			Dependent:    k.status.Next.Dependent,
			Full:         fullOf(k.status.Next.Full),
			Next:         pick(k.status.Next.Stories, perList, next, nextOf),
			Above:        pick(k.status.Next.Above, perList, above, aboveOf),
			Runs:         pick(k.status.Runs, perList, runs, k.lineOf),
			Waits:        pick(k.status.Waits, perList, waits, k.lineOf),
			Person:       pick(k.status.Person, perList, person, k.lineOf),
			Orchestrator: pick(k.status.Orchestrator, perList, orchestrator, k.lineOf),
			OnHold:       pick(k.status.OnHold, perList, hold, k.lineOf),
			Held:         pick(k.status.Held, perList, held, heldOf),
			Wishes:       pick(k.status.Wishes, perList, wishes, wishOf),
			Queues:       pick(k.status.Queues, perList, queues, queueOf),
			Groups: pick(k.status.Load, perList, groups, func(l load) GroupAnswer {
				return GroupAnswer{l.Group, l.Items, l.Full, l.State}
			}),
		}
		base := h.site.Base + Address(f.ID)
		o.Runs.Page = first(k, base, o.Runs.Number, k.status.Runs, line.key)
		o.Waits.Page = first(k, base, o.Waits.Number, k.status.Waits, line.key)
		o.Person.Page = first(k, base, o.Person.Number, k.status.Person, line.key)
		o.Orchestrator.Page = first(k, base, o.Orchestrator.Number, k.status.Orchestrator, line.key)
		o.OnHold.Page = first(k, base, o.OnHold.Number, k.status.OnHold, line.key)
		o.Held.Page = first(k, base, o.Held.Number, k.status.Held, func(h engine.Held) string { return h.ID })
		if o.Wishes.Total != 0 {
			o.Wishes.Page = base + cloud.StoryAt(k.status.Wishes[(o.Wishes.Number-1)*perList].Item)
		}
		o.Next.Page = first(k, base, o.Next.Number, k.status.Next.Stories, func(b engine.Blocker) string { return b.ID })
		o.Above.Page = first(k, base, o.Above.Number, k.status.Next.Above, func(a engine.Above) string { return a.ID })
		return Answer{Page: "", Data: o}, nil
	})
}

func (l line) key() string {
	if l.Item == "" {
		return queueKey(l.Queue)
	}
	return l.Item
}

func first[T any](k *kept, base string, number int, all []T, key func(T) string) string {
	if len(all) == 0 {
		return ""
	}
	return base + k.viewOf(key(all[(number-1)*perList]))
}

func (k *kept) nowOf(id string) string {
	var said []string
	for _, l := range k.now[id] {
		text := strings.TrimSuffix(l.Says()+": "+l.Why, ": ")
		if l.Who != "" {
			text += " (" + k.whoOf(l) + ", on " + k.called(l.Where) + ")"
		}
		said = append(said, text)
	}
	return strings.Join(said, "\n")
}

func (k *kept) rowOf(it *engine.Item) RowAnswer {
	a := RowAnswer{Story: it.ID, Ended: it.Ended, Moved: it.Entered.UTC(), Carries: len(it.Carries), TagsTotal: len(it.Tags)}
	a.Title = a.More.cut(it.Title, sizeTitle, "title")
	if it.TitleFromOutside() {
		a.Outside = append(a.Outside, "title")
	}
	for i, into := range []*string{&a.Step, &a.Category, &a.Workflow, &a.Assignee, &a.Repository} {
		*into = a.More.cut(strings.Join(facets[i].of(k, it), "\n"), sizeName, facets[i].name())
	}
	for _, tag := range it.Tags[:min(tagsShown, len(it.Tags))] {
		a.Tags = append(a.Tags, a.More.part(tag, sizeName, "tags"))
	}
	if len(it.Tags) > tagsShown {
		a.More.all("tags")
	}
	a.Now = a.More.cut(k.nowOf(it.ID), sizeBrief, "now")
	return a
}

func (f Filter) query() (url.Values, error) {
	q := url.Values{}
	picked := 0
	for i, values := range [][]string{{f.Step}, {f.Category}, {f.Workflow}, {f.Assignee}, {f.Repository}, f.Tags, {f.Machine}} {
		for _, value := range values {
			if len(value) > longest {
				return nil, refuse("A filter may hold %d bytes at most.", longest)
			}
			if value != "" {
				q.Add(facets[i].name(), value)
				picked++
			}
		}
	}
	if picked > most || len(f.Words) > longest {
		return nil, refuse("At most %d filters are taken, and words of %d bytes.", most, longest)
	}
	if f.Words != "" {
		q.Set("q", f.Words)
	}
	if f.Ended {
		q.Set("ended", "1")
	}
	return q, nil
}

func (k *kept) listed(ctx context.Context, q url.Values, size, asked int) (*list, List[RowAnswer]) {
	q.Set("page", outer(asked, size, rows))
	_, content, _ := stories(k, asking(ctx, "", q), "")
	l := content.(*list)
	return l, inside(l.items(), l.part, rows, size, asked, k.rowOf)
}

func (h *Pages) Stories(ctx context.Context, factory string, by Filter, page int) (Answer, error) {
	if h.only(ctx, factory) {
		return h.ownStories(ctx, factory, by, page)
	}
	return h.named(ctx, factory, "", func(_ Factory, k *kept) (Answer, error) {
		q, err := by.query()
		if err != nil {
			return Answer{}, err
		}
		q.Set(ofKind.name(), kindStory)
		l, shown := k.listed(ctx, q, perSearch, page)
		a := StoriesAnswer{List: shown}
		if !l.Ended {
			a.Hidden = l.Hidden
		}
		return Answer{Page: "stories" + l.To(l.Number), Data: a}, nil
	})
}

func (k *kept) carriedOf(queue, id string) CarriedAnswer {
	a := CarriedAnswer{Story: id}
	a.Queue = a.More.part(queue, sizeName, "queue "+queue)
	if it := k.item(id); it != nil {
		a.Title = a.More.cut(it.Title, sizeTitle, "title")
	}
	return a
}

func (h *Pages) Story(ctx context.Context, factory, id string, gates, events, carries int) (Answer, error) {
	if h.only(ctx, factory) {
		return h.ownRequest(ctx, factory, id, func(r request) (Answer, error) { return Answer{Page: cloud.StoryAt(id), Data: r.answer(true)}, nil })
	}
	return h.named(ctx, factory, id, func(_ Factory, k *kept) (Answer, error) {
		q := url.Values{"page": {outer(events, perDetail, rows)}, "carried": {outer(carries, perList, some)}}
		t, err := k.tell(ctx, id, q)
		if err != nil {
			return Answer{}, err
		}
		a := StoryAnswer{RowAnswer: k.rowOf(t.Item), Revision: t.Item.Revision.ID, Task: t.Item.Task, Code: k.handed(t.Item).answer()}
		a.Text = a.More.cut(t.Item.Text, sizeText, "text")
		if t.Item.TextFromOutside() {
			a.Outside = append(a.Outside, "text")
		}
		a.Last = a.More.cut(t.Last, sizeReason, "last")
		a.Process = t.Item.Process
		a.Became = a.More.cut(engine.Became(k.state, t.Item), sizeReason, "became")
		a.Gates = pick(t.Gates, perDetail, gates, func(g gate) GateAnswer {
			of := "gate " + g.Name
			a := GateAnswer{Verdict: g.Verdict, At: g.At.UTC()}
			a.Gate = a.More.part(g.Name, sizeName, of)
			a.Who = a.More.part(g.Who, sizeName, of)
			a.Reason = a.More.part(g.Reason, sizeReason, of)
			return a
		})
		a.Ledger = inside(t.Ledger, t.part, rows, perDetail, events, func(e entry) EventAnswer {
			of := fmt.Sprintf("event %d", e.Sequence)
			a := EventAnswer{Event: e.Sequence, At: e.At.UTC()}
			a.Actor = a.More.part(e.Actor, sizeName, of)
			a.Did = a.More.part(e.Did, sizeBrief, of)
			a.Reason = a.More.part(reasonOf(e.Event), sizeReason, of)
			return a
		})
		a.Carried = inside(t.Carries, t.Carried, some, perList, carries, func(c engine.Carried) CarriedAnswer { return k.carriedOf("", c.Item) })
		k.may(&a, t.Item, h.actors(ctx, k))
		return Answer{Page: cloud.StoryAt(id) + t.To(t.Number), Data: a}, nil
	})
}

func reasonOf(e ledger.Event) string {
	if _, text := wished(e); text != "" {
		return text
	}
	return read(e).Reason
}

func (k *kept) tell(ctx context.Context, id string, q url.Values) (told, error) {
	_, content, found := story(k, asking(ctx, id, q))
	if !found {
		return told{}, noStory
	}
	return content.(told), k.reader.err
}

func (h *Pages) Releases(ctx context.Context, factory string, queues, carries, tasks int) (Answer, error) {
	return h.named(ctx, factory, "", func(f Factory, k *kept) (Answer, error) {
		type held struct {
			queue, item string
			page        int
		}
		var all []held
		for _, line := range k.queues() {
			for i, c := range line.Carries {
				all = append(all, held{line.Queue, c.Item, i/some + 1})
			}
		}
		var a ReleasesAnswer
		a.Queues = pick(k.queues(), perList, queues, queueOf)
		a.Carried = pick(all, perList, carries, func(h held) CarriedAnswer { return k.carriedOf(h.queue, h.item) })
		done, shown := k.listed(ctx, url.Values{ofKind.name(): {kindTask}, "ended": {"1"}}, perList, tasks)
		a.Tasks = shown
		a.Tasks.Page = h.site.Base + Address(f.ID) + "stories" + done.To(done.Number)
		page := atStories
		if len(all) != 0 {
			first := all[(a.Carried.Number-1)*perList]
			page = viewAt(atQueues, first.queue) + "?carried=" + strconv.Itoa(first.page)
		} else if a.Queues.Total != 0 {
			page = viewAt(atQueues, k.queues()[(a.Queues.Number-1)*perList].Queue)
		}
		return Answer{Page: page, Data: a}, nil
	})
}

func lines(said ...string) string {
	return strings.Join(slices.DeleteFunc(said, func(s string) bool { return s == "" }), "\n")
}

func (m machine) role() string {
	switch {
	case m.ID == 0:
		return "remote"
	case m.Gone:
		return "gone"
	case m.Prime:
		return "orchestrator, does " + m.DoesNow()
	case m.Serves && m.Cannot() == "":
		return "does " + m.DoesNow()
	}
	return "stands by, does " + m.DoesNow()
}

func (m machine) signedInAs() string { return fmt.Sprintf("%s (%s)", m.Principal, m.Signed) }

func (m machine) fault() string {
	fault := m.Cannot()
	if fault != "" {
		fault = "cannot work: " + fault
	}
	return lines(fault, m.Program.Unread, m.Program.Stays)
}

func (m machine) load() string {
	if l := m.Load(); l != nil {
		return lines(l.Takes(), l.Measured())
	}
	return ""
}

func (m machine) remote() string {
	r := m.Remote
	if r == nil {
		return ""
	}
	return fmt.Sprintf("remote %s of %s %s, started %s by %s, runs for %s: %s", r.ID, r.Name, r.Says(), r.Started.UTC().Format(time.RFC3339), r.By, r.Ran(time.Now()), r.Reason)
}

func (m machine) of() string {
	if m.ID == 0 {
		return "machine " + m.Remote.ID
	}
	return fmt.Sprintf("machine %d", m.ID)
}

func (m machine) key() string { return strings.Replace(m.of(), " ", "-", 1) }

func (m machine) whole() string {
	if m.ID == 0 {
		return lines(m.Called, m.role(), m.remote())
	}
	short := ""
	if m.Short != m.Called {
		short = "short name " + m.Short
	}
	said := []string{m.Called, short, m.role(), m.signedInAs(), m.Program.Program, m.fault(), m.load(), m.remote()}
	for _, run := range m.Runs {
		said = append(said, "works on "+run.Item)
	}
	return lines(said...)
}

type stateOn struct {
	query.Agent
	host int64
	on   cloud.Agent
}

func statesOf(hosts []cloud.Host, now time.Time) (all []stateOn) {
	for _, a := range query.Agents(hosts, now) {
		for i, on := range a.On {
			all = append(all, stateOn{a, hosts[i].ID, on})
		}
	}
	return all
}

func (s stateOn) of() string { return fmt.Sprintf("agent %s %d", s.Name, s.host) }

func (h *Pages) Machines(ctx context.Context, factory string, page, agents, schedules int) (Answer, error) {
	return h.named(ctx, factory, "", func(f Factory, k *kept) (Answer, error) {
		a := MachinesAnswer{
			Machines: pick(machines(k.hosts, k.status.Runs, k.state), perList, page, func(m machine) MachineAnswer {
				of := m.of()
				a := MachineAnswer{ID: m.ID, Role: m.role(), Differs: m.Program.Differs, Seen: m.Seen.UTC(), Works: []string{}, WorksTotal: len(m.Runs)}
				a.Remote = a.More.part(m.remote(), sizeReason, of)
				if r := m.Remote; r != nil {
					a.still = lines(r.ID, r.Name, r.Says(), r.By, r.Reason)
				}
				if m.ID == 0 {
					a.Machine = m.Called
					return a
				}
				a.Machine = a.More.part(m.Host.Machine, sizeName, of)
				a.Short = a.More.part(m.Short, sizeName, of)
				a.SignedIn = a.More.part(m.signedInAs(), sizeName, of)
				a.Program = a.More.part(m.Program.Program, sizeName, of)
				a.Fault = a.More.part(m.fault(), sizeReason, of)
				a.Load = a.More.part(m.load(), sizeBrief, of)
				for _, run := range m.Runs[:min(perList, len(m.Runs))] {
					a.Works = append(a.Works, run.Item)
				}
				if len(m.Runs) > perList {
					a.More.all(of)
				}
				return a
			}),
			Agents: pick(statesOf(k.hosts, time.Now()), perList, agents, func(s stateOn) AgentAnswer {
				a := AgentAnswer{Machine: s.host, State: s.on.State, Until: s.on.Until.UTC(), Checked: s.on.Checked.UTC()}
				a.Agent = a.More.part(s.Name, sizeName, s.of())
				a.Program = a.More.part(s.Program, sizeName, s.of())
				a.Model = a.More.part(s.Model, sizeName, s.of())
				a.Fallback = a.More.part(s.Fallback, sizeName, s.of())
				a.Reason = a.More.part(s.on.Reason, sizeBrief, s.of())
				return a
			}),
		}
		a.Schedules = pick(k.schedules(), perList, schedules, k.scheduleOf)
		a.Schedules.Page = h.site.Base + Address(f.ID) + atTasks
		a.Agents.Page = h.site.Base + Address(f.ID) + atAgents
		a.Remotes = a.More.part(k.remotes(), sizeReason, cloud.Remotes)
		return Answer{Page: atMachines, Data: a}, nil
	})
}

func (k *kept) remotes() string {
	var said []string
	if k.state.Off {
		said = append(said, "remotes are switched off")
	}
	for _, r := range k.applied.RemoteStandings(k.state) {
		said = append(said, r.String())
	}
	return lines(said...)
}

func (h *Pages) Text(ctx context.Context, factory, id, of string, from int) (Answer, error) {
	if h.only(ctx, factory) {
		return h.ownText(ctx, factory, id, of, from)
	}
	story := id
	switch kind, _, _ := strings.Cut(of, " "); kind {
	case "event", "machine", "agent":
		story = ""
	}
	return h.named(ctx, factory, story, func(f Factory, k *kept) (Answer, error) {
		page, whole, err := k.whole(ctx, id, of)
		if err != nil {
			return Answer{}, err
		}
		return partOf(page, whole, of, from)
	})
}

var (
	noStory = cloud.Refuse(http.StatusNotFound, "There is no such story in this factory.")
	noText  = refuse("There is no such text. Ask for one that an answer names under more.")
)

func partOf(page, whole, of string, from int) (Answer, error) {
	if from < 0 || from > len(whole) || from < len(whole) && !utf8.RuneStart(whole[from]) {
		return Answer{}, refuse("No character of this text begins at byte %d. It has %d bytes, and each answer names the next one to ask from.", from, len(whole))
	}
	a := TextAnswer{Of: of, From: from, Bytes: len(whole), Text: fit(whole[from:], sizeText)}
	if next := from + len(a.Text); next < len(whole) {
		a.Next = next
	}
	return Answer{Page: page, Data: a}, nil
}

func (k *kept) whole(ctx context.Context, id, of string) (page, text string, err error) {
	missing := noText
	kind, name, _ := strings.Cut(of, " ")
	switch kind + " " {
	case "queue ":
		if i := slices.IndexFunc(k.queues(), func(l line) bool { return l.Queue == name }); i >= 0 {
			return viewAt(atQueues, name), k.queues()[i].What, nil
		}
		return "", "", missing
	case cloud.Remotes + " ":
		if said := k.remotes(); said != "" {
			return atMachines, said, nil
		}
		return "", "", missing
	case "full ":
		if full := k.status.Next.Full; full != nil {
			return atMachines, lines(full.Step, full.Gate, full.Reason), nil
		}
		return "", "", missing
	case "machine ", "agent ":
		for _, m := range machines(k.hosts, k.status.Runs, k.state) {
			if of == m.of() {
				return viewAt(atMachines, m.key()), m.whole(), nil
			}
		}
		for _, s := range statesOf(k.hosts, time.Now()) {
			if of == s.of() {
				return viewAt(atAgents, agentKey(s.Name)), lines(s.Name, s.Program, s.Model, s.Fallback, s.on.State, s.on.Reason), nil
			}
		}
		return "", "", missing
	}
	t, err := k.tell(ctx, id, url.Values{})
	if err != nil {
		return "", "", err
	}
	page = cloud.StoryAt(id)
	it := t.Item
	switch of {
	case "text":
		return page, it.Text, nil
	case "title":
		return page, it.Title, nil
	case "tags":
		return page, strings.Join(it.Tags, "\n"), nil
	case "last":
		return page, t.Last, nil
	case "became":
		return page, engine.Became(k.state, it), nil
	case "above":
		if t.Item.Above != nil {
			return page, t.Item.Above.Reason, nil
		}
	case "now":
		return page, k.nowOf(id), nil
	case "held":
		for _, h := range k.status.Held {
			if h.ID == id {
				return page, lines("raised by "+h.Raised.By, h.Said, h.Awaits, h.Declined), nil
			}
		}
	}
	for _, f := range facets {
		if of == f.name() {
			return page, strings.Join(f.of(k, it), "\n"), nil
		}
	}
	switch kind + " " {
	case "gate ":
		for _, g := range t.Gates {
			if g.Name == name {
				return page, lines(g.Reason, "judged by "+g.Who), nil
			}
		}
	case "ask ":
		for _, l := range t.Person {
			if name == strconv.FormatUint(l.Ask, 10) {
				return page, l.Why, nil
			}
		}
	case "event ":
		number, _ := strconv.ParseUint(name, 10, 64)
		if e := k.event(id, number); e.Sequence != 0 || k.reader.err != nil {
			return page + "?event=" + name + "#ledger", k.eventText(e), k.reader.err
		}
	}
	return "", "", missing
}

func (k *kept) eventText(e ledger.Event) string {
	return fmt.Sprintf("%s by %s on %s\n%s", e.Operation, e.Actor, k.called(e.Host), e.Evidence)
}
