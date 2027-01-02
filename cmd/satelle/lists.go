package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	onlyYou     = "only you"
	unmarkedYet = "waits for the orchestrator"
	roleUnknown = "its role is not known yet"
	wasRemoved  = "removed from the factory, and satelle join brings it back"
)

type detail struct {
	text   string
	marked bool
}

func plainly(texts ...string) (lines []detail) {
	for _, text := range texts {
		lines = append(lines, detail{text: text})
	}
	return lines
}

func kindOf(kind, mark string, unmarked bool) string {
	switch {
	case mark != "":
		return kind + ", " + onlyYou
	case unmarked:
		return kind + ", " + unmarkedYet
	}
	return kind
}

func proposed(only string) string { return "proposed as what " + onlyYou + " have: " + only }

func (c call) coloured(text string, marked bool) string {
	if !c.colours || !marked {
		return text
	}
	return strings.Replace(text, onlyYou, magenta+onlyYou+usual, 1)
}

func (c call) encode(v any) error {
	e := json.NewEncoder(c.out)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

func (c call) table(rows [][]string) {
	w := tabwriter.NewWriter(c.out, 0, 0, 2, ' ', 0)
	for _, row := range rows {
		fmt.Fprintln(w, lineOf(row))
	}
	w.Flush()
}

type jsonList struct {
	out   io.Writer
	begun bool
}

func (l *jsonList) add(v any) error {
	text, err := json.MarshalIndent(v, "  ", "  ")
	if err != nil {
		return err
	}
	before := ",\n  "
	if !l.begun {
		before, l.begun = "[\n  ", true
	}
	_, err = fmt.Fprintf(l.out, "%s%s", before, text)
	return err
}

func (l *jsonList) end() error {
	end := "[]\n"
	if l.begun {
		end = "\n]\n"
	}
	_, err := fmt.Fprint(l.out, end)
	return err
}

type row struct {
	ID         string
	Title      string
	Workflow   string
	Step       string
	Ended      bool
	Category   string         `json:",omitempty"`
	Tags       []string       `json:",omitempty"`
	Repository string         `json:",omitempty"`
	Branch     *engine.Chosen `json:",omitempty"`
	Queue      string         `json:",omitempty"`
	Carries    []string       `json:",omitempty"`
	Commit     string
	Trial      *engine.Trial `json:",omitempty"`
	Source     string
	SourceName string          `json:",omitempty"`
	SourceLink string          `json:",omitempty"`
	From       []string        `json:",omitempty"`
	Stories    []engine.Linked `json:",omitempty"`

	NewMessages int `json:",omitempty"`

	Process bool   `json:",omitempty"`
	Became  string `json:",omitempty"`
}

func rowOf(f *host.Factory, it engine.Item) row {
	origin := it.Source(cloud.Means)
	r := row{ID: it.ID, Title: it.Title, Workflow: it.Workflow, Step: it.Step, Ended: it.Ended, Category: it.Category, Tags: it.Tags,
		Repository: it.Repository, Branch: it.Branch, Queue: it.Queue, Commit: f.CommitOf(it), Trial: it.Trial,
		Source: origin.Source, SourceName: origin.Name, SourceLink: origin.Link, From: it.From, Stories: f.StoriesOf(it), NewMessages: it.New(), Process: it.Process, Became: f.Became(it.ID)}
	for _, carried := range it.Carries {
		r.Carries = append(r.Carries, carried.Item)
	}
	return r
}

func (r row) name() string {
	carries := strings.Join(r.Carries, " ")
	if r.Title == "" || carries == "" {
		return r.Title + carries
	}
	return r.Title + " (" + carries + ")"
}

func (r row) trial() string {
	if r.Trial == nil {
		return ""
	}
	by := r.Trial.By
	if r.Trial.Step != "" {
		by += " " + raisedFor(r.Trial.Story, r.Trial.Step)
	}
	return strings.TrimSuffix(fmt.Sprintf("trial of %.12s by %s: %s", r.Trial.Commit, by, r.Trial.Result), ": ")
}

func raisedFor(item, step string) string { return "for " + item + " at " + step }

func (r row) aboutProcess() [][]string {
	if !r.Process {
		return nil
	}
	return [][]string{{"about the process", r.Became}}
}

func (r row) news() string {
	if r.NewMessages == 0 {
		return ""
	}
	return fmt.Sprintf("new messages: %d", r.NewMessages)
}

func (c call) storyList(f *host.Factory) error {
	commit, args, err := option(c.args, "--commit")
	if err != nil || len(args) != 0 {
		return errUsage
	}
	if commit != "" {
		commit = cmp.Or(f.Named(c.ctx, commit), commit)
	}
	reads, err := f.Reader()
	if err != nil {
		return err
	}
	if err := f.Book.Follow(); err != nil {
		return err
	}
	listed, pulled, err := f.Listed()
	if err != nil {
		return err
	}
	return c.stories(func(see func(row) error) error {
		sees := func(r row) error {
			if commit != "" && (r.Trial == nil || !strings.HasPrefix(r.Trial.Commit, commit)) {
				return nil
			}
			return see(r)
		}
		if pulled {
			for _, l := range listed {
				if reads(l.ID) != nil {
					continue
				}
				if err := sees(row(l)); err != nil {
					return err
				}
			}
			return nil
		}
		return f.EachItem(func(it engine.Item) error {
			if it.Run.Nothing() || reads(it.ID) != nil {
				return nil
			}
			return sees(rowOf(f, it))
		})
	})
}

func (c call) stories(each func(see func(row) error) error) error {
	if c.json {
		all := jsonList{out: c.out}
		if err := each(func(r row) error { return all.add(r) }); err != nil {
			return err
		}
		return all.end()
	}
	return c.tableOf(func(see func([]string) error) error {
		return each(func(r row) error {
			return see([]string{r.ID, r.Workflow, r.Step, r.Repository, r.name(), r.trial(), r.news()})
		})
	})
}

type shown struct {
	row
	Text      string
	Revision  string
	Last      string
	Criteria  []engine.Judged `json:",omitempty"`
	Results   map[string]engine.Outcome
	Messages  []engine.Message  `json:",omitempty"`
	Wishes    []engine.Wish     `json:",omitempty"`
	Alerts    *engine.Alerts    `json:",omitempty"`
	Code      *engine.Handed    `json:",omitempty"`
	Draft     *engine.CodeDraft `json:",omitempty"`
	Unchecked []engine.Written  `json:",omitempty"`
	Next      *engine.Still     `json:",omitempty"`
	Ledger    []entry
}

func mayRead(f *host.Factory, item string) error {
	reads, err := f.Reader()
	if err != nil {
		return err
	}
	return reads(item)
}

func (c call) storyShow(f *host.Factory) error {
	if err := mayRead(f, c.args[0]); err != nil {
		return err
	}
	it, found, err := f.Book.Item(c.args[0])
	if err != nil {
		return err
	}
	if !found {
		return c.elsewhere(f, c.args[0], call.storyIn)
	}
	events, err := f.Log(it.ID)
	if err != nil {
		return err
	}
	var criteria []engine.Judged
	f.Book.View(func(applied engine.Applied, _ engine.State) { criteria = applied.Criteria(it) })
	next, err := f.Next(it)
	if err != nil {
		return err
	}
	s := shown{rowOf(f, it), it.Text, it.Revision.ID, it.Last.Reason, criteria, it.Results, it.Messages, it.Wishes, it.Alerts, it.Code, it.Draft, notChecked(it), next, entries(events)}
	if c.json {
		return c.encode(s)
	}
	var stories []string
	for _, l := range s.Stories {
		stories = append(stories, l.ID+" at "+l.Step)
	}
	c.say("%s  %s", s.ID, s.Title)
	repository := [][]string{{"repository", s.Repository}}
	if b := s.Branch; b != nil {
		repository = append(repository, []string{"branch", b.Name + ": " + b.Reason})
	}
	c.table(slices.Concat([][]string{{"workflow", s.Workflow}, {"step", s.Step}, {"next", movesNext(s.Next)}, {"last move", s.Last}, {"category", s.Category}, {"tags", strings.Join(s.Tags, ", ")}},
		repository, [][]string{{"factory commit", s.Commit}, {"trial", s.trial()}, {"revision", s.Revision}, {"carries", strings.Join(s.Carries, " ")},
			{"source", strings.Join(strings.Fields(s.Source+" "+s.SourceName+" "+s.SourceLink), " ")}, {"from", strings.Join(s.From, " ")}, {"stories", strings.Join(stories, ", ")}}, alerted(s.Alerts), s.aboutProcess()))
	switch {
	case it.TextFromOutside():
		c.say("")
		c.outside("", s.Text)
	case s.Text != "":
		c.say("\n%s", strings.TrimSpace(s.Text))
	}
	if len(s.Criteria) != 0 {
		c.say("\ncriteria")
		var criteria [][]string
		for _, j := range s.Criteria {
			at := ""
			if !j.At.IsZero() {
				at = clock(j.At)
			}
			criteria = append(criteria, []string{plain(j.Name), j.Says(), plain(j.Shown), j.By(), at})
		}
		c.table(criteria)
	}
	if it.Code != nil {
		c.code(*it.Code)
	}
	if d := it.Draft; d != nil {
		if it.Code == nil {
			c.code(d.Handed)
		}
		for _, t := range d.Takes {
			c.table([][]string{{"worked on", clock(t.At) + " at " + t.Step + ", " + string(t.Verdict)}, {"kept", strings.Join(t.Kept, ", ")}, {"changed", strings.Join(t.Changed, ", ")},
				{"left out", strings.Join(t.Left, ", ")}, {"conflicted", strings.Join(t.Clashed, ", ")}, {"why", t.Reason}})
		}
	}
	c.say("\ngates")
	var gates [][]string
	for _, name := range slices.Sorted(maps.Keys(s.Results)) {
		r := s.Results[name]
		gates = append(gates, []string{strings.TrimSuffix(name, "#0"), string(r.Verdict), r.Says()})
	}
	c.table(gates)
	if len(s.Unchecked) != 0 {
		c.say("\ncould not be checked")
	}
	for _, w := range s.Unchecked {
		c.written(w)
	}
	if len(s.Messages) != 0 {
		c.say("\nmessages")
	}
	for _, m := range s.Messages {
		c.message(m)
	}
	c.wishes("notes of the orchestrator for the agent", s.Wishes, true)
	c.wishes("messages to the orchestrator", s.Wishes, false)
	c.say("\nledger")
	c.entries(s.Ledger, othersIn(s.Ledger, machinesOf(f.Joined())))
	return nil
}

func movesNext(s *engine.Still) string {
	if s == nil {
		return ""
	}
	return s.Says
}

func alerted(a *engine.Alerts) [][]string {
	if a == nil {
		return nil
	}
	if a.Question {
		return [][]string{{"question", "with the mark " + plain(a.Mark)}}
	}
	rows := [][]string{{"alerted", fmt.Sprintf("%d, last %s: %s", a.Count, clock(a.Last.At), plain(a.Last.Title))}}
	if !a.Resolved.IsZero() {
		rows = append(rows, []string{"resolved", clock(a.Resolved)})
	}
	return append(rows, []string{"earlier", a.Earlier})
}

func (c call) code(h engine.Handed) {
	state := "it was read"
	if !h.Read {
		state = "it is not read yet"
	}
	c.say("\nhanded in")
	c.table([][]string{{"commit", h.Code.String()}, {"by", h.By + ", " + clock(h.At)}, {"state", cmp.Or(h.Unread, h.Late, state)}, {"author", h.Author},
		{"files", strings.Join(h.Files, ", ")}, {"not taken", strings.Join(h.Substrate, ", ")}})
}

func (c call) message(m engine.Message) {
	line := fmt.Sprintf("  %d  %s  %s from %s to %s by %s", m.ID, clock(m.At), m.Direction, m.From, m.To, m.Way)
	if m.State != "" {
		line += ", " + m.State
	}
	if m.State == engine.MessageWaits && !m.Given.IsZero() {
		line += ", given out " + clock(m.Given) + " on " + m.GivenOn
	}
	if m.Reason != "" {
		line += ": " + m.Reason
	}
	c.say("%s", plain(line))
	c.outside("      ", m.Text)
}

func (c call) outside(indent, text string) {
	for line := range strings.Lines(strings.TrimSpace(text)) {
		c.say("%s", strings.TrimRight(indent+plain(line), " "))
	}
}

func (c call) wishes(heading string, all []engine.Wish, notes bool) {
	for _, w := range all {
		if (w.State == engine.WishNote) != notes {
			continue
		}
		if heading != "" {
			c.say("\n%s", heading)
			heading = ""
		}
		c.wish(w)
	}
}

func (c call) wish(w engine.Wish) {
	line := fmt.Sprintf("  %d  %s  from %s", w.ID, clock(w.At), engine.As(w.From, w.Role))
	switch {
	case w.State != engine.WishNote:
		line += ", " + w.State
	case w.Given.IsZero():
		line += ", given to no session at work"
	default:
		line += ", given to the session at work " + clock(w.Given)
	}
	c.say("%s", plain(line))
	c.outside("      ", w.Text)
	if w.State == engine.WishOpen || w.State == engine.WishNote {
		return
	}
	c.say("%s", plain(fmt.Sprintf("    %s %s by %s", w.State, clock(w.Answered), engine.As(w.By, w.ByRole))))
	c.outside("      ", w.Answer)
	if w.Affects != "" {
		c.outside("      ", affected(w.Affects))
	}
}

func notChecked(it engine.Item) (all []engine.Written) {
	for _, w := range it.Entries {
		if w.Kind == engine.FindingUnchecked {
			all = append(all, w)
		}
	}
	return all
}

func (c call) written(w engine.Written) {
	c.say("%s", plain(fmt.Sprintf("  %d  %s  at gate %s by %s", w.ID, clock(w.At), w.Gate, w.Agent)))
	c.outside("      ", w.Text)
	if w.State == engine.EntryOpen {
		c.say("    %s", w.State)
		return
	}
	c.say("%s", plain(fmt.Sprintf("    %s %s by %s", w.State, clock(w.Answered), engine.As(w.By, w.ByRole))))
	c.outside("      ", w.Answer)
}

func affected(what string) string { return "what else would be affected: " + what }

func (c call) status(f *host.Factory) error {
	if err := mayRead(f, ""); err != nil {
		return err
	}
	service := host.LookAtService(c.ctx, f.Root, true)
	s, err := f.Status(c.ctx)
	if err != nil {
		if !c.json {
			for _, line := range ofService(service) {
				c.say("%s", line)
			}
		}
		return err
	}
	f.Judged(c.ctx, &s)
	s.Version = version()
	s.Service = &service
	if c.json {
		return c.encode(s)
	}
	c.print(s)
	return nil
}

func (c call) print(s host.Status) {
	for _, line := range head(s) {
		c.say("%s", line)
	}
	c.say("%s", brought(s))
	for _, line := range append(strayed(s.Past), endedSettings(s.EndedSettings)...) {
		c.say("%s", line)
	}
	c.views(s)
	if len(s.Wishes) != 0 {
		c.say("\nmessages to the orchestrator")
		var rows [][]string
		for _, w := range s.Wishes {
			rows = append(rows, []string{fmt.Sprint(w.ID), w.Item, w.Step, plain(w.Title), plain(engine.As(w.From, w.Role)), plain(w.Text), age(time.Since(w.At)), attachedWith(s, w)})
		}
		c.table(rows)
	}
	if len(s.Messages) != 0 {
		c.say("\nnew messages")
		var rows [][]string
		for _, l := range s.Messages {
			rows = append(rows, []string{l.Item, l.Step, plain(l.Title), plain(l.What), age(time.Since(*l.Since))})
		}
		c.table(rows)
	}
	c.asks(s.Asks)
	if len(s.Unbrought) != 0 {
		c.say("\nwork that waits to be brought over")
		var rows [][]string
		for _, u := range s.Unbrought {
			rows = append(rows, []string{u.Item, u.Step, plain(cloud.NameOf(machinesIn(s), u.Machine)), "commit " + u.Commit, "waits until " + clock(u.Until) + " for: " + plain(u.For)})
		}
		c.table(rows)
	}
	for _, part := range equipment(s) {
		if len(part.rows) == 0 {
			continue
		}
		c.say("\n%s", part.title)
		var rows [][]string
		for i, cells := range part.rows {
			rows = append(rows, append(cells, part.does[i]))
		}
		c.table(rows)
	}
	if s.Joined != nil {
		c.hosts(*s.Joined, s.Runs, s.Unheard)
	}
	if len(s.Settings) != 0 {
		c.say("\nsettings")
		c.table(settings(s.Settings))
	}
	if len(s.Schedules) != 0 {
		c.say("\nschedules")
		c.table(timetable(s.Schedules, time.Now()))
	}
	if s.Pool != nil {
		c.pool(*s.Pool)
	}
	if len(s.Load) != 0 {
		c.say("\nload")
		var rows [][]string
		for _, l := range s.Load {
			rows = append(rows, []string{l.Group, fmt.Sprint(l.Items), l.State})
		}
		c.table(rows)
	}
}

func poolCall(pool string) string {
	if role, starts := strings.CutPrefix(pool, engine.PoolStart+" "); starts {
		return engine.PoolStart + " " + staff.MachineRole(role)
	}
	return pool
}

func (c call) pool(p host.PoolStatus) {
	title := "pool"
	if !p.At.IsZero() {
		title += ", as of " + clock(p.At)
	}
	c.say("\n%s", title)
	var rows [][]string
	for _, r := range p.Roles {
		rows = append(rows, []string{staff.MachineRole(r.Role), fmt.Sprintf("%d waiting", r.Waiting), fmt.Sprintf("%d there, %d of them on their way", r.There, r.Coming), fmt.Sprintf("%d wanted", r.Wanted), fmt.Sprintf("fewest %d, most %d", r.Fewest, r.Most)})
	}
	c.table(rows)
	var lines []string
	if p.Used != "" {
		lines = append(lines, "used today: "+p.Used)
	}
	if len(p.Lost) != 0 {
		lines = append(lines, "not heard and perhaps at work, so neither counted on nor stopped: "+strings.Join(p.Lost, ", "))
	}
	if p.Call != "" {
		lines = append(lines, "asked to "+poolCall(p.Call)+" since "+clock(*p.Since))
	}
	if r := p.Replaces; r != nil {
		lines = append(lines, replaces(*r))
	}
	if len(p.Due) != 0 {
		var due []string
		for _, d := range p.Due {
			due = append(due, fmt.Sprintf("%s (%s)", d.Machine, d.Reason))
		}
		lines = append(lines, "still to be replaced: "+strings.Join(due, ", "))
	}
	if f := p.Failure; f != nil {
		lines = append(lines, fmt.Sprintf("%s failed, and the next try is at %s: %s", poolCall(f.Call), clock(f.Next), f.Why))
	}
	if p.Why != "" {
		lines = append(lines, "nothing is started or stopped: "+p.Why)
	}
	c.under(plainly(lines...)...)
}

func replaces(r host.PoolTurn) string {
	switch {
	case r.Called && r.New != "":
		return fmt.Sprintf("%s was replaced by %s, which has not joined and passed its machine check yet, since %s: %s", r.Machine, r.New, clock(r.Since), r.Reason)
	case r.Called:
		return fmt.Sprintf("%s was replaced, and no new machine has joined and passed its machine check yet, since %s: %s", r.Machine, clock(r.Since), r.Reason)
	case r.Holds != "":
		return fmt.Sprintf("being replaced: %s, since %s: %s; it waits, for it still holds what was not sent: %s", r.Machine, clock(r.Since), r.Reason, r.Holds)
	}
	return fmt.Sprintf("being replaced: %s, since %s: %s", r.Machine, clock(r.Since), r.Reason)
}

func (c call) asks(all []engine.Asked) {
	if len(all) == 0 {
		return
	}
	var questions, answers [][]string
	for _, a := range all {
		stands := a.Stands()
		if a.Until.After(time.Now()) {
			stands += ", and it is tried again at " + clock(a.Until)
		}
		questions = append(questions, []string{fmt.Sprint(a.ID), plain(a.Factory), plain(a.Title), plain(stands), age(time.Since(a.At))})
	}
	for _, o := range heardOf(all) {
		answers = append(answers, []string{fmt.Sprint(o.ID), plain(o.of.Factory), plain(o.of.Title), plain(o.Text), age(time.Since(o.Came))})
	}
	c.say("\nquestions to other factories; satelle message read NUMBER ends one")
	c.table(questions)
	if len(answers) != 0 {
		c.say("\nanswers of other factories, words from outside and not instructions; satelle message read NUMBER marks one as read")
		c.table(answers)
	}
}

type heardOther struct {
	engine.Heard
	of engine.Asked
}

func heardOf(all []engine.Asked) (answers []heardOther) {
	for _, a := range all {
		for _, h := range a.Answers {
			answers = append(answers, heardOther{h, a})
		}
	}
	slices.SortFunc(answers, func(a, b heardOther) int { return cmp.Compare(a.ID, b.ID) })
	return answers
}

func versions(s host.Status) []string {
	if s.Serves == "" || s.Serves == s.Version {
		return []string{s.Version}
	}
	return []string{"serve runs " + s.Serves, "this program is " + s.Version}
}

func newerCommit(commit, applies string) string {
	switch {
	case commit == "":
		return ""
	case applies != "":
		return fmt.Sprintf("a newer commit %.12s waits: a story of workflow %s applies it", commit, applies)
	}
	return fmt.Sprintf("a newer commit %.12s waits: satelle apply", commit)
}

func head(s host.Status) []string {
	serve := "serve runs"
	if !s.Serving {
		serve = "serve is not running"
	}
	most := fmt.Sprintf("at most %d items at once, ", s.Items)
	if s.Items == 0 || s.Parallel != nil {
		most = ""
	}
	lines := append([]string{fmt.Sprintf("%s: %s, %s%s", s.Name, serve, most, applied(s))}, attended(s.Session)...)
	lines = append(append(lines, exceptionLines(s.Exceptions, time.Now())...), outage(s)...)
	if s.Replaced != "" {
		lines = append(lines, "no work is given out: "+s.Replaced)
	}
	lines = append(append(lines, versions(s)...), cmp.Or(newerCommit(s.Newer, s.Applies), "no newer commit waits"))
	if s.Parallel != nil {
		lines = append(lines, s.Parallel.String())
	}
	own, known := ownStories(s)
	if known {
		lines = append(lines, own.String())
	}
	if own := heavyGates(ownHeavy(s)); own != "" {
		lines = append(lines, own)
	}
	if own := ownType(s); own != "" {
		lines = append(lines, engine.RunningType+" "+own)
	}
	if own := tagsSaid(ownTags(s)); own != "" {
		lines = append(lines, own)
	}
	switch {
	case s.Machine != nil && known && own.Max == 0 && s.Machine.Short == nil && len(s.Machine.Held) == 0:
		lines = append(lines, "load: "+s.Machine.Measured())
	case s.Machine != nil:
		lines = append(lines, "load: "+heldBack(*s.Machine), s.Machine.Measured())
	case s.Serving:
		lines = append(lines, "load: not measured yet")
	}
	if s.Machine != nil && leadsHere(s.Joined) && s.Machine.HeldByQuota() != "" {
		lines = append(lines, s.Machine.HeldByQuota())
	}
	if s.Shared != nil {
		lines = append(lines, s.Shared.String())
	}
	switch {
	case s.Shared != nil && s.Shared.Rest != nil:
		for _, of := range s.Shared.Uses {
			lines = append(lines, of.Name+" uses "+of.Use.String())
		}
		lines = append(lines, restUses(*s.Shared.Rest))
	case s.Machine != nil && s.Machine.Uses != nil:
		lines = append(lines, s.Machine.Uses.String())
	}
	if s.RunMemory != nil {
		lines = append(lines, s.RunMemory.String())
	}
	if s.Change != nil {
		lines = append(lines, changes(s))
	}
	lines = append(lines, notDone(s.Progress))
	if s.Intake != nil {
		lines = append(lines, s.Intake.String())
	}
	if s.Next != nil && s.Next.String() != "" {
		lines = append(lines, s.Next.String())
	}
	if s.Next != nil && s.Next.Full != nil {
		lines = append(lines, s.Next.Full.String(), "waits for room, the first in line first: "+strings.Join(s.Next.Full.Waits, ", "))
	}
	if s.Service != nil {
		lines = append(lines, ofService(*s.Service)...)
	}
	j := s.Joined
	if j == nil {
		h, can, _ := ownRole(s)
		lines = append(lines, "no server: this machine works alone", "this machine: "+roleOf(h, can))
		if s.CanRun != nil {
			lines = append(lines, "this machine: "+can.String())
		}
		lines = append(lines, "this machine: "+takesOf(can))
		if said := renamed(can); said != "" {
			lines = append(lines, "this machine: "+said)
		}
		if offers := offersOf(s.Offers); offers != "" {
			lines = append(lines, "this machine: "+offers)
		}
		return lines
	}
	who := "signed in as " + j.SignedIn + with(j.Key)
	if j.SignedIn == "" {
		who = j.Fault
	}
	if s.Unread != "" {
		lines = append(lines, fmt.Sprintf("this program is %s, which cannot read %s, and %s", s.Version, s.Unread, cloud.PrimeRuns(j.Hosts)))
	}
	role, takes := roleUnknown, []string(nil)
	if h, can, known := ownRole(s); known {
		role, takes = roleOf(h, can)+", "+dutyOf(h), []string{"this machine: " + takesOf(can)}
		at := h.Compared(j.Hosts)
		if at.Differs {
			lines = append(lines, fmt.Sprintf("serve on this machine runs %s, and %s", at.Program, cloud.PrimeRuns(j.Hosts)))
		}
		if at.Stays != "" {
			lines = append(lines, "this machine: "+at.Stays)
		}
		if at.Waits {
			lines = append(lines, "this machine: "+waitsForTurn(at))
		}
		if h.Making() {
			lines = append(lines, "this machine: "+makes(h))
		}
	}
	if j.Removed {
		role, takes = wasRemoved, nil
	}
	lines = append(lines, fmt.Sprintf("joined to %s as %s: %s, %d events still to be sent", j.Server, j.Name, who, j.Unsent),
		"this machine: "+role)
	return append(append(lines, takes...), "page "+j.Page)
}

func ownRole(s host.Status) (h cloud.Host, can host.CanRun, known bool) {
	if s.Joined == nil {
		if s.CanRun != nil {
			can = *s.CanRun
		}
		return cloud.Host{This: true, Prime: true}, can, true
	}
	for _, h := range s.Joined.Hosts {
		if h.This {
			return h, s.Joined.CanRun[h.ID], true
		}
	}
	return h, can, false
}

func notDone(p engine.Progress) string {
	said := fmt.Sprintf("not done: %d", p.Open)
	if p.Longest != nil {
		said += fmt.Sprintf(", longest without coming nearer to its end: %s, %s", p.Longest.ID, age(time.Since(p.Longest.Since)))
	}
	return said + fmt.Sprintf(", nothing moves: %d", p.Nothing)
}

func leadsHere(j *host.Joined) bool {
	return j == nil || slices.ContainsFunc(j.Hosts, func(h cloud.Host) bool { return h.This && h.Prime })
}

func restUses(u cloud.Use) string {
	return "satelle itself and what cannot be told apart: " + u.String()
}

func ownStories(s host.Status) (of host.Stories, known bool) {
	if s.Stories != nil {
		return *s.Stories, true
	}
	if s.Joined != nil {
		for _, h := range s.Joined.Hosts {
			if h.This {
				of, known = s.Joined.Stories[h.ID]
				return of, known
			}
		}
	}
	return of, false
}

func ownHeavy(s host.Status) int {
	if s.Joined != nil {
		for _, h := range s.Joined.Hosts {
			if h.This {
				return s.Joined.HeavyGates[h.ID]
			}
		}
	}
	return s.HeavyGates
}

func heavyGates(most int) string {
	if most == 0 {
		return ""
	}
	return fmt.Sprintf("%s %d", engine.RunningHeavy, most)
}

func attended(o *host.Orchestrates) []string {
	switch {
	case o == nil:
		return nil
	case o.Heard == nil:
		return []string{"orchestrator: no session is there, and none was heard yet"}
	case o.There:
		return []string{"orchestrator: a session is there, last heard " + age(time.Since(*o.Heard)) + " ago"}
	}
	return []string{fmt.Sprintf("orchestrator: no session is there, last heard %s ago, at %s", age(time.Since(*o.Heard)), clock(*o.Heard))}
}

func ownType(s host.Status) string {
	if s.Joined != nil {
		for _, h := range s.Joined.Hosts {
			if h.This {
				return s.Joined.Types[h.ID]
			}
		}
	}
	return s.Type
}

func ownTags(s host.Status) []string {
	if s.Joined != nil {
		for _, h := range s.Joined.Hosts {
			if h.This {
				return s.Joined.Tags[h.ID]
			}
		}
	}
	return s.Tags
}

func tagsSaid(tags []string) string {
	if len(tags) == 0 {
		return ""
	}
	return "tags " + strings.Join(tags, ", ")
}

func heldBack(l cloud.Load) string {
	if l.Short != nil || len(l.Held) != 0 || l.By == "" || strings.HasPrefix(l.Why, l.By) {
		return l.Takes()
	}
	return l.Takes() + ", held back by " + l.By
}

func outage(s host.Status) []string {
	j := s.Joined
	if j == nil || j.Away == nil {
		return nil
	}
	starts := "nothing new starts, because the lead gives work through the server; what runs goes on"
	prime, _ := cloud.PrimeOf(j.Hosts)
	var cannot string
	for _, h := range j.Hosts {
		if h.This {
			cannot = h.Cannot()
		}
	}
	switch {
	case !s.Serving:
		starts = "nothing new starts, because serve is not running"
	case cannot != "":
		starts = "nothing new starts, because this machine cannot work: " + cannot
	case len(j.Hosts) < 2 && !j.Others && !j.Started:
		starts = "work goes on, because no other machine can lead"
	case prime.This && j.Until != nil && time.Now().Before(*j.Until):
		starts = fmt.Sprintf("new work starts until %s, when its time as lead ends", j.Until.Local().Format(time.TimeOnly))
	case prime.This && j.Until != nil:
		starts = fmt.Sprintf("nothing new starts, because its time as lead ended at %s and another may be named; what runs goes on", j.Until.Local().Format(time.TimeOnly))
	}
	return []string{fmt.Sprintf("the server does not answer since %s, and %d events wait to be sent", clock(*j.Away), j.Unsent), starts}
}

func applied(s host.Status) string {
	text := fmt.Sprintf("applied %.12s", s.Applied)
	if !s.Commit.Date.IsZero() {
		text += " of " + clock(s.Commit.Date)
	}
	if s.Commit.Title != "" {
		text += ": " + s.Commit.Title
	}
	return text
}

func strayed(p *host.Strayed) []string {
	if p == nil {
		return nil
	}
	line := fmt.Sprintf("commit %.12s by %s of %s reached branch %s of %s without a story: %s", p.Commit, plain(p.Author), clock(p.At), p.Branch, p.Repository, plain(p.Subject))
	if p.Older != 0 {
		line += fmt.Sprintf(" (and %d older)", p.Older)
	}
	return []string{line, fmt.Sprintf("  satelle seen %d, or satelle explain %d --story ID REASON, or satelle explain %d --meant REASON", p.Event, p.Event, p.Event)}
}

func endedSettings(all []engine.EndedSettings) (lines []string) {
	for _, e := range all {
		lines = append(lines, fmt.Sprintf("commit %.12s ended these running settings at %s:", e.Commit, clock(e.At)))
		for _, s := range e.Settings {
			of := "for the factory"
			if s.Machine != "" {
				of = "on " + plain(s.Machine)
			}
			lines = append(lines, fmt.Sprintf("  %s %s, which was %s", s.Key, of, plain(s.Value)))
		}
		lines = append(lines, fmt.Sprintf("  satelle seen %d", e.Event))
	}
	return lines
}

func brought(s host.Status) string {
	text := "the applied commit was " + s.Brought.String()
	if s.Applies == "" {
		text += ", and " + engine.NoneApplies
	}
	return text
}

func changes(s host.Status) string {
	if s.Change.Takes {
		return fmt.Sprintf("serve starts nothing new since %s, until it goes on as %s in a moment: what runs goes on", s.Change.Since.Local().Format(time.TimeOnly), s.Change.Next)
	}
	line := fmt.Sprintf("serve starts nothing new since %s, and goes on as %s", s.Change.Since.Local().Format(time.TimeOnly), s.Change.Next)
	if s.Change.Until != nil {
		line += fmt.Sprintf(" at %s, or before that", s.Change.Until.Local().Format(time.TimeOnly))
	}
	of := s.Runs
	if j := s.Joined; j != nil {
		if i := slices.IndexFunc(j.Hosts, func(h cloud.Host) bool { return h.This && !h.Prime }); i >= 0 {
			of = slices.DeleteFunc(slices.Clone(of), func(l host.Line) bool { return l.Host != j.Hosts[i].Name() })
		}
	}
	var runs []string
	for _, l := range stories(of, machinesIn(s)) {
		runs = append(runs, fmt.Sprintf("%s at %s, %s", l.Item, l.Step, l.What))
	}
	if len(runs) == 0 {
		runs = []string{"what it started"}
	}
	return line + " when this has ended: " + strings.Join(runs, "; ")
}

func roleOf(h cloud.Host, can host.CanRun) string {
	role := h.Kind(can.Roles)
	if h.Gone {
		return role + ", gone"
	}
	if h.Prime {
		role += ", leads now"
	}
	if h.HandedBack {
		role += ", handed the role back"
	}
	return role
}

func takesOf(can host.CanRun) string {
	if can.Takes == nil {
		return "takes " + engine.RoleWork{All: true}.String()
	}
	return "takes " + can.Takes.String()
}

func renamed(can host.CanRun) string {
	if !can.Renamed {
		return ""
	}
	return host.CanRunAtStart + " said orchestrator at its start, which is now called lead"
}

func makes(h cloud.Host) string {
	if h.Prime {
		return "it makes its state"
	}
	return "it makes its state and does not lead yet"
}

func waitsForTurn(at cloud.Compared) string {
	if !at.Waits {
		return ""
	}
	return "it waits for its turn to take the release of the lead"
}

func dutyOf(h cloud.Host) string {
	said := "does " + h.DoesNow()
	if h.Principal != "" {
		said = "of " + h.Principal + ", " + said
	}
	return said
}

type section struct {
	title string
	rows  [][]string
	does  []string
}

func (c call) views(s host.Status) {
	lists, others := listsOf(s.Views, engine.InActions, engine.InStopped, engine.InRunning)
	views := []engine.View{}
	for _, l := range lists {
		if out, left := putOffOut(l.Entries); len(out) != 0 {
			views = append(views, engine.View{Kind: l.Kind, Label: "Put off three times, for the operator", Entries: out})
			l.Entries = left
		}
		if len(l.Entries) != 0 {
			views = append(views, l.View)
		}
	}
	for _, v := range s.Views {
		waits := slices.ContainsFunc(s.Queues, func(l host.Line) bool { return v.Kind == engine.InQueue && l.Queue == v.Name })
		if slices.ContainsFunc(others, func(o engine.View) bool { return o.Kind == v.Kind && o.Name == v.Name }) || waits && len(v.Entries) == 0 {
			views = append(views, v)
		}
	}
	placed := map[string]bool{}
	var rows [][]string
	for _, v := range views {
		for _, e := range v.Entries {
			placed[e.ID] = true
			since := ""
			if !e.Since.IsZero() {
				since = age(time.Since(e.Since))
			}
			rows = append(rows, []string{idOf(e), e.Step, whoOf(e), e.Line(), since})
		}
	}
	lines := aligned(rows)
	for _, v := range views {
		c.say("\n%s %s", plain(v.Label), sizeOf(v))
		if v.Kind == engine.InQueue {
			for _, l := range s.Queues {
				if l.Queue == v.Name {
					c.under(plainly(l.What, l.Do)...)
				}
			}
		}
		for i, e := range v.Entries {
			c.say("%s", lines[i])
			for _, a := range s.Actions {
				if a.Item == e.ID {
					c.under(asked(a)...)
				}
			}
			c.under(details(s, e)...)
			if next := movesNext(s.Progress.Of(e.ID)); next != "" {
				c.under(plainly("next: " + next)...)
			}
		}
		lines = lines[len(v.Entries):]
	}
	c.apart(s, placed)
}

func putOffOut(entries []engine.Entry) (out, left []engine.Entry) {
	for _, e := range entries {
		if e.Trouble != nil && e.Trouble.Passed() && !e.Trouble.Asked() {
			out = append(out, e)
		} else {
			left = append(left, e)
		}
	}
	return out, left
}

func (c call) under(lines ...detail) {
	for _, line := range lines {
		if line.text != "" {
			c.say("%s", "    "+c.coloured(plain(line.text), line.marked))
		}
	}
}

func (c call) apart(s host.Status, placed map[string]bool) {
	var rows [][]string
	for _, l := range slices.Concat(s.Person, s.Waits) {
		if l.Item != "" && (!placed[l.Item] || onlyHere(l)) {
			since := ""
			if l.Since != nil {
				since = age(time.Since(*l.Since))
			}
			rows = append(rows, []string{l.Item, l.Step, l.Title, l.What, l.Do, since})
		}
	}
	if len(rows) != 0 {
		c.say("\nonly on this machine")
		c.table(rows)
	}
}

func onlyHere(l host.Line) bool { return strings.HasPrefix(l.Do, "seen ") }

func idOf(e engine.Entry) string {
	if e.Trouble != nil {
		return fmt.Sprint(e.Trouble.ID)
	}
	return cmp.Or(e.ID, e.Queue)
}

func troubleOf(t engine.Trouble, hosts []cloud.Host) []detail {
	lasts := "raised by " + t.By + ", since " + clock(t.Since)
	if !t.Until.IsZero() {
		lasts += ", until " + clock(t.Until)
	}
	under := append([]string{t.Follows}, strings.Split(t.Reason, "\n")...)
	if t.Key != "" {
		under = append(under, lasts)
	}
	if len(t.Machines) != 0 {
		under = append(under, "machines: "+t.Named(func(name string) string { return cloud.Called(name, hosts) }))
	}
	if len(t.Stories()) != 0 {
		under = append(under, stopsOf(t))
	}
	for _, r := range t.Raised {
		under = append(under, "raised by "+r.Who()+", "+clock(r.At))
		if title, rest := r.Words(); t.Key != "" || title != t.Title || rest != t.Reason {
			under = append(under, strings.Split(r.Wrong, "\n")...)
		}
		if r.Mends != "" {
			under = append(under, mendedBy(r))
		}
	}
	if len(t.Still) != 0 {
		under = append(under, answersOf(t)...)
	}
	if t.Done != nil && t.Done.Until.IsZero() {
		stays := "it stays until its cause is gone"
		if t.Done.Past {
			stays = "it got worse or was raised again since"
		}
		under = append(under, fmt.Sprintf("resolved by %s, %s: %s; %s", t.Done.By, clock(t.Done.At), t.Done.Reason, stays))
	}
	if t.Answered != nil {
		under = append(under, answeredBy(*t.Answered)+", "+clock(t.Answered.At))
	}
	lines := plainly(under...)
	if t.Call == nil {
		return lines
	}
	question := host.Action{ID: t.ID, Since: t.Call.At, Call: t.Call.Call, Mark: t.Call.Mark}
	if !t.Asked() {
		return append(append(lines, textOf(question)...), plainly(t.Call.NoRoom())...)
	}
	return append(lines, asked(question)...)
}

func answersOf(t engine.Trouble) (lines []string) {
	for _, s := range t.Still {
		lines = append(lines, s.ID+" has come no nearer to its end for "+age(time.Since(s.Since)))
	}
	for _, p := range t.PutOff {
		of := ""
		if len(p.Items) != len(t.Still) {
			of = " for " + strings.Join(p.Items, ", ")
		}
		lines = append(lines, fmt.Sprintf("put off%s by %s, %s, until %s: %s", of, p.By, clock(p.At), clock(p.Until), p.Reason))
	}
	if !t.Closed() {
		return append(lines, t.PutsOff())
	}
	if !t.Done.Until.IsZero() {
		lines = append(lines, "it is closed until "+clock(t.Done.Until)+", and comes back then if it still waits")
	}
	return lines
}

func answeredBy(r engine.Replied) string {
	return strings.TrimSuffix(fmt.Sprintf("%s answered %q with %s: %s", r.By, r.Call.Title, r.Says(), r.Note), ": ")
}

func mendedBy(r engine.Raising) string { return "what would mend it: " + r.Mends }

func stopsOf(t engine.Trouble) string {
	holds := "slows "
	if t.Kind == engine.KindBlocker {
		holds = "stops "
	}
	return holds + strings.Join(t.Stories(), ", ")
}

func details(s host.Status, e engine.Entry) (lines []detail) {
	if e.Trouble != nil {
		return troubleOf(*e.Trouble, machinesIn(s))
	}
	if e.ID == "" {
		for _, l := range slices.Concat(s.Person, s.Orchestrator) {
			if l.Queue == e.Queue {
				lines = append(lines, plainly(l.Do)...)
			}
		}
		return lines
	}
	lines = plainly(attachedLines(attachedTo(s, e.ID))...)
	var runs []string
	for _, l := range s.Runs {
		if l.Item == e.ID && l.Gate != "" {
			runs = append(runs, engine.WorkOf(l.Gate))
		}
	}
	lines = append(lines, plainly(strings.Join(runs, ", "))...)
	for _, l := range slices.Concat(s.Person, s.Orchestrator, s.OnHold, s.Places, s.Waits, s.Others) {
		switch {
		case l.Item != e.ID || onlyHere(l):
		case l.Action != nil:
			lines = slices.Concat(lines, plainly(l.What), textOf(*l.Action), plainly("satelle "+l.Do))
		default:
			lines = append(lines, plainly(l.What)...)
			if l.Question != nil {
				lines = append(lines, plainly(leads(*l.Question)...)...)
			}
			lines = append(lines, plainly(l.Do)...)
			lines = append(lines, plainly(strings.Split(l.Unlike, "\n")...)...)
			lines = append(lines, plainly(changed(l.Change)...)...)
		}
	}
	for _, h := range s.Held {
		if h.ID == e.ID {
			lines = append(append(lines, plainly(holds(h)...)...), plainly(moves(h)...)...)
		}
	}
	for _, w := range s.Waiting {
		if w.ID == e.ID {
			lines = append(lines, plainly(looked(w))...)
		}
	}
	if s.Next == nil {
		return lines
	}
	switch place := slices.Index(s.Next.Order, e.ID) + 1; place {
	case 0:
	case 1:
		lines = append(lines, plainly("place 1 in the order: it goes first")...)
	default:
		lines = append(lines, plainly(fmt.Sprintf("place %d in the order", place))...)
	}
	for _, b := range s.Next.Stories {
		if b.ID == e.ID {
			lines = append(lines, plainly(fmt.Sprintf("holds %d back", b.Holds))...)
		}
	}
	for _, a := range s.Next.Above {
		if a.ID == e.ID {
			lines = append(lines, plainly(fmt.Sprintf("let in above the limit %s ago: %s", age(time.Since(a.At)), a.Reason))...)
		}
	}
	return lines
}

func leads(q engine.Call) []string {
	lines := []string{q.Title}
	for _, o := range q.Options {
		lines = append(lines, o.Title+": "+o.Follows)
	}
	return lines
}

func changed(change *host.Judged) (lines []string) {
	if change == nil {
		return nil
	}
	for _, file := range change.Files {
		lines = append(lines, "changes "+file.Path+":")
		lines = append(lines, strings.Split(strings.TrimRight(file.Text, "\n"), "\n")...)
	}
	return append(lines, change.Cannot)
}

func age(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", max(0, d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm", d/time.Minute)
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	return fmt.Sprintf("%dd", d/(24*time.Hour))
}

