package pages_test

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type entered struct {
	step string
	at   time.Time
}

type replay struct {
	*world
	applied engine.Applied
	state   engine.State
	until   time.Time
	ways    map[string][]entered
	stays   map[string][]entered
	log     map[string][]string
	carried map[string][]string
	trails  map[string]*engine.Trail
}

func (w *world) replayed() *replay {
	w.t.Helper()
	r := &replay{world: w, ways: map[string][]entered{}, stays: map[string][]entered{}, log: map[string][]string{}, carried: map[string][]string{}, trails: map[string]*engine.Trail{}}
	events, visits := w.source.events["fac_1"], map[string]int{}
	for i, e := range events {
		var err error
		r.applied, r.state, err = engine.Fold(events[:i+1])
		w.must(err)
		r.until, err = time.Parse(time.RFC3339Nano, e.At)
		w.must(err)
		about := []string{e.Subject}
		if takes := engine.TakenBy(e); takes != nil {
			about = append(about, takes.Requests...)
		}
		for _, id := range about {
			r.log[id] = append(r.log[id], fmt.Sprint(e.Sequence))
		}
		for _, id := range r.state.Order {
			it := r.state.Items[id]
			if it.Visit != visits[id] {
				visits[id], r.ways[id] = it.Visit, append(r.ways[id], entered{it.Step, r.until})
			}
			step := it.Step
			if it.Ended || it.Paused != nil {
				step = ""
			}
			if all := r.stays[id]; len(all) == 0 || all[len(all)-1].step != step {
				r.stays[id] = append(all, entered{step, r.until})
			}
			for _, c := range it.Carries {
				if !slices.Contains(r.carried[id], c.Item) {
					r.carried[id] = append(r.carried[id], c.Item)
				}
			}
		}
		r.judges(e)
	}
	return r
}

func (r *replay) judges(e ledger.Event) {
	it := r.state.Items[e.Subject]
	if it == nil {
		return
	}
	named := false
	for _, gate := range r.applied.Sets[it.Version].Gates {
		named = named || e.Operation == engine.OpFinished && r.applied.Answers(e, gate)
	}
	if r.story(it) {
		if r.trails[it.ID] == nil {
			r.trails[it.ID] = engine.NewTrail(it.ID)
		}
		r.trails[it.ID].Follow(r.applied, e, named)
	}
	for _, id := range r.carried[it.ID] {
		r.trails[id].Follow(r.applied, e, false)
	}
}

func (r *replay) set() *engine.Set { return r.applied.Sets[r.applied.Current] }

func (r *replay) story(it *engine.Item) bool { return !it.IsTask() && it.Trial == nil }

func (r *replay) home(repository string) string {
	if repository == "" {
		return "Scriptorium"
	}
	return repository
}

func (r *replay) homes(it *engine.Item) (all []string) {
	if it.Repository == "" {
		for _, id := range r.carried[it.ID] {
			all = append(all, r.home(r.state.Items[id].Repository))
		}
	}
	if len(all) == 0 {
		all = []string{r.home(it.Repository)}
	}
	return all
}

func (r *replay) met(it *engine.Item) bool {
	return it.Ended && slices.Contains(r.set().Depends.MetBy, it.Step)
}

func (r *replay) newest(want func(*engine.Item) bool) (ids []string) {
	for _, id := range slices.Backward(r.state.Order) {
		if want(r.state.Items[id]) {
			ids = append(ids, id)
		}
	}
	return ids
}

func (r *replay) said(it *engine.Item) string {
	text := it.ID + "\n" + it.Title + "\n" + it.Text + "\nstep:" + it.Step + "\nworkflow:" + it.Workflow
	if it.Category != "" {
		text += "\ncategory:" + it.Category
	}
	if it.Repository != "" {
		text += "\nrepository:" + it.Repository
	}
	if it.Workflow == r.set().Inbox.Workflow {
		text += "\nsource:" + it.Origin.Source
	}
	return strings.ToLower(text + "\n" + strings.Join(it.Tags, "\n"))
}

