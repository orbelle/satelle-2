package pages

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type trouble struct {
	engine.Trouble
	since uint64
	turns []turned
	whole bool
	ended time.Time
}

type turned struct {
	says  string
	at    time.Time
	turns bool
}

func (k *kept) troubleOf(id uint64) *trouble {
	if t := k.troubles[id]; t != nil && t.whole {
		return t
	}
	events, err := k.live.TroubleEvents(id)
	k.fails(err)
	var t *trouble
	k.fails(engine.OrdealBy(events, func(e ledger.Event, now engine.Ordeal) {
		if t == nil {
			t = &trouble{Trouble: now.Trouble, since: e.Sequence, whole: true}
			return
		}
		t.follow(e, now)
	}))
	if t != nil {
		k.troubles[id] = t
	}
	return t
}

func (t *trouble) follow(e ledger.Event, now engine.Ordeal) {
	by := e.Actor
	if e.ActorKind == ledger.KindAgent {
		by = "the orchestrator, " + by
	}
	did := func(says string) {
		t.turns = append(t.turns, turned{says: strings.TrimSuffix(says, ": "), at: moment(e)})
	}
	var act engine.TroubleAct
	json.Unmarshal([]byte(e.Evidence), &act)
	switch e.Operation {
	case engine.OpTroubleResolved:
		switch {
		case act.Until.IsZero():
			did(by + " resolved it: " + act.Reason)
		case act.Passes:
			did(by + " answered that it still waits until " + utc(act.Until) + ", and it went to the operator: " + act.Reason)
		default:
			did(by + " answered that it still waits until " + utc(act.Until) + ": " + act.Reason)
		}
	case engine.OpTroubleAsked:
		if act.Call != nil {
			did(by + " put a question to the operator: " + act.Call.Title)
		}
	case engine.OpTroubleAnswered:
		did(by + " answered " + act.Replied().Says() + ": " + act.Note)
	}
	if t.ended = now.Over; !t.ended.IsZero() {
		t.Call = nil
		return
	}
	was := t.Kind
	if t.Trouble = now.Trouble; t.Kind != was {
		t.since = e.Sequence
		t.turns = append(t.turns, turned{"became a " + t.Kind, moment(e), true})
	}
}

func (k *kept) clears(t *trouble) bool {
	return t.Kind == engine.KindLimit && !t.Passed() && slices.Contains(k.cleared, t.since)
}

func (k *kept) turnedInto(issue string, began time.Time) string {
	all, err := k.live.TroublesSince(began)
	k.fails(err)
	for _, t := range all {
		if query.Was(issue, t.Trouble) {
			return demandAt(t.ID)
		}
	}
	return ""
}

func demandAt(id uint64) string { return viewAt(atActions, strconv.FormatUint(id, 10)) }

func troubleKey(id uint64) string { return fmt.Sprintf("%s-%d", kindTrouble, id) }

func (k *kept) demands() folder {
	f := *k.view(engine.InActions)
	f.entries = slices.Clone(f.entries)
	silent := query.Unanswered(k.hosts)
	for i := range silent {
		f.entries = append(f.entries, placed{kind: f.kind, silent: &silent[i]})
	}
	for _, t := range k.stops {
		if !t.Asked() && slices.ContainsFunc(silent, func(i query.Issue) bool { return query.Was(i.Key, t) }) {
			continue
		}
		e := placed{kind: f.kind, trouble: k.troubles[t.ID]}
		if k.clears(e.trouble) {
			f.cleared = append(f.cleared, e)
			continue
		}
		f.entries = append(f.entries, e)
	}
	place := func(e placed) int {
		switch {
		case k.turn(e) == engine.Operator:
			return 0
		case e.trouble == nil:
			return 2
		case e.trouble.Kind == engine.KindBlocker:
			return 1
		}
		return 3
	}
	slices.SortStableFunc(f.entries, func(a, b placed) int { return place(a) - place(b) })
	return f
}

func (k *kept) demanded(q url.Values, answers bool) folder {
	f := k.demands()
	if answers {
		for i, a := range k.backs {
			f.quiet = append(f.quiet, placed{it: k.item(a.About), answer: &k.backs[i]})
		}
	}
	if q.Get("cleared") != "" {
		f.quiet = append(f.quiet, f.cleared...)
	}
	return f
}

func mender(who string) string {
	if who == engine.ForPerson {
		return engine.Operator
	}
	return who
}

func (p page) held(e placed) row {
	id, state, who, title, since := cell{}, "", "", "", time.Time{}
	if i := e.silent; i != nil {
		id, state = cell{Href: p.link(p.kept.viewAt(e)), Text: i.On[0].Number()}, i.Trouble
		who, title, since = i.For, i.Name+": "+i.Follows, i.Since
	} else {
		t := e.trouble
		id, state = cell{ID: fmt.Sprint(t.ID)}, t.Kind
		who, title, since = t.Whose(), t.Title, t.Since
	}
	r := p.row(id, e.key(), p.kept.viewAt(e), title)
	r.Stands, r.Updated = stands(plain(chip{Text: state}), [][]chip{named(mender(who))}), p.age(since)
	if e.trouble != nil && p.kept.clears(e.trouble) {
		r.Quiet = true
		r.cues(cleared)
	}
	return r
}