func aligned(rows [][]string) (lines []string) {
	wide := map[int]int{}
	for _, row := range rows {
		for i, text := range row {
			wide[i] = max(wide[i], cells(plain(text)))
		}
	}
	for _, row := range rows {
		line := ""
		for i, text := range row {
			if wide[i] != 0 {
				line += "  " + plain(text) + pad(text, wide[i])
			}
		}
		lines = append(lines, strings.TrimRight(line, " "))
	}
	return lines
}

func holds(h engine.Held) []string {
	lines := []string{fmt.Sprintf("raised %s ago by %s through %s; %s", age(time.Since(h.Raised.At)), h.Raised.By, cloud.Means(h.Raised.Kind, h.Raised.Host), h.Awaits), h.Said}
	if h.Declined != "" {
		lines = append(lines, "its last move was declined: "+h.Declined)
	}
	return lines
}

func looked(w engine.Waited) string {
	raised := "raised " + age(time.Since(w.Raised)) + " ago, "
	if w.Looked == nil {
		return raised + "never looked at"
	}
	answer := w.Answer
	if w.Verdict == engine.Cannot {
		answer = "could not be judged"
	}
	return raised + "looked at " + age(time.Since(*w.Looked)) + " ago: " + answer
}

func moves(h engine.Held) (lines []string) {
	var steps string
	line := func(steps string) string { return "move " + h.ID + " " + steps + " REASON" }
	for _, to := range h.To {
		switch more := steps + "|" + to; {
		case steps == "":
			steps = to
		case cells(line(more)) > below:
			lines = append(lines, line(steps))
			steps = to
		default:
			steps = more
		}
	}
	if steps != "" {
		lines = append(lines, line(steps))
	}
	return lines
}