func (r *replay) lists() {
	r.t.Helper()
	every := func(*engine.Item) bool { return true }
	filters := map[string]func(*engine.Item) bool{
		"":                      every,
		"&kind=task":            (*engine.Item).IsTask,
		"&kind=story":           func(it *engine.Item) bool { return !it.IsTask() },
		"&mine=1":               func(it *engine.Item) bool { return it.Contributes("ann") },
		"&category=verse":       func(it *engine.Item) bool { return it.Category == "verse" },
		"&category=plea":        func(it *engine.Item) bool { return it.Category == "plea" },
		"&workflow=essay":       func(it *engine.Item) bool { return it.Workflow == "essay" },
		"&step=binned":          func(it *engine.Item) bool { return it.Step == "binned" },
		"&step=printed":         func(it *engine.Item) bool { return it.Step == "printed" },
		"&tag=mood:new":         func(it *engine.Item) bool { return slices.Contains(it.Tags, "mood:new") },
		"&repository=abbey":     func(it *engine.Item) bool { return slices.Contains(r.homes(it), "abbey") },
		"&repository=mill":      func(it *engine.Item) bool { return slices.Contains(r.homes(it), "mill") },
		"&step=printed&q=scans": func(it *engine.Item) bool { return it.Step == "printed" && strings.Contains(r.said(it), "scans") },
	}
	for _, words := range []string{"song", "limerick", "source:azure", "it scans", "wish", "step:binned", "category:prose", "repository:mill", "mood:new", "workflow:press", "nothing of all this"} {
		filters["&q="+strings.ReplaceAll(words, " ", "+")] = func(it *engine.Item) bool {
			return !slices.ContainsFunc(strings.Fields(words), func(word string) bool { return !strings.Contains(r.said(it), word) })
		}
	}
	var waits []string
	for _, wish := range engine.UnansweredWishes(r.state) {
		waits = append(waits, wish.Item)
	}
	for query, fits := range filters {
		apart := func(id string) bool {
			return !r.state.Items[id].Ended || slices.Contains(waits, id) && !strings.Contains(query, "kind=")
		}
		body := r.page(listed + "?ended=1" + query)
		all := r.newest(func(it *engine.Item) bool { return !it.Run.Nothing() && fits(it) })
		_, ended, _ := strings.Cut(body, "<h2>Ended")
		r.equal("the ended items with "+query, entriesOf(ended), slices.DeleteFunc(slices.Clone(all), apart)...)
		shown := slices.DeleteFunc(entriesOf(body), func(id string) bool { return r.state.Items[id] == nil })
		slices.Sort(shown)
		slices.Sort(all)
		r.equal("the items with "+query, slices.Compact(shown), all...)
		if query == "" {
			r.has("the numbers above the list", words(body), fmt.Sprintf("%d / %[1]d", len(all)))
		}
	}
	for _, id := range r.newest(func(it *engine.Item) bool { return it.Run.Nothing() }) {
		if !slices.Contains(entriesOf(r.page(listed+"?ended=1&q="+id)), id) {
			r.t.Errorf("the run %s that found nothing is not found by its ID", id)
		}
	}

	var asks, heads []string
	in := r.set().Inbox
	for _, status := range in.Status {
		ids := r.newest(func(it *engine.Item) bool {
			return it.Workflow == in.Workflow && slices.Contains(status.Steps, it.Step)
		})
		if asks = append(asks, ids...); len(ids) != 0 {
			heads = append(heads, fmt.Sprintf("%s %d", status.Name, len(ids)))
		}
	}
	body := r.page(asked + "?ended=1")
	r.equal("the requests", entriesOf(body), asks...)
	r.equal("the statuses of the requests", headsOf(body), heads...)
	r.equal("the runs of the schedule", regexp.MustCompile(`tsk_run\d+`).FindAllString(strings.Join(entriesOf(r.page(home+"tasks/workflow-sweeping")), " "), -1),
		r.newest(func(it *engine.Item) bool { return it.Run != nil && it.Run.Schedule == "dust" && it.Ended })...)

	r.source.rights, r.source.person = []string{"follow"}, "ann"
	r.equal("the requests of ann", regexp.MustCompile(`<h2><a href="[^"]*/stories/([^"]+)">`).FindAllString(r.page(home), -1),
		func() (all []string) {
			for _, id := range r.newest(func(it *engine.Item) bool { return it.RaisedBy("ann") }) {
				all = append(all, `<h2><a href="`+listed+`/`+id+`">`)
			}
			return all
		}()...)
	r.source.rights, r.source.person = nil, ""

	offered := map[string][]string{"categories": nil, "tags": nil}
	for _, it := range r.state.Items {
		offered["categories"], offered["tags"] = append(offered["categories"], it.Category), append(offered["tags"], it.Tags...)
	}
	form := r.written(r.page(listed + "/sto_open"))
	for name, values := range offered {
		for _, value := range values {
			if value != "" && !slices.Contains(form.offers[name], value) {
				r.t.Errorf("the form of a story does not offer %q among the %s %q", value, name, form.offers[name])
			}
		}
	}
}