func (h *Pages) demand(w http.ResponseWriter, r *http.Request) {
	if _, err := strconv.ParseUint(r.PathValue("item"), 10, 64); err == nil {
		h.page("item", troubleView)(w, r)
		return
	}
	h.page("asking", asks)(w, r)
}

func troubleView(k *kept, r *http.Request) (string, any, bool) {
	id, _ := strconv.ParseUint(r.PathValue("item"), 10, 64)
	t := k.troubleOf(id)
	if t == nil {
		return "", nil, false
	}
	return t.Title, thing{kind: kindTrouble, name: fmt.Sprint(id), key: troubleKey(id), at: atActions, title: t.Title}, true
}

func (p page) showTrouble(v *item, t *trouble) {
	if v.Near = t.Since; t.Asked() {
		v.Actions = []*action{p.askedAbout(t.Trouble)}
	}
	wrong, mends := query.Says(t.Trouble, p.Hosts)
	if v.Says = wrong; t.ended.IsZero() {
		v.Says += " " + mends
	}
	machines := field{Label: "Machines"}
	for _, name := range t.Machines {
		at := point{Text: cloud.Called(name, p.Hosts)}
		if h, ok := cloud.Recorded(name); ok && slices.ContainsFunc(p.Hosts, func(o cloud.Host) bool { return o.ID == h.ID }) {
			at.Href = p.Base + viewAt(atMachines, fmt.Sprintf("%s-%d", kindMachine, h.ID))
		}
		machines.List = append(machines.List, at)
	}
	queue := field{Label: "Queue"}
	if t.Queue != "" {
		queue.List = []point{{Href: p.Base + viewAt(atQueues, t.Queue), Text: t.Queue}}
	}
	done, turns := field{Label: "What was done"}, field{Label: "Since then"}
	for _, o := range t.turns {
		to := &done
		if o.turns {
			to = &turns
		}
		to.List = append(to.List, point{Text: o.says, Note: utc(o.at)})
	}
	if len(done.List) == 0 {
		done.Text = "Nobody has looked at it yet."
		if !t.ended.IsZero() {
			done.Text = "It ended before anybody looked at it."
		}
	}
	v.Fields = filledIn(whyOf(t.Trouble, p.Hosts), mendsOf(t.Trouble), raisedBy(t.Trouble), machines, p.titled("Stories", t.Stories()), done, turns, questionOf(t.Trouble),
		field{Label: "Kind", Text: t.Kind}, field{Label: "Who", Names: [][]chip{named(mender(t.Whose()))}}, field{Label: "What follows", Text: t.Follows},
		field{Label: "Since", At: t.Since}, field{Label: "Until", At: t.Until}, queue, field{Label: "ID", Copy: fmt.Sprint(t.ID)}, field{Label: "Ended", At: t.ended})
	if !t.ended.IsZero() {
		v.Over = "This action is over, since " + utc(t.ended) + "."
		return
	}
	if p.kept.clears(t) {
		return
	}
	if p.query.Has("stays") {
		v.Over = "This action stays: it became a blocker after the page was shown."
		if t.Asked() {
			v.Over = "This action stays: the operator was asked about it after the page was shown."
		} else if t.Passed() {
			v.Over = "This action stays: it went to the operator after the page was shown."
		}
	}
	if t.Kind == engine.KindLimit && !t.Passed() && p.Account != nil {
		v.Deeds = []deed{{Action: p.Base + demandAt(t.ID) + "/clear", Token: p.Account.Form, Fields: []chip{{Name: "event", Value: fmt.Sprint(t.since)}},
			Button: "Clear", Label: "Clear " + t.Title,
			Follows: "It is then gone for you, on each of your devices, and stays for the other members. It comes back when it becomes a blocker, while the operator has it, or when it ends and begins again."}}
	}
}

func whyOf(t engine.Trouble, hosts []cloud.Host) field {
	f := field{Label: "Why", Class: "text words"}
	at, said := map[string]int{}, map[string][]string{}
	add := func(r engine.Raising, by string) {
		title, rest := r.Words()
		text := strings.TrimSpace(title + "\n" + rest)
		if text == "" {
			return
		}
		i, is := at[text]
		if !is {
			i, at[text] = len(f.List), len(f.List)
			f.List = append(f.List, point{Text: strings.TrimSpace(r.Wrong)})
		}
		if by != "" && !slices.Contains(said[text], by) {
			said[text] = append(said[text], by)
			f.List[i].Note = strings.Join(said[text], "; ")
		}
	}
	if t.Key != "" {
		reasons := query.Reasons(t, hosts)
		if len(reasons) == 1 && len(reasons[0].Machines) == 1 {
			reasons = []query.Reason{{Text: t.Reason}}
		}
		for _, r := range reasons {
			add(engine.Raising{Wrong: r.Text}, strings.Join(r.Machines, ", "))
		}
	} else if !slices.ContainsFunc(t.Raised, func(r engine.Raising) bool {
		title, rest := r.Words()
		return title == t.Title && rest == t.Reason
	}) {
		add(engine.Raising{Wrong: t.Title + "\n" + t.Reason}, "")
	}
	for _, r := range t.Raised {
		by := ""
		if len(t.Raised) > 1 || len(f.List) != 0 {
			by = r.Who()
		}
		add(r, by)
	}
	return f
}