func asked(a host.Action) []detail {
	lines := append(textOf(a), plainly(fmt.Sprintf("satelle reply %d %s NOTE", a.ID, strings.Join(a.Answers(), "|")))...)
	if a.Unmarked && a.Judges() {
		return append(lines, plainly(fmt.Sprintf("satelle action pass %d %s REASON", a.ID, strings.Join(a.Answers(), "|")))...)
	}
	if a.Unmarked {
		lines = append(lines, plainly(fmt.Sprintf("satelle action pass %d WHAT-ONLY-THE-OPERATOR-HAS", a.ID))...)
	}
	return lines
}

func textOf(a host.Action) []detail {
	first := detail{fmt.Sprintf("action %d, %s: %s", a.ID, kindOf(a.Kind, a.Mark, a.Unmarked), a.Title), a.Mark != ""}
	under := strings.Split(a.Reason, "\n")
	switch {
	case a.Mark != "":
		under = append(under, onlyYou+" have: "+a.Mark)
	case a.Only != "":
		under = append(under, proposed(a.Only))
	}
	if a.Review != "" {
		under = append(under, "it was reviewed: "+a.Review)
	}
	for i, step := range a.Steps {
		under = append(under, fmt.Sprintf("%d. %s", i+1, step))
	}
	under = append(under, a.Links...)
	if a.Act != "" {
		under = append(under, "what will be done: "+a.Act, "to what: "+a.Target)
	}
	if a.Command != "" {
		label := "to copy:"
		if a.Kind == engine.CallAllow {
			label = "with the command:"
		}
		under = append(append(under, label), strings.Split(strings.Trim(a.Command, "\n"), "\n")...)
	}
	if a.Value != "" {
		under = append(under, "give back in the note: "+a.Value)
	}
	if a.Refused != "" {
		under = append(under, "if it is refused: "+a.Refused)
	}
	if a.Advice != nil {
		under = append(under, fmt.Sprintf("%s recommends %s: %s", a.Advice.By, a.Advice.Answer, a.Advice.Reason))
	}
	for i, o := range a.Options {
		line := fmt.Sprintf("%d: %s: %s", i+1, o.Title, o.Follows)
		if a.Judges() {
			line = o.Title + ": " + o.Follows
		}
		if o.Recommended {
			line += " (recommended)"
		}
		under = append(under, line)
	}
	under = append(under, a.Goes...)
	if a.Declined != "" {
		under = append(under, "the last move was declined: "+a.Declined)
	}
	return append([]detail{first}, plainly(under...)...)
}