func (r *replay) items() {
	r.t.Helper()
	utc := func(at time.Time) string { return at.UTC().Format("2006-01-02 15:04") + " UTC" }
	for id, it := range r.state.Items {
		body := r.page(listed + "/" + id)
		way := "Step When"
		for _, v := range r.ways[id] {
			way += " " + v.step + " " + utc(v.at)
		}
		r.equal("the way of "+id, []string{words(`<table` + between(body, `stack way"`, "</table>"))}, way)
		r.has("the place of "+id, words(body), "step :"+it.Step, "workflow :"+it.Workflow)
		var events []string
		for _, m := range regexp.MustCompile(`<tr id="e(\d+)"`).FindAllStringSubmatch(body, -1) {
			events = append(events, m[1])
		}
		slices.Reverse(events)
		r.equal("the ledger of "+id, events, r.log[id]...)
		if r.story(it) && r.met(it) {
			complied := "Compliance complied"
			if missing := r.trails[id].Breaches(); len(missing) != 0 {
				complied = "Compliance " + missing[0].Step + ": " + missing[0].Missing
			}
			r.has("the compliance of "+id, words(body), complied)
		}
	}
	for tag, done := range map[string]int{"old": 0, "wet": 0, "new": 0, "lost": 0} {
		open := 0
		for _, it := range r.state.Items {
			switch {
			case !slices.Contains(it.Tags, "mood:"+tag):
			case it.Finished():
				done++
			case !it.Ended && r.story(it):
				open++
			}
		}
		if row, there := rowsOf(r.page(epics))["epic-"+tag]; there != (done+open != 0) {
			r.t.Errorf("the epic %s with %d stories is shown: %t", tag, done+open, there)
		} else if there {
			r.has("the epic "+tag, words(row), fmt.Sprintf("%d done, %d open", done, open))
		}
	}
}

func span(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%.0fm", d.Minutes())
	}
	return fmt.Sprintf("%.1fh", d.Hours())
}

func middle(all []time.Duration) string {
	if len(all) == 0 {
		return "none"
	}
	slices.Sort(all)
	return span((all[(len(all)-1)/2] + all[len(all)/2]) / 2)
}

func hundredth(part, of int) string {
	if of == 0 {
		return "none"
	}
	return fmt.Sprintf("%.0f%%", math.Floor(100*float64(part)/float64(of)))
}

