package pages_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/engine"
)

const largestAnswer = 32 << 10

func (w *world) answers() *pages.Pages {
	w.t.Helper()
	if w.source.closed == "" {
		w.must(w.source.settled(context.Background()))
	}
	return w.handler.(*pages.Pages)
}

func told[T any](w *world) func(a pages.Answer, err error) (T, string) {
	return func(a pages.Answer, err error) (T, string) {
		w.t.Helper()
		w.must(err)
		w.sized(a)
		return a.Data.(T), a.Page
	}
}

func (w *world) sized(a pages.Answer) []byte {
	w.t.Helper()
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	w.must(e.Encode(a))
	if b.Len() > largestAnswer-512 {
		w.t.Errorf("AC5: the answer for %s holds %d bytes", a.Page, b.Len())
	}
	return b.Bytes()
}

func keys[T any](l pages.List[T], key func(T) string) (all []string) {
	for _, one := range l.Items {
		all = append(all, key(one))
	}
	return all
}

func storyOf(r pages.RowAnswer) string { return r.Story }

func lineOf(l pages.LineAnswer) string { return l.Story + l.Queue + " " + l.Step + ": " + l.What }

func TestAC4EachAnswerHoldsWhatItsPageShows(t *testing.T) {
	w := filled(t)
	w.unread("fac_3", "Broken")
	w.source.hosts = []cloud.Host{
		{ID: 4, Machine: "nut", Signed: cloud.ByPerson, Principal: "ann", Prime: true, Serves: true, Seen: beaten, Version: "v2.4.0", Agents: []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", Fallback: "clerk", State: cloud.Working, Checked: beaten}}},
		{ID: 7, Machine: "attic", Signed: cloud.ByDevice, Principal: "ann", Seen: beaten, Agents: []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", State: cloud.Failing, Reason: "no ink", Checked: beaten}}},
		{ID: 8, Machine: "barn", Signed: cloud.ByDevice, ForWork: true, Principal: "ann", Seen: beaten}}
	w.must(w.book.Create("sto_6", engine.Created{Title: "Run here", Revision: engine.Revision{ID: "rev"}}, patron))
	attic := machine
	attic.Place = "attic (host 7)"
	w.must(w.book.Do(w.next("sto_6"), attic, "host 7"))
	p, ctx := w.answers(), t.Context()
	same := func(what string, got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("AC4: %s: %q, and not %q", what, got, want)
		}
	}

	all, page := told[pages.List[pages.FactoryAnswer]](w)(p.Factories(ctx, 1))
	same("the factories", keys(all, func(f pages.FactoryAnswer) string {
		return fmt.Sprintf("%s %d %t %s", f.Factory, *f.Needs, f.Fault != "", f.Page)
	}), "fac_1 3 false /f/fac_1/", "fac_3 0 true /f/fac_3/")
	w.shows(page, "Scriptorium active last event", "Actions 2", "Broken its ledger cannot be read now")

	o, page := told[pages.OverviewAnswer](w)(p.Overview(ctx, "fac_1", 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1))
	w.shows(page, "Active", "Sonnet of dust")
	w.shows(home+"machines", "Atelier 2 0 3")
	for _, l := range o.Runs.Items {
		w.shows(home, l.Story+" "+l.Title+" "+l.Step+" ● "+strings.Replace(l.Who, "@", " @ ", 1)+" ")
	}
	for _, l := range o.Waits.Items {
		at := map[string][2]string{"sto_4": {filter("queues/monday"), "next"}, "sto_5": {home + "start/idea", "backlog"}}[l.Story]
		w.shows(at[0], l.Story+" "+l.Title+" "+l.Step+" "+at[1]+" ")
		w.has("what "+l.Story+" waits for", w.openedAt(at[0], "s-"+l.Story), "Why it waits "+strings.TrimPrefix(l.What, "waits for a machine: "))
	}
	same("what runs", keys(o.Runs, lineOf), "sto_2 inking: the work of the step", "sto_6 "+o.Runs.Items[1].Step+": "+o.Runs.Items[1].What)
	same("what waits", keys(o.Waits, func(l pages.LineAnswer) string { return l.Story }), "sto_4", "sto_5")
	same("what needs a person", keys(o.Person, lineOf), "sto_1 inking: Does \"Ode to rain\" pass gate patron at step inking?", "sto_3 limbo: set aside from inking: the ink ran dry", "monday : "+o.Queues.Items[0].What)
	w.shows(o.Person.Page, "Does \"Ode to rain\" pass gate patron at step inking?", "Open the story that waits: Ode to rain")
	same("the queues", keys(o.Queues, func(q pages.QueueAnswer) string { return fmt.Sprint(q.Queue, " ", q.Carries) }), "monday 1")
	same("the groups", keys(o.Groups, func(g pages.GroupAnswer) string {
		return fmt.Sprintf("%s %d of %d, %s", g.Group, g.Items, g.Full, g.State)
	}), "Atelier 2 of 4, busy")

	w.must(w.book.Move("sto_5", "binned", "", "no", patron))
	for _, c := range []struct {
		by   pages.Filter
		want []string
	}{
		{pages.Filter{}, []string{"sto_1", "sto_3", "sto_2", "sto_6", "sto_4"}},
		{pages.Filter{Ended: true}, []string{"sto_1", "sto_3", "sto_2", "sto_6", "sto_4", "sto_5"}},
		{pages.Filter{Words: "POURS rain"}, []string{"sto_1"}},
		{pages.Filter{Words: "sonnet", Workflow: "essay"}, []string{"sto_2"}},
		{pages.Filter{Workflow: "press"}, nil},
		{pages.Filter{Step: "limbo"}, []string{"sto_3"}},
		{pages.Filter{Category: "verse"}, []string{"sto_1", "sto_3", "sto_4"}},
		{pages.Filter{Repository: "none"}, nil},
		{pages.Filter{Assignee: "patron"}, []string{"sto_1"}},
		{pages.Filter{Machine: "attic"}, []string{"sto_6"}},
		{pages.Filter{Category: "verse", Tags: []string{"mood:wet", "long"}}, []string{"sto_1"}},
	} {
		got, page := told[pages.StoriesAnswer](w)(p.Stories(ctx, "fac_1", c.by, 1))
		same(fmt.Sprintf("the filter %+v", c.by), keys(got.List, storyOf), c.want...)
		if shown := linked(w.page(page)); len(shown) != len(c.want) || got.Total != len(c.want) {
			t.Errorf("AC4: %s shows %v and the answer counts %d of %v", page, shown, got.Total, c.want)
		}
	}
	for _, by := range []pages.Filter{{Step: strings.Repeat("x", 201)}, {Words: strings.Repeat("x", 201)}, {Tags: strings.Split("abcdefghijk", "")}} {
		if _, err := p.Stories(ctx, "fac_1", by, 1); err == nil {
			t.Errorf("AC4: a filter that the page leaves out is not refused: %+v", by)
		}
	}

	s, page := told[pages.StoryAnswer](w)(p.Story(ctx, "fac_1", "sto_4", 1, 1, 1))
	for _, g := range s.Gates.Items {
		w.shows(page, strings.TrimSpace(g.Gate+" "+g.Who+" "+g.Verdict+" "+g.Reason))
	}
	same("the gates", keys(s.Gates, func(g pages.GateAnswer) string { return g.Gate + " " + g.Who + " " + g.Verdict + " " + g.Reason }),
		"critic grumbler (bards) passed it scans well", "patron ann passed I like it", "worthy weigh (bards) passed ")
	for _, e := range s.Ledger.Items {
		w.shows(page, fmt.Sprint(e.Event), e.Did, e.Reason)
	}
	if s.Step != "shelf" || s.Title != "Ballad" || s.Category != "verse" || s.Workflow != "essay" || s.Ledger.Total < 5 {
		t.Errorf("AC4: the story %+v", s)
	}
	if one, _ := told[pages.StoryAnswer](w)(p.Story(ctx, "fac_1", "sto_1", 1, 1, 1)); !strings.Contains(one.Text, "It *pours*.\n<script>") || !slices.Equal(one.Tags, []string{"mood:wet", "long"}) || !strings.HasPrefix(one.Now, "Does \"Ode to rain\" pass gate patron at step inking?: ") {
		t.Errorf("AC4: the story %+v", one)
	}
	if three, _ := told[pages.StoryAnswer](w)(p.Story(ctx, "fac_1", "sto_3", 1, 1, 1)); !strings.Contains(three.Last, "the ink ran dry") {
		t.Errorf("AC4: the story does not say why it was moved: %+v", three)
	}
	if _, err := p.Story(ctx, "fac_1", "sto_9", 1, 1, 1); err == nil || !strings.Contains(err.Error(), "no such story") {
		t.Errorf("AC4: a story that is not there: %v", err)
	}

	r, page := told[pages.ReleasesAnswer](w)(p.Releases(ctx, "fac_1", 1, 1, 1))
	same("the queues with what they carry", keys(r.Carried, func(c pages.CarriedAnswer) string { return c.Queue + " " + c.Story + " " + c.Title }), "monday sto_4 Ballad")
	w.shows(page, r.Queues.Items[0].What, "Carries 1 Ballad")
	w.must(w.book.Do(w.offer(), patron, ""))
	r, page = told[pages.ReleasesAnswer](w)(p.Releases(ctx, "fac_1", 1, 1, 1))
	same("the tasks", keys(r.Tasks, func(r pages.RowAnswer) string { return fmt.Sprint(r.Story, " ", r.Step, " ", r.Carries) }), "tsk_1 rolling 1")
	same("a queue that was taken", keys(r.Queues, func(q pages.QueueAnswer) string { return q.What }), "queue monday holds nothing")
	w.shows(page, "queue monday holds nothing")
	w.shows(r.Tasks.Page, "tsk_1", "rolling")
	task, _ := told[pages.StoryAnswer](w)(p.Story(ctx, "fac_1", "tsk_1", 1, 1, 1))
	same("what the task carries", keys(task.Carried, func(c pages.CarriedAnswer) string { return c.Story + " " + c.Title }), "sto_4 Ballad")

	m, page := told[pages.MachinesAnswer](w)(p.Machines(ctx, "fac_1", 1, 1, 1))
	same("the machines", keys(m.Machines, func(m pages.MachineAnswer) string {
		return fmt.Sprintf("%s (machine %d) %s %s %s %v", m.Machine, m.ID, m.Role, m.SignedIn, m.Program, m.Works)
	}), "nut (machine 4) lead, leads now, does lead ann (person) satelle v2.4.0 []", "attic (machine 7) worker, stands by, does lead ann (device) does not say which satelle it runs [sto_6]", "barn (machine 8) worker, stands by, does lead the factory Scriptorium (key for work) does not say which satelle it runs []")
	same("the agents", keys(m.Agents, func(a pages.AgentAnswer) string {
		return fmt.Sprint(a.Agent, " ", a.Machine, " ", a.State, " ", a.Reason)
	}), "scribe 4 working ", "scribe 7 failing no ink", "scribe 8 not checked lately ")
	six, _ := told[pages.StoryAnswer](w)(p.Story(ctx, "fac_1", "sto_6", 1, 1, 1))
	same("where the story is worked on", []string{six.Now}, "gate worthy (worthy@m7, on attic)")
	event, _ := told[pages.TextAnswer](w)(p.Text(ctx, "fac_1", "sto_6", fmt.Sprintf("event %d", six.Ledger.Items[0].Event), 0))
	if first, _, _ := strings.Cut(event.Text, "\n"); !strings.HasSuffix(first, " on attic") {
		t.Errorf("AC1: the text of an event: %q", first)
	}
	whole, _ := told[pages.TextAnswer](w)(p.Text(ctx, "fac_1", "", "machine 7", 0))
	if !strings.HasPrefix(whole.Text, "attic\nshort name m7\nworker, stands by, does lead\n") {
		t.Errorf("AC1: the text of a machine: %q", whole.Text)
	}
	w.shows(page, "m4 nut version :2.4.0 lead :active check :unchecked role :lead workflow :all", "m7 attic check :unchecked role :worker workflow :all")
	w.shows(home+"agents", "scribe state :works machine :m4 machine :m7 program :quill model :goose")
	w.source.hosts = slices.Clone(w.source.hosts)
	w.source.hosts[1].Serves = true
	if whole, _ = told[pages.TextAnswer](w)(p.Text(ctx, "fac_1", "sto_3", "machine 7", 0)); !strings.HasPrefix(whole.Text, "attic\nshort name m7\nworker, does lead\n") {
		t.Errorf("AC1: the text of a machine, asked for with a story that no machine works on: %q", whole.Text)
	}
	for of, want := range map[string]string{"machine 4": "Signed in by ann (person) Does lead Lead it leads now Role lead Can run all: neither machines.toml nor its start names a role Takes every workflow Version satelle v2.4.0", "machine 7": "Works on Run here", "machine 8": "Signed in by the factory Scriptorium (key for work)", "agent scribe 7": "attic fails: no ink", "queue monday": "Why it waits queue monday holds nothing"} {
		_, page := told[pages.TextAnswer](w)(p.Text(ctx, "fac_1", "", of, 0))
		w.shows(page, want)
	}
}

func nasty(n int) string { return strings.Repeat("é\"<b>\\\n\x01日", n) }

func crowded(t *testing.T) *world {
	w := newWorld(t)
	set, err := engine.Load("testdata/factory")
	w.must(err)
	monday := set.Queues["monday"]
	monday.Max = 0
	set.Queues["monday"] = monday
	_, err = w.book.Apply(set, patron)
	w.must(err)
	for i := range 130 {
		id := fmt.Sprintf("sto_%08d", i)
		c := engine.Created{Title: nasty(60), Category: nasty(9), Repository: nasty(9), Text: "short"}
		for n := range 9 {
			c.Tags = append(c.Tags, fmt.Sprint(n)+nasty(9))
		}
		if i == 0 {
			c.Text = nasty(4000)
		}
		w.create(id, c)
		switch {
		case i < 32:
			w.finish(w.toPatron(id), engine.Passed, nasty(90), patron)
			w.start(id)
		case i < 64:
			w.toPatron(id)
		case i < 96:
			w.toInking(id)
			w.start(id)
		}
	}
	for i := range 120 {
		w.must(w.book.Describe("sto_00000000", nasty(9), []string{fmt.Sprint(i) + nasty(9)}, engine.Actor{Name: nasty(9), Kind: patron.Kind}))
	}
	var agents []cloud.Agent
	for i := range 3 {
		agents = append(agents, cloud.Agent{Name: fmt.Sprint("the scribe ", i, " ", strings.Repeat("x", 80)), Program: nasty(9), Model: nasty(9), State: cloud.Failing, Reason: nasty(90), Checked: beaten})
	}
	for i := range 7 {
		w.source.hosts = append(w.source.hosts, cloud.Host{ID: int64(i + 1), Machine: nasty(9), Principal: nasty(9), Prime: i == 0, Serves: true, Seen: beaten, Agents: agents,
			Offer: offertest.Of(fmt.Sprintf(`{"cannot":%q,"runs":{"version":%q,"stays":%q},"load":{"why":%q,"most":1}}`, strings.Repeat("why ", 90), strings.Repeat("9", 90), strings.Repeat("stays ", 90), strings.Repeat("busy ", 90)))})
	}
	for i := range 11 {
		id := fmt.Sprintf("fac_%02d", i+10)
		w.source.factories = append(w.source.factories, pages.Factory{ID: id, Name: id})
		w.source.events[id] = w.source.events["fac_1"][:1]
	}
	return w
}

func walk[T any](w *world, what string, key, shown func(T) string, ask func(page int) (pages.List[T], string)) {
	w.t.Helper()
	seen := map[string]bool{}
	total, asked := 0, 0
	for page := 1; page != 0 && asked < 50; asked++ {
		l, address := ask(page)
		if l.Page != "" {
			address = l.Page
		}
		leads := strings.Contains(l.Page, "/stories/") || strings.Contains(l.Page, "/needs/") || strings.Contains(l.Page, "/queues/")
		if l.Number != page {
			w.t.Errorf("AC5: page %d of %s calls itself %d", page, what, l.Number)
		}
		address, _, _ = strings.Cut(address, "#")
		body := w.page(address)
		for i, one := range l.Items {
			if seen[key(one)] {
				w.t.Errorf("AC5: %s holds %s twice", what, key(one))
			}
			seen[key(one)] = true
			if (i == 0 || !leads) && !strings.Contains(body, shown(one)) {
				w.t.Errorf("AC5: %s does not show %s of %s", address, shown(one), what)
			}
		}
		total, page = l.Total, l.Next
	}
	if len(seen) != total || asked < 2 {
		w.t.Errorf("AC5: %d pages of %s hold %d of %d", asked, what, len(seen), total)
	}
	if l, _ := ask(1 << 40); l.Next != 0 || len(l.Items) == 0 {
		w.t.Errorf("AC5: far past the end %s is %+v", what, l)
	}
	if l, _ := ask(-1); l.Number != 1 {
		w.t.Errorf("AC5: before the start %s is page %d", what, l.Number)
	}
}

func (w *world) whole(story, of string) string {
	w.t.Helper()
	text := ""
	for asked := 0; asked < 100; asked++ {
		part, page := told[pages.TextAnswer](w)(w.answers().Text(w.t.Context(), "fac_1", story, of, len(text)))
		if part.From != len(text) || part.Bytes < len(text)+len(part.Text) {
			w.t.Fatalf("AC5: %s of %s goes on with %+v", of, story, part)
		}
		if asked == 0 {
			address, _, _ := strings.Cut(page, "#")
			w.page(address)
		}
		text += part.Text
		if part.Next == 0 {
			if part.Bytes != len(text) {
				w.t.Errorf("AC5: %s of %s ends after %d of %d bytes", of, story, len(text), part.Bytes)
			}
			return text
		}
	}
	w.t.Fatalf("AC5: %s of %s does not end", of, story)
	return ""
}

func (w *world) rests(a pages.Answer, known map[string]string) {
	w.t.Helper()
	var data any
	w.must(json.Unmarshal(w.sized(a), &data))
	var visit func(v any, story string)
	visit = func(v any, story string) {
		switch v := v.(type) {
		case []any:
			for _, one := range v {
				visit(one, story)
			}
		case map[string]any:
			if id, ok := v["story"].(string); ok {
				story = id
			}
			more, _ := v["more"].([]any)
			for _, one := range more {
				rest := one.(map[string]any)
				of, from := rest["of"].(string), int(rest["from"].(float64))
				text, ok := known[story+" "+of]
				if !ok {
					text = w.whole(story, of)
					known[story+" "+of] = text
				}
				begins := false
				for _, value := range v {
					said, ok := value.(string)
					begins = begins || ok && said == text[:from]
				}
				if text == "" || from != 0 && !begins {
					w.t.Errorf("AC5: byte %d of %s of %s does not go on where the answer stopped", from, of, story)
				}
			}
			for _, one := range v {
				visit(one, story)
			}
		}
	}
	visit(data, "")
}

func TestAC5AnswersAreShortAndTheRestCanBeAsked(t *testing.T) {
	w := crowded(t)
	p, ctx := w.answers(), t.Context()
	overview := func(at [4]int) (pages.OverviewAnswer, string) {
		return told[pages.OverviewAnswer](w)(p.Overview(ctx, "fac_1", at[0], at[1], at[2], 1, at[3], 1, 1, 1, 1, 1, 1))
	}
	id := func(l pages.LineAnswer) string { return l.Story + l.Queue }
	link := func(l pages.LineAnswer) string {
		if l.Story == "" {
			return "Queue " + l.Queue
		}
		return ">" + l.Story + "<"
	}
	row := func(r pages.RowAnswer) string { return ">" + r.Story + "<" }

	walk(w, "the factories", func(f pages.FactoryAnswer) string { return f.Factory }, func(f pages.FactoryAnswer) string { return f.Page }, func(page int) (pages.List[pages.FactoryAnswer], string) {
		return told[pages.List[pages.FactoryAnswer]](w)(p.Factories(ctx, page))
	})
	walk(w, "what runs", id, link, func(page int) (pages.List[pages.LineAnswer], string) {
		o, at := overview([4]int{page, 1, 1, 1})
		return o.Runs, at
	})
	walk(w, "what waits", id, link, func(page int) (pages.List[pages.LineAnswer], string) {
		o, at := overview([4]int{1, page, 1, 1})
		return o.Waits, at
	})
	walk(w, "what needs a person", id, link, func(page int) (pages.List[pages.LineAnswer], string) {
		o, at := overview([4]int{1, 1, page, 1})
		return o.Person, at
	})
	walk(w, "the stories", storyOf, row, func(page int) (pages.List[pages.RowAnswer], string) {
		s, at := told[pages.StoriesAnswer](w)(p.Stories(ctx, "fac_1", pages.Filter{Words: "short sto"}, page))
		return s.List, at
	})
	walk(w, "the ledger", func(e pages.EventAnswer) string { return fmt.Sprint(e.Event) }, func(e pages.EventAnswer) string { return fmt.Sprintf(`<tr id="e%d"`, e.Event) }, func(page int) (pages.List[pages.EventAnswer], string) {
		s, at := told[pages.StoryAnswer](w)(p.Story(ctx, "fac_1", "sto_00000000", 1, page, 1))
		return s.Ledger, at
	})
	carried := func(c pages.CarriedAnswer) string { return c.Story }
	walk(w, "what the queues carry", carried, func(c pages.CarriedAnswer) string { return "stories/" + c.Story + `"` }, func(page int) (pages.List[pages.CarriedAnswer], string) {
		r, at := told[pages.ReleasesAnswer](w)(p.Releases(ctx, "fac_1", 1, page, 1))
		return r.Carried, at
	})
	walk(w, "the machines", func(m pages.MachineAnswer) string { return fmt.Sprint(m.ID) }, func(m pages.MachineAnswer) string { return fmt.Sprintf(`id="machine-%d"`, m.ID) }, func(page int) (pages.List[pages.MachineAnswer], string) {
		m, at := told[pages.MachinesAnswer](w)(p.Machines(ctx, "fac_1", page, 1, 1))
		return m.Machines, at
	})
	walk(w, "the agents", func(a pages.AgentAnswer) string { return a.Agent + fmt.Sprint(a.Machine) }, func(a pages.AgentAnswer) string { return a.Agent }, func(page int) (pages.List[pages.AgentAnswer], string) {
		m, at := told[pages.MachinesAnswer](w)(p.Machines(ctx, "fac_1", 1, page, 1))
		return m.Agents, at
	})

	known := map[string]string{}
	for _, ask := range []func() (pages.Answer, error){
		func() (pages.Answer, error) { return p.Overview(ctx, "fac_1", 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1) },
		func() (pages.Answer, error) { return p.Stories(ctx, "fac_1", pages.Filter{}, 7) },
		func() (pages.Answer, error) { return p.Story(ctx, "fac_1", "sto_00000000", 1, 1, 1) },
		func() (pages.Answer, error) { return p.Story(ctx, "fac_1", "sto_00000000", 1, 13, 1) },
		func() (pages.Answer, error) { return p.Releases(ctx, "fac_1", 1, 1, 1) },
		func() (pages.Answer, error) { return p.Machines(ctx, "fac_1", 1, 1, 1) },
	} {
		a, err := ask()
		w.must(err)
		w.rests(a, known)
	}
	for of, want := range map[string]string{"text": nasty(4000), "title": nasty(60), "category": nasty(9), "repository": nasty(9), "gate patron": nasty(90) + "\njudged by ann (bards)"} {
		if got := known["sto_00000000 "+of]; got != want && got != strings.TrimSuffix(want, " (bards)") {
			t.Errorf("AC5: %s has %d bytes, and not %d", of, len(got), len(want))
		}
	}
	if len(known) < 30 {
		t.Errorf("AC5: only %d texts were cut", len(known))
	}
	for _, c := range []struct {
		of   string
		from int
	}{{"text", 1}, {"text", -1}, {"text", 1 << 40}, {"nothing", 0}, {"gate nothing", 0}, {"event 1", 0}, {"queue nothing", 0}, {"machine 99", 0}, {"agent x 1", 0}, {"", 0}} {
		if _, err := p.Text(ctx, "fac_1", "sto_00000000", c.of, c.from); err == nil {
			t.Errorf("AC5: %q from %d is answered", c.of, c.from)
		}
	}
}

func TestAC5TheTasksOfALongListAreAllThere(t *testing.T) {
	w := newWorld(t)
	for i := range 12 {
		id := fmt.Sprintf("sto_%02d", i)
		w.create(id, engine.Created{})
		w.finish(w.toPatron(id), engine.Passed, "", patron)
		w.start(id)
		a := w.offer()
		a.Item = fmt.Sprintf("tsk_%02d", i)
		w.must(w.book.Do(a, patron, ""))
		w.work(a.Item)
		w.start(a.Item)
		w.start(id)
	}
	walk(w, "the tasks", storyOf, func(r pages.RowAnswer) string { return ">" + r.Story + "<" }, func(page int) (pages.List[pages.RowAnswer], string) {
		r, at := told[pages.ReleasesAnswer](w)(w.answers().Releases(t.Context(), "fac_1", 1, 1, page))
		return r.Tasks, at
	})
}

func TestTheReleasesForAnAIClientHoldNoRunOfASchedule(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.apply(func(set *engine.Set) {
		set.Workflows["sweeping"] = engine.Workflow{Name: "sweeping", Start: "sweep", Steps: map[string]engine.Step{"sweep": {Command: "sweep", Pass: "swept"}, "swept": {End: true}}}
		set.Schedules = map[string]engine.Schedule{"audit": {Workflow: "sweeping", At: "02:30", Zone: "Europe/Berlin", On: engine.OnFactory, Repository: "attic"}}
	})
	w.create("sto_1", engine.Created{})
	w.finish(w.toPatron("sto_1"), engine.Passed, "", patron)
	w.start("sto_1")
	w.must(w.book.Do(w.offer(), patron, ""))
	past := w.starts("audit", "")
	w.ends(past[0], engine.Passed, "", "it is clean")
	open := w.starts("audit", "")
	for _, ended := range []bool{false, true} {
		if ended {
			w.work("tsk_1")
			w.start("tsk_1")
		}
		r, page := told[pages.ReleasesAnswer](w)(w.answers().Releases(t.Context(), "fac_1", 1, 1, 1))
		if got := keys(r.Tasks, storyOf); !slices.Equal(got, []string{"tsk_1"}) || r.Tasks.Total != 1 || r.Tasks.Items[0].Ended != ended {
			t.Errorf("the releases are %q of %d at %s", got, r.Tasks.Total, page)
		}
		for _, id := range []string{"tsk_1", past[0], open[0]} {
			w.has("the page of the tasks", w.page(r.Tasks.Page), ">"+id+"<")
		}
	}
}

func TestAnEventShowsItsNoteOrTextWhereItHasNoReason(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.create("sto_1", engine.Created{Title: "Ode", Text: "It pours."})
	ask, err := w.book.Ask("sto_1", choosing, keeper)
	w.must(err)
	w.must(w.book.Reply(ask, "2", "it is a blue day", patron))
	w.shows(listed+"/sto_1", "created It pours.", "it is a blue day")
	s, _ := told[pages.StoryAnswer](w)(w.answers().Story(t.Context(), "fac_1", "sto_1", 1, 1, 1))
	got := map[string]bool{}
	for _, e := range s.Ledger.Items {
		got[e.Reason] = true
	}
	if !got["It pours."] || !got["it is a blue day"] {
		t.Errorf("an AI client reads the events %+v", s.Ledger.Items)
	}
}

func TestAC6TheAnswersAddTheShortName(t *testing.T) {
	t.Parallel()
	w := busy(t)
	w.source.hosts[0].Machine, w.source.hosts[1].Machine = "ann-nut", "ann-attic"
	p, ctx := w.answers(), t.Context()
	o, _ := told[pages.OverviewAnswer](w)(p.Overview(ctx, "fac_1", 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1))
	i := slices.IndexFunc(o.Runs.Items, func(l pages.LineAnswer) bool { return l.Story == "sto_6" })
	if i < 0 || o.Runs.Items[i].Who != "worthy@m4" || o.Runs.Items[i].Worker != "host 4" {
		t.Errorf("AC6: what runs is %+v", o.Runs.Items)
	}
	for _, l := range append(o.Waits.Items, o.Person.Items...) {
		if l.Who != "" {
			t.Errorf("AC6: %+v waits, and somebody works on it", l)
		}
	}
	m, _ := told[pages.MachinesAnswer](w)(p.Machines(ctx, "fac_1", 1, 1, 1))
	if got := m.Machines.Items[0]; got.Short != "m4" || got.Machine != "ann-nut" {
		t.Errorf("AC6: the machine is %+v", got)
	}
}