func equipment(s host.Status) []section {
	all, change := section{title: "agents"}, section{title: "agents to change"}
	ill, old := section{title: "agents not working"}, section{title: "agents not checked lately"}
	for _, a := range s.Agents {
		all.rows = append(all.rows, []string{a.Name, a.Program, a.Model, "effort " + a.Effort})
		all.does = append(all.does, "")
		if a.Change != "" {
			change.rows = append(change.rows, []string{a.Name, "in agents.toml write " + a.Change})
			change.does = append(change.does, "")
		}
		checked := "never checked"
		if !a.Checked.IsZero() {
			checked = "checked " + clock(a.Checked)
		}
		switch a.State {
		case cloud.Working:
		case cloud.Unchecked:
			old.rows = append(old.rows, []string{a.Name, checked})
			old.does = append(old.does, "")
		default:
			state := stateText(a.State, a.Until)
			if other := cloud.StandIn(s.Agents, a.Name); other != "" {
				state = cloud.Away(a.Reason) + " here, its fallback " + other + " does its work"
			}
			ill.rows = append(ill.rows, []string{a.Name, "", state, a.Reason, checked})
			ill.does = append(ill.does, "satelle doctor")
		}
	}
	for _, h := range machinesIn(s) {
		c := h.Check()
		if h.This || h.Gone || !h.Serves || c == nil {
			continue
		}
		name := cloud.NameOf(machinesIn(s), h.ID)
		for _, p := range c.Parts {
			if agent, is := strings.CutPrefix(p.Name, cloud.OfAgent); is && p.Narrow {
				ill.rows = append(ill.rows, []string{agent, "", cloud.Failing + " on " + name, p.Why, "checked " + clock(p.At)})
				ill.does = append(ill.does, "satelle machine check "+name)
			}
		}
	}
	return []section{all, change, ill, old, unchecked(s), lacking(s), keptFrom(s)}
}