func (r *replay) figures(days int) {
	r.t.Helper()
	since := r.until.Add(-time.Duration(days) * 24 * time.Hour)
	within := func(at time.Time) bool { return at.After(since) && !at.After(r.until) }
	for _, home := range []string{"abbey", "mill", "Scriptorium"} {
		var leads, restores []time.Duration
		finished, raised, landed, complied, unaided, past, met, judged := 0, 0, 0, 0, 0, 0, 0, 0
		queued := false
		var opened []string
		for id, it := range r.state.Items {
			if !slices.Contains(r.homes(it), home) || it.Trial != nil {
				continue
			}
			fault := slices.Contains(r.set().Rules.Faults, it.Category)
			if r.story(it) && fault && (!it.Ended || r.met(it)) && within(it.Raised.At) {
				raised++
			}
			if !r.met(it) {
				continue
			}
			if it.IsTask() {
				if queued = true; within(it.Entered) {
					landed++
				}
				continue
			}
			for _, step := range r.applied.Sets[it.Version].Workflows[it.Workflow].Steps {
				queued = queued || step.Queue != ""
			}
			if !within(it.Entered) {
				continue
			}
			finished++
			if !it.First.IsZero() {
				leads = append(leads, it.Entered.Sub(it.First))
			}
			if fault {
				restores = append(restores, it.Entered.Sub(it.Raised.At))
			}
			if len(r.trails[id].Breaches()) == 0 {
				complied++
			} else {
				opened = append(opened, it.Title)
			}
			if !slices.ContainsFunc(r.ways[id], func(v entered) bool { return slices.Contains(r.set().Rules.Help, v.step) }) {
				unaided++
			} else {
				opened = append(opened, "Had help "+it.Title)
			}
			for _, c := range it.Criteria {
				if judged++; c.Verdict == engine.Met {
					met++
				} else {
					opened = append(opened, c.Name+": "+it.Title)
				}
			}
		}
		for _, s := range r.state.Strays() {
			if r.home(s.Repository) == home && within(s.Reached) {
				if opened = append(opened, s.Subject+" commit "+s.Commit+" by "+s.Author, s.Explained); s.Explained == "" {
					past++
				}
			}
		}
		if !queued {
			landed = finished
		}
		failure := "none"
		if finished != 0 {
			failure = fmt.Sprintf("%d%%", 100*raised/finished)
		}
		want := map[string]string{"Lead time": middle(leads), "Time to restore": middle(restores), "Deploys": fmt.Sprint(landed), "Throughput": fmt.Sprint(finished), "Change failure": failure,
			"Compliance": hundredth(complied, finished+past), "Unaided": hundredth(unaided, finished), "Criteria": hundredth(met, judged)}
		query := fmt.Sprintf("?days=%d", days)
		for name, says := range want {
			if got := words((&timed{world: r.world}).figure(performance+query, home, name)); got != says {
				r.t.Errorf("in %d days %s of %s is %s, and by the whole ledger %s", days, name, home, got, says)
			}
		}
		r.has(fmt.Sprintf("the figures of %s in %d days", home, days), words(r.page(performance+"/repository-"+home+query)),
			append(opened, fmt.Sprintf("Finished %d Faults raised %d Complied %d of %d", finished, raised, complied, finished+past))...)
	}
}

func (r *replay) day() {
	r.t.Helper()
	now := time.Now()
	begins, done := now.Add(-24*time.Hour), 0
	for _, it := range r.state.Items {
		if r.story(it) && r.met(it) && it.Entered.After(begins) {
			done++
		}
	}
	r.has("the tile", dayOf(r.tiles()["Scriptorium"]), fmt.Sprintf("%d done in 24 hours", done))
	group := r.set().Groups[0]
	held, turns := time.Duration(0), map[time.Time]int{}
	for _, all := range r.stays {
		for i, s := range all {
			from, to := s.at, now
			if i+1 < len(all) {
				to = all[i+1].at
			}
			if from.Before(begins) {
				from = begins
			}
			if slices.Contains(group.Steps, s.step) && to.After(from) {
				held += to.Sub(from)
				turns[from]++
				turns[to]--
			}
		}
	}
	at, most, stand := 0, 0, 0
	for _, it := range r.state.Items {
		if !it.Ended && it.Paused == nil && slices.Contains(group.Steps, it.Step) {
			stand++
		}
	}
	for _, moment := range slices.SortedFunc(maps.Keys(turns), time.Time.Compare) {
		at += turns[moment]
		most = max(most, at)
	}
	r.has("the load of the day", words(r.page(home+"machines")), fmt.Sprintf("%s %d %.1f %d", group.Name, stand, float64(held)/float64(24*time.Hour), most))
}

func TestThePagesShowWhatAFoldWithoutTheTablesOfTheStateGives(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := varied(t)
		w.must(w.source.settled(t.Context()))
		r := w.replayed()
		r.lists()
		r.items()
		for _, days := range []int{1, 7, 28} {
			r.figures(days)
		}
		r.day()
		time.Sleep(time.Hour)
	})
}