func mendsOf(t engine.Trouble) field {
	f := field{Label: "What would mend it"}
	for _, r := range t.Raised {
		if r.Mends != "" && !slices.ContainsFunc(f.List, func(o point) bool { return o.Text == r.Mends }) {
			f.List = append(f.List, point{Text: r.Mends})
		}
	}
	return f
}

func raisedBy(t engine.Trouble) field {
	f := field{Label: "Raised by"}
	if t.Key != "" {
		f.Text = t.By
	}
	for _, r := range t.Raised {
		f.List = append(f.List, point{Text: r.Who(), Note: utc(r.At)})
	}
	return f
}

func (p page) askedAbout(t engine.Trouble) *action {
	c := t.Call
	a := &action{OpenCall: c, Tags: p.tagged(operator, c.Kind, c.At), Only: c.Mark, Leads: linked(c.Links),
		Else: []string{fmt.Sprintf("satelle reply %d %s NOTE", t.ID, strings.Join(c.Answers(), "|"))}}
	if c.By != "" {
		a.Asker = [][]chip{named(c.By)}
	}
	for i, o := range c.Options {
		o.Title = fmt.Sprintf("%d: %s", i+1, o.Title)
		a.Choices = append(a.Choices, choice{Option: o})
	}
	follows := map[string]string{
		engine.ReplyDone:   "The orchestrator is told that you did it.",
		engine.ReplyCannot: "The orchestrator is told that you cannot do it, and why.",
		engine.ReplyNone:   "The orchestrator is told that no option fits, and why.",
		engine.ReplyBack:   "The orchestrator gets your question, and can ask anew.",
	}
	if c.Value != "" {
		follows[engine.ReplyDone] += " Give back in the note: " + c.Value
	}
	for _, answer := range c.Answers() {
		if says := follows[answer]; says != "" {
			a.Buttons = append(a.Buttons, button{Text: answer, Follows: says})
		}
	}
	return a
}

func questionOf(t engine.Trouble) field {
	f := field{Label: "Question"}
	c := t.Call
	if c == nil || t.Asked() {
		return f
	}
	add := func(label, text string) {
		if text != "" {
			f.List = append(f.List, point{Text: label + text})
		}
	}
	add("", c.Title)
	add("", c.Reason)
	add("only you have: ", c.Mark)
	for i, step := range c.Steps {
		add(fmt.Sprintf("%d. ", i+1), step)
	}
	for _, link := range c.Links {
		add("", link)
	}
	add("to copy: ", c.Command)
	add("give back in the note: ", c.Value)
	for i, o := range c.Options {
		says := o.Title + ": " + o.Follows
		if o.Recommended {
			says += " (recommended)"
		}
		add(fmt.Sprintf("%d: ", i+1), says)
	}
	add("", c.NoRoom())
	return f
}

func (h *Pages) clear(w http.ResponseWriter, r *http.Request) {
	id, unknown := strconv.ParseUint(r.PathValue("item"), 10, 64)
	event, unread := strconv.ParseUint(r.PostFormValue("event"), 10, 64)
	stays := false
	_, err := h.read(r.Context(), r.PathValue("factory"), engine.RightSee, func(f Factory, k *kept) (Answer, error) {
		t := k.troubleOf(id)
		switch {
		case unknown != nil || t == nil:
			return Answer{}, ErrNotFound
		case unread != nil:
			return Answer{}, errNotWhole
		case !t.ended.IsZero():
			return Answer{}, nil
		case t.Kind == engine.KindLimit && !t.Passed() && t.since == event:
			return Answer{}, h.source.Clear(r.Context(), f.ID, event)
		}
		stays = true
		return Answer{}, nil
	})
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	base := Address(r.PathValue("factory"))
	to := base + atNow
	if stays {
		at, _ := url.Parse(sameView(r, base+demandAt(id)))
		q := at.Query()
		q.Set("stays", "1")
		at.RawQuery = q.Encode()
		to = at.String()
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (p page) titled(label string, ids []string) field {
	f := field{Label: label}
	p.kept.meets(ids...)
	for _, id := range ids {
		f.List = append(f.List, point{Href: p.Story(id), Text: p.Title(id)})
	}
	return f
}