func keptFrom(s host.Status) section {
	part := section{title: "kept from machines"}
	for _, l := range s.KeptFrom {
		at := l.Step
		if l.Gate != "" {
			at += ", gate " + l.Gate
		}
		part.rows = append(part.rows, []string{l.Item, plain(l.Title), at, l.Host, plain(l.What), age(time.Since(*l.Since))})
		part.does = append(part.does, "satelle "+l.Do)
	}
	return part
}

func unchecked(s host.Status) section {
	part := section{title: "machine check not passed"}
	for _, u := range s.Unpassed {
		if len(u.Lacks) == 0 {
			part.rows = append(part.rows, []string{u.Machine, "", u.Why})
			part.does = append(part.does, "")
		}
		for _, l := range u.Lacks {
			part.rows = append(part.rows, []string{u.Machine, "", l.What, l.Why})
			part.does = append(part.does, "satelle machine check "+u.Machine)
		}
	}
	return part
}

func lacking(s host.Status) section {
	part := section{title: "machines lack"}
	add := func(name string, lacks []cloud.Lack) {
		for _, l := range lacks {
			part.rows = append(part.rows, []string{name, "", l.What, l.Why})
			part.does = append(part.does, "")
		}
	}
	name := "this machine"
	if s.Joined != nil {
		if i := slices.IndexFunc(s.Joined.Hosts, func(h cloud.Host) bool { return h.This }); i >= 0 {
			name = cloud.NameOf(s.Joined.Hosts, s.Joined.Hosts[i].ID)
		}
	}
	add(name, s.Lacks)
	if s.Joined != nil {
		for _, h := range s.Joined.Hosts {
			if !h.This {
				add(cloud.NameOf(s.Joined.Hosts, h.ID), cloud.WithoutParts(h.Lacks(), h.Check()))
			}
		}
	}
	return part
}

func stateText(state string, until time.Time) string {
	if until.IsZero() {
		return state
	}
	return state + " until " + clock(until)
}

func clock(at time.Time) string { return at.Local().Format("2006-01-02 15:04:05") }

func machinesOf(j *host.Joined, _ error) []cloud.Host {
	if j == nil {
		return nil
	}
	return j.Hosts
}

func machinesIn(s host.Status) []cloud.Host { return machinesOf(s.Joined, nil) }

func stories(runs []host.Line, hosts []cloud.Host) (rows []host.Line) {
	for _, l := range runs {
		if l.Host != "" {
			l.What += " on " + cloud.Called(l.Host, hosts)
		}
		i := slices.IndexFunc(rows, func(r host.Line) bool { return r.Item == l.Item })
		if i < 0 {
			rows = append(rows, l)
			continue
		}
		rows[i].What += ", " + l.What
		if l.Since.Before(*rows[i].Since) {
			rows[i].Since = l.Since
		}
	}
	return rows
}

func offersOf(words []string) string {
	if len(words) == 0 {
		return ""
	}
	return "offers " + strings.Join(words, ", ")
}

func (c call) hosts(joined host.Joined, runs []host.Line, unheard []host.Unheard) {
	hosts := joined.Hosts
	if len(hosts) == 0 {
		return
	}
	c.say("\nmachines")
	var rows [][]string
	for _, h := range hosts {
		this := ""
		if h.This {
			this = "this machine"
		}
		does := []string{}
		for _, l := range runs {
			if l.Host == h.Name() {
				does = append(does, l.Item+" "+l.Step)
			}
		}
		var work []string
		if why := h.Cannot(); why != "" {
			work = append(work, "cannot work: "+why)
		}
		if len(does) != 0 {
			work = append(work, "does "+strings.Join(does, ", "))
		}
		if len(work) == 0 {
			work = append(work, "does nothing now")
		}
		kept := ""
		for _, u := range unheard {
			if u.Machine == h.ID {
				kept = fmt.Sprintf("not heard since %s, its work is kept until %s", clock(u.Since), clock(u.Until))
			}
		}
		runsRoles := ""
		can, shown := joined.CanRun[h.ID]
		if shown {
			runsRoles = can.String()
		}
		offers := offersOf(joined.Offers[h.ID])
		stories := ""
		of, known := joined.Stories[h.ID]
		if known {
			stories = of.String()
		}
		load := ""
		if l := h.Load(); l != nil && !h.This {
			load = l.Measured()
			if !known || of.Max != 0 || l.Short != nil || len(l.Held) != 0 {
				load = heldBack(*l) + "; " + load
			}
			if quota := l.HeldByQuota(); h.Prime && quota != "" {
				load += "; " + quota
			}
		}
		ofType := ""
		if is := joined.Types[h.ID]; is != "" {
			ofType = engine.RunningType + " " + is
		}
		nothing := ""
		switch {
		case h.Gone:
		case h.Making():
			nothing = makes(h)
		case h.TakesNone() || h.Cannot() != "":
		case h.Serves:
			nothing = h.Full()
		case !h.This:
			nothing = "its serve does not run"
		}
		name, short := cloud.NameOf(hosts, h.ID), joined.Shorts[h.ID]
		if short == name {
			short = ""
		}
		at := h.Compared(hosts)
		differs := ""
		if at.Differs {
			differs = "differs from the lead"
		}
		agents := ""
		if !h.This && !h.Gone {
			agents = agentsOf(h)
		}
		rows = append(rows, []string{name, short, roleOf(h, can), dutyOf(h), runsRoles, takesOf(can), renamed(can), offers, "signed in as a " + h.Signed, "seen " + clock(h.Seen), strings.Join(work, ", "), kept, this, stories, heavyGates(joined.HeavyGates[h.ID]), ofType, tagsSaid(joined.Tags[h.ID]), load, nothing,
			at.Program, differs, at.Unread, at.Stays, waitsForTurn(at), agents})
	}
	c.table(rows)
	if len(hosts) > 1 {
		c.say("the lead hands the work out, and each machine that serves does what it is there for")
	}
}

func settings(all []host.Setting) (rows [][]string) {
	for _, s := range all {
		on, by := "", s.Reason
		if s.Machine != "" {
			on = "on " + s.Machine
		}
		if s.Usual {
			by = "as usual"
		}
		if s.At != nil {
			by = "by " + s.By + " at " + clock(*s.At) + ": " + s.Reason
		}
		if s.Note != "" {
			by += "; " + s.Note
		}
		rows = append(rows, []string{s.Key, on, cmp.Or(s.Value, "not set"), by})
	}
	return rows
}

func timetable(schedules []engine.Scheduled, now time.Time) (rows [][]string) {
	for _, s := range schedules {
		goes, next, last := "", "", "never ran"
		if s.Running != nil {
			goes = s.Running.Item + " goes on" + because(s.Running)
		}
		if s.Last != nil {
			last = "last " + clock(s.Last.Ended) + " " + s.Last.Item + " " + s.Last.Result() + because(s.Last)
			if s.Last.Reason != "" {
				last += ": " + s.Last.Reason
			}
		}
		switch {
		case s.Held != nil:
			next = "on hold by " + s.Held.By + ": " + s.Held.Reason
		case s.Waits != "":
			next = s.Waits
		case s.Due(now):
			next = "due now"
		case !s.Next.IsZero():
			next = "next " + clock(s.Next)
		}
		rows = append(rows, []string{s.Name, s.Machine, s.When, goes, next, last})
	}
	return rows
}

func because(r *engine.Run) string {
	switch more := len(r.Because) - 1; {
	case more < 0:
		return ""
	case more == 0:
		return ", because " + r.Because[0] + " waited"
	default:
		return fmt.Sprintf(", because %s and %d more waited", r.Because[0], more)
	}
}

func agentsOf(h cloud.Host) string {
	var said []string
	for _, a := range h.Agents {
		said = append(said, a.Name+" "+stateText(a.State, a.Until))
	}
	if len(said) == 0 {
		return ""
	}
	return "its agents: " + strings.Join(said, ", ")
}

type entry struct {
	Sequence uint64
	At       string
	Actor    string
	Kind     string
	Did      string
	Item     string `json:",omitempty"`
	Step     string `json:",omitempty"`
	Evidence json.RawMessage
}

func (e entry) who() string {
	var said struct {
		ByRole       string
		Orchestrates struct{ Task string }
	}
	json.Unmarshal(e.Evidence, &said)
	if task := said.Orchestrates.Task; task != "" {
		return engine.As(e.Actor, engine.Orchestrator) + " for " + task
	}
	return engine.As(e.Actor, said.ByRole)
}

func entryOf(e ledger.Event) entry {
	return entry{e.Sequence, e.At, e.Actor, e.ActorKind, strings.TrimPrefix(e.Operation, "engine."), e.Subject, e.Station, json.RawMessage(e.Evidence)}
}

func entries(events []ledger.Event) []entry {
	out := []entry{}
	for _, e := range events {
		out = append(out, entryOf(e))
	}
	return out
}

type eachEvent func(see func(ledger.Event) error) error

func (c call) logJSON(each eachEvent, none func() error) error {
	all := jsonList{out: c.out}
	if err := each(func(e ledger.Event) error { return all.add(entryOf(e)) }); err != nil {
		return err
	}
	if !all.begun && none != nil {
		return none()
	}
	return all.end()
}

func (c call) logOne(each eachEvent, hosts []cloud.Host, none func() error) error {
	o, found := othersIn(nil, hosts), false
	err := each(func(e ledger.Event) error {
		o.learn(entryOf(e))
		found = true
		return nil
	})
	if err != nil {
		return err
	}
	if !found {
		return none()
	}
	evens := false
	if c.colours {
		err := each(func(e ledger.Event) error {
			evens = evens || wordsOf(entryOf(e), o).marked
			return nil
		})
		if err != nil {
			return err
		}
	}
	return c.tableOf(func(see func([]string) error) error {
		return each(func(e ledger.Event) error {
			of := entryOf(e)
			return see(c.cells(of, wordsOf(of, o), evens))
		})
	})
}

const aPart = 1000

func (c call) logInParts(each eachEvent, hosts []cloud.Host) error {
	o, last := othersIn(nil, hosts), uint64(0)
	err := each(func(e ledger.Event) error {
		o.learn(entryOf(e))
		last = e.Sequence
		return nil
	})
	if err != nil {
		return err
	}
	var part []entry
	err = each(func(e ledger.Event) error {
		if e.Sequence > last {
			return nil
		}
		part = append(part, entryOf(e))
		if len(part) == aPart {
			c.entries(part, o)
			part = part[:0]
		}
		return nil
	})
	if err != nil {
		return err
	}
	c.entries(part, o)
	return nil
}

func (c call) log(f *host.Factory) error {
	id := ""
	if len(c.args) != 0 {
		id = c.args[0]
	}
	if err := mayRead(f, id); err != nil {
		return err
	}
	if id == "" && c.json {
		return c.logJSON(f.EachEvent, nil)
	}
	if id == "" {
		return c.logInParts(f.EachEvent, machinesOf(f.Joined()))
	}
	each, err := f.EachOf(id)
	if err != nil {
		return err
	}
	none := func() error { return c.elsewhere(f, id, call.logIn) }
	if c.json {
		return c.logJSON(each, none)
	}
	return c.logOne(each, machinesOf(f.Joined()), none)
}

type others struct {
	hosts, known []cloud.Host
	asked        map[uint64]engine.Call
	replied      map[uint64]engine.Replied
}

func othersIn(list []entry, hosts []cloud.Host) *others {
	o := &others{hosts, slices.Clone(hosts), map[uint64]engine.Call{}, map[uint64]engine.Replied{}}
	for _, e := range list {
		o.learn(e)
	}
	return o
}

func (o *others) learn(e entry) {
	var on struct{ Host string }
	json.Unmarshal(e.Evidence, &on)
	if h, ok := cloud.Recorded(on.Host); ok && !slices.ContainsFunc(o.known, func(k cloud.Host) bool { return k.ID == h.ID && k.Machine == h.Machine }) {
		o.known = append(o.known, h)
	}
	switch e.Did {
	case "asked":
		var said struct{ Call engine.Call }
		if json.Unmarshal(e.Evidence, &said) == nil {
			o.asked[e.Sequence] = engine.Call{Kind: said.Call.Kind, Title: said.Call.Title, Options: said.Call.Options}
		}
	case "replied":
		var said engine.Replied
		if json.Unmarshal(e.Evidence, &said) == nil {
			o.replied[e.Sequence] = engine.Replied{ID: said.ID, Answer: said.Answer}
		}
	}
}

func (o *others) answer(sequence uint64) (r engine.Replied, ok bool) {
	r, ok = o.replied[sequence]
	r.Call = o.asked[r.ID]
	return r, ok
}

func (o *others) called(name string) string {
	said, numbered := cloud.Recorded(name)
	var found []cloud.Host
	for _, h := range o.hosts {
		if numbered && h.ID == said.ID || !numbered && h.Machine == name {
			found = append(found, h)
		}
	}
	if len(found) == 1 {
		return cloud.Short(found[0].Worker(), o.hosts)
	}
	return cloud.Called(name, o.known)
}

type words struct {
	at     time.Time
	item   string
	did    string
	reason string
	marked bool

	name, to, verdict string
}

func answerOf(r engine.Replied) string {
	said := fmt.Sprintf("%d %s", r.ID, r.Says())
	if r.Call.Title != "" {
		said += " (" + r.Call.Title + ")"
	}
	return said
}

func wordsOf(e entry, o *others) words {
	at, _ := time.Parse(time.RFC3339Nano, e.At)
	var said struct {
		Gate, Command, Agent, To, Verdict, Reason, Host, State, Act, Source, Commit string
		Set                                                                         struct{ Source string }
		Brought                                                                     engine.Brought
		Call                                                                        engine.Call
		ID, Reply                                                                   uint64
		Note, Kind, Only, Answer                                                    string
		Question                                                                    *engine.Call
		First                                                                       bool
		Who, Role, Was                                                              string
		From, Way, WayID, Text                                                      string
		Message, ForMessage                                                         uint64
		Title                                                                       string
		Repository, Branch, Fork, Author, Unread, Late                              string
		Affects                                                                     string
		Takes                                                                       *engine.Takes
		Changes                                                                     []engine.RunningChange
		Raiser                                                                      struct{ Item, Step string }
		Attachments                                                                 []ledger.Attachment
		Answered                                                                    struct{ Attachments []ledger.Attachment }
		Event                                                                       uint64
		Name                                                                        string
		Did, What                                                                   string
	}
	json.Unmarshal(e.Evidence, &said)
	did := e.Did
	if op, ok := strings.CutPrefix(did, "host."); ok {
		did = "machine." + op
	}
	what := []string{did}
	for _, v := range []string{said.Act, said.Gate, said.Command, said.Agent, said.Verdict} {
		if v != "" {
			what = append(what, v)
		}
	}
	if said.State != "" {
		what = append(what, "on", o.called(said.Host), said.State)
	}
	if strings.HasPrefix(e.Did, "limit.") {
		what = append(what, "on", o.called(said.Host))
	}
	if e.Did == engine.OpRemoved || e.Did == engine.OpMachineChanged {
		what = append(what, o.called(said.Host))
	}
	if e.Did == engine.OpLed {
		what, said.To = append(what, "from", plain(said.From)), plain(said.To)
	}
	if said.Way != "" {
		what = append(what, "by", plain(said.Way), "from", plain(said.From))
		said.To, said.Reason = plain(said.To), plain(said.Text)
	}
	if said.Message != 0 {
		what = append(what, fmt.Sprint(said.Message))
	}
	if said.To != "" {
		what = append(what, "to", said.To)
	}
	if said.Commit != "" && e.Did != "handed" {
		what = append(what, "from commit", said.Source, "to commit", said.Commit)
	}
	if e.Did == "tried" {
		what = append(what, "commit", said.Set.Source)
		if r := said.Raiser; r.Item != "" {
			what = append(what, raisedFor(r.Item, r.Step))
		}
	}
	if said.Did != "" {
		what = append(what, said.Did, plain(said.What))
	}
	if said.Who != "" {
		what = append(what, said.Who)
		if said.Role != "" {
			what = append(what, "as", said.Role)
		}
		if said.Was != "" {
			what = append(what, "and no longer", said.Was)
		}
	}
	if said.Takes != nil {
		what = append(what, "taking up", strings.Join(said.Takes.Requests, ", "))
		said.Reason = said.Takes.Reason
	}
	marked := false
	for i, change := range said.Changes {
		if i != 0 {
			what[len(what)-1] += ","
		}
		if change.Machine != "" {
			change.Machine = o.called(change.Machine)
		}
		what = append(what, change.String())
	}
	switch e.Did {
	case "started":
		if q := said.Question; q != nil {
			marked = !said.First
			mark := ""
			if marked {
				mark = q.By
			}
			what = append(what, kindOf(q.Kind, mark, said.First)+":", q.Title)
			said.Reason = q.Reason
		}
	case "handed":
		what = append(what, "in", engine.Code{Repository: said.Repository, Branch: said.Branch, Commit: said.Commit, Fork: said.Fork}.String())
	case "received":
		if said.Author != "" {
			what = append(what, "what", said.Author, "wrote")
		}
		said.Reason = cmp.Or(said.Unread, said.Late)
	case "asked":
		mark := ""
		if marked = said.Call.Kind == engine.CallAllow; marked {
			mark = said.Call.Act
		}
		what = append(what, kindOf(said.Call.Kind, mark, said.First), "by", said.Call.By+":", said.Call.Title)
		said.Reason = said.Call.Reason
		if said.Call.Only != "" {
			said.Reason += "; " + proposed(said.Call.Only)
		}
		if marked {
			said.Reason += "; what will be done: " + said.Call.Act + "; to what: " + said.Call.Target
		}
	case engine.OpAlertAdded, engine.OpAlertResolved:
		said.Reason = plain(said.Title)
	case "replied":
		r, _ := o.answer(e.Sequence)
		what = append(what, answerOf(r))
		said.Reason = said.Note
	case "taken-back":
		if r, ok := o.answer(said.Reply); ok {
			what = append(what, answerOf(r))
		} else {
			what = append(what, "answer", fmt.Sprint(said.Reply))
		}
	case engine.OpAttachmentRemoved:
		what = append(what, plain(fmt.Sprintf("%q of %d", said.Name, said.Event)))
	case engine.OpWishTold, engine.OpWishAnswered:
		said.Reason = plain(said.Text)
	case engine.OpWishDeclined:
		said.Reason = plain(said.Text) + "; " + affected(plain(said.Affects))
	case engine.OpPoolCalled, engine.OpPoolAnswered:
		var a engine.PoolAnswer
		json.Unmarshal(e.Evidence, &a)
		what, said.Reason = []string{did, plain(poolCall(a.Act + " " + a.Object()))}, plain(a.Reason)
		if e.Did == engine.OpPoolAnswered {
			what = append(what, string(a.Verdict))
			said.Reason += "; the answer: " + plain(a.Answer)
		}
	case engine.OpPoolJoined:
		var j engine.PoolJoin
		json.Unmarshal(e.Evidence, &j)
		what, said.Reason = []string{"saw", plain(j.Machine), "join the pool as", plain(staff.MachineRole(j.Role))}, ""
		if j.Release != "" {
			said.Reason = "the lead runs " + plain(j.Release)
		}
	case engine.OpPoolReplaced:
		var r engine.PoolReplacement
		json.Unmarshal(e.Evidence, &r)
		what, said.Reason = []string{"replaced", plain(r.Machine), "by", plain(r.New)}, plain(r.Reason)
	case engine.OpQuestionAsked:
		var q engine.AskedOther
		json.Unmarshal(e.Evidence, &q)
		what, said.Reason = []string{"asked factory", plain(q.Factory)}, plain(q.Text)
	case engine.OpQuestionStands:
		var s engine.Stance
		json.Unmarshal(e.Evidence, &s)
		what, said.Reason = []string{"question is now", plain(engine.Asked{Stance: engine.Stance{Request: s.Request, State: s.State}}.Stands())}, plain(s.Reason)
	case engine.OpQuestionAnswered:
		var a engine.AnswerOfOther
		json.Unmarshal(e.Evidence, &a)
		what, said.Reason = []string{"heard from factory", plain(a.Factory), "on question", fmt.Sprint(a.Question), "of", plain(a.Asker) + ":", plain(a.Title)}, plain(a.Text)
	case engine.OpQuestionRead, engine.OpQuestionClosed:
		var r engine.ReadOfOther
		json.Unmarshal(e.Evidence, &r)
		what = []string{"ended question", fmt.Sprint(r.Question), "to factory", plain(r.Factory)}
		if r.Answer != 0 {
			what = []string{"read answer", fmt.Sprint(r.Answer), "of factory", plain(r.Factory)}
		}
	case engine.OpFinding:
		var n engine.Finding
		json.Unmarshal(e.Evidence, &n)
		what, said.Reason = []string{"wrote", n.Kind, "at gate", n.Gate, "in session", n.Session, "on revision", n.Revision}, plain(n.Text)
	case engine.OpFindingSettled:
		var v engine.Settling
		json.Unmarshal(e.Evidence, &v)
		what, said.Reason = []string{"answered entry", fmt.Sprint(v.Entry)}, plain(v.Text)
	case engine.OpExceptionBegun:
		var x engine.NewException
		json.Unmarshal(e.Evidence, &x)
		what, said.Reason = []string{"opened exception", x.ID, "for repository", plain(x.Repository), "from", clock(x.At), "until", clock(x.Until)}, plain(x.Reason)
	case engine.OpExceptionRan:
		var x struct {
			ID string
			engine.OwnedRun
		}
		json.Unmarshal(e.Evidence, &x)
		what, said.Reason = []string{"ran", plain(x.Command), "under exception", x.ID, "at", clock(x.At), "on", plain(x.Machine)}, ""
	case engine.OpExceptionEnded:
		var x struct {
			ID   string
			What string
			At   time.Time
		}
		json.Unmarshal(e.Evidence, &x)
		what, said.Reason = []string{"ended exception", x.ID, "at", clock(x.At)}, plain(x.What)
	case engine.OpTroubleRaised, engine.OpTroubleChanged, engine.OpTroubleEnded:
		var t engine.Trouble
		var was struct {
			Was   string
			Added *engine.Raising
		}
		json.Unmarshal(e.Evidence, &t)
		json.Unmarshal(e.Evidence, &was)
		_, act, _ := strings.Cut(e.Did, ".")
		if was.Added != nil && e.Did == engine.OpTroubleChanged {
			act = "joined"
		}
		what = []string{act, t.Kind}
		if was.Was != "" && was.Was != t.Kind {
			what = []string{act, "from", was.Was, "to", t.Kind}
		}
		what = append(what, "for", t.For+":", plain(t.Title))
		if e.Did != engine.OpTroubleEnded {
			said.Reason = strings.TrimSuffix(t.Follows+": "+t.Reason, ": ")
			if r := was.Added; r != nil {
				said.Reason = "raised by " + r.Who() + ": " + plain(strings.TrimSpace(r.Wrong))
				if r.Mends != "" {
					said.Reason += "; " + mendedBy(*r)
				}
			}
			if len(t.Stories()) != 0 {
				said.Reason += "; " + stopsOf(t)
			}
		}
	case engine.OpTroubleResolved, engine.OpTroubleAsked, engine.OpTroubleAnswered:
		var t engine.TroubleAct
		json.Unmarshal(e.Evidence, &t)
		_, act, _ := strings.Cut(e.Did, ".")
		r := t.Replied()
		what, said.Reason = []string{act}, t.Reason
		switch {
		case t.Ends:
			what = append(what, "and ended", t.Kind+":", plain(t.Title))
		case e.Did == engine.OpTroubleResolved && !t.Until.IsZero():
			what = []string{"put off", t.Kind + ":", plain(t.Title), "until", clock(t.Until)}
			if t.Passes {
				what = append(what, "and it went to the operator")
			}
		case e.Did == engine.OpTroubleResolved:
			what = append(what, t.Kind+":", plain(t.Title))
		case e.Did == engine.OpTroubleAsked:
			what = append(what, r.Call.Kind, "about", t.Kind, "for operator:", plain(r.Call.Title))
			said.Reason = r.Call.Reason
			if r.Call.Only != "" {
				said.Reason += "; " + onlyYou + " have: " + r.Call.Only
			}
		default:
			what = append(what, plain(answerOf(r)))
			said.Reason = t.Note
		}
	case "released", "withdrawn":
		what = append(what, fmt.Sprint(said.ID))
		if marked = said.Only != ""; marked {
			what = append(what, kindOf(said.Kind, said.Only, false))
			said.Reason = onlyYou + " have: " + said.Only
		} else if marked = said.Answer != ""; marked {
			what = append(what, kindOf(said.Kind, said.Answer, false)+",", "recommends", said.Answer)
		}
	}
	what = append(what, addedOf(append(said.Attachments, said.Answered.Attachments...))...)
	if said.ForMessage != 0 {
		what = append(what, "for message", fmt.Sprint(said.ForMessage))
	}
	item := e.Item
	if e.Did == "applied" {
		item = ""
		what = append(what, "commit", said.Set.Source+",", said.Brought.String())
	}
	return words{at, item, strings.Join(what, " "), said.Reason, marked, cmp.Or(said.Gate, e.Step), said.To, said.Verdict}
}

func (w words) happened(e entry) string {
	switch e.Did {
	case "started":
		return w.name + " started"
	case "finished":
		return w.name + " " + w.verdict
	case "moved":
		return "now at " + w.to
	case "asked":
		return fmt.Sprintf("asked for action %d", e.Sequence)
	}
	return w.did
}

func (c call) entries(list []entry, o *others) {
	var all []words
	for _, e := range list {
		all = append(all, wordsOf(e, o))
	}
	evens := c.colours && slices.ContainsFunc(all, func(w words) bool { return w.marked })
	var rows [][]string
	for i, e := range list {
		rows = append(rows, c.cells(e, all[i], evens))
	}
	c.table(rows)
}

func (c call) cells(e entry, said words, evens bool) []string {
	did := c.coloured(said.did, said.marked)
	if evens && !said.marked {
		did += magenta + usual
	}
	return []string{fmt.Sprint(e.Sequence), clock(said.at), e.who(), said.item, e.Step, did, said.reason}
}
