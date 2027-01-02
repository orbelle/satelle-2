package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/lead"
	"github.com/orbelle/satelle/v2/host/work"
)

func (c call) who(f *host.Factory, act string) (factory.Caller, error) {
	by, err := c.caller(f, act)
	if err != nil {
		return by, err
	}
	if by.Wish = c.forMessage; c.forMessage != 0 && by.Inside != "" && !by.Orchestrates() {
		return by, fmt.Errorf("%s --for is refused: only a person of the factory or the orchestrator does something for a message", act)
	}
	return by, f.May(c.ctx, by, act)
}

func (c call) caller(f *host.Factory, act string) (factory.Caller, error) {
	if from := c.given.from; from != nil {
		return f.CallerOf(*from)
	}
	return f.Caller(c.ctx, act)
}

func (c call) change(f *host.Factory, act string, items ...string) (factory.Caller, error) {
	by, err := c.who(f, act)
	if err != nil {
		return by, err
	}
	return by, c.here(f, act, by, items...)
}

func (c call) here(f *host.Factory, act string, by factory.Caller, items ...string) error {
	if from := c.given.from; from != nil {
		c.given.changes = true
		if err := f.MayCarry(*from, act, items); err != nil {
			return err
		}
		if err := f.MayChange(c.ctx, act); err != nil {
			return work.NotYet{Why: err}
		}
		return nil
	}
	work, err := f.ForWork()
	if err != nil {
		return err
	}
	c.given.by, c.given.goes = by.Actor, by.Inside == "" && !work
	return f.ActsHere(c.ctx, by, act)
}

func (c call) init(here string) error {
	from, args, err := option(c.args, "--from")
	if err != nil {
		return err
	}
	within, args, err := option(args, "--folder")
	if err != nil {
		return err
	}
	revision, args, err := option(args, "--revision")
	if err != nil {
		return err
	}
	if len(args) != 0 || from == "" && (within != "" || revision != "") {
		return errUsage
	}
	if from != "" {
		return c.initFrom(here, from, within, revision)
	}
	top, wrote, err := factory.Init(c.ctx, here)
	for _, name := range wrote {
		c.say("wrote %s", name)
	}
	if err != nil {
		return err
	}
	c.firstHooks(top)
	return nil
}

func (c call) initFrom(here, from, within, revision string) error {
	s, err := factory.InitFrom(c.ctx, here, from, within, revision)
	if err != nil {
		return err
	}
	c.say("wrote .satelle from %s at %s", s.Source, s.Commit)
	c.say("nothing of it was run. Its scripts will run on this machine once they are applied:")
	c.say("read .satelle/scripts and .satelle/skills first, also for names and addresses of the source")
	c.firstHooks(s.Top)
	if len(s.Missing) != 0 {
		c.say("this is still to be filled in or looked at, and satelle check names it too:")
	}
	for _, line := range s.Missing {
		c.say("  %s", line)
	}
	return nil
}

func (c call) newer(here string) error {
	revision, args, err := option(c.args, "--revision")
	if err != nil {
		return err
	}
	if len(args) > 1 {
		return errUsage
	}
	if len(args) == 1 {
		change, err := factory.NewerIn(c.ctx, here, revision, args[0])
		if err == nil {
			_, err = fmt.Fprint(c.out, change)
		}
		return err
	}
	news, err := factory.Newer(c.ctx, here, revision)
	if err != nil {
		return err
	}
	c.say("%s at %s, compared with %s:", news.Source, news.Commit, news.Since)
	if len(news.Files) == 0 {
		c.say("nothing is newer there that is not here already")
		return nil
	}
	var rows [][]string
	for _, file := range news.Files {
		here := "not changed here"
		if file.ChangedHere {
			here = "changed here too"
		}
		rows = append(rows, []string{file.Change, file.Name, here})
	}
	c.table(rows)
	return nil
}

func (c call) check(dir string) error {
	switch len(c.args) {
	case 0:
	case 1:
		dir = c.args[0]
	default:
		return errUsage
	}
	notes, err := factory.Check(dir)
	for _, note := range append(factory.DeadHooks(dir, c.knows), factory.BriefLacks(dir)...) {
		notes = append(notes, plain(note))
	}
	for _, note := range notes {
		c.say("note: %s", note)
	}
	if err != nil {
		return err
	}
	notes, err = factory.Strands(c.ctx, dir)
	for _, note := range notes {
		c.say("note: %s", note)
	}
	if err != nil {
		return err
	}
	c.say("%s can be applied", dir)
	return nil
}

func exception(args []string) (x factory.Exception, err error) {
	if len(args) == 0 {
		return x, nil
	}
	if x.Story, args, err = option(args, "--story"); err != nil {
		return x, err
	}
	if len(args) < 2 {
		return x, errUsage
	}
	x.Reason = strings.Join(args[1:], " ")
	switch {
	case args[0] == "--first" && x.Story == "":
		x.As = engine.AsFirst
	case args[0] == "--repair":
		x.As = engine.AsRepair
	default:
		return x, errUsage
	}
	return x, nil
}

func (c call) apply(f *host.Factory) error {
	x, err := exception(c.args)
	if err != nil {
		return err
	}
	const act = "apply"
	by, err := c.who(f, act)
	if err != nil {
		return err
	}
	from := c.given.from
	if x.As != "" && (!c.typed || from == nil && !isTerminal(os.Stdout)) {
		return fmt.Errorf("apply --%s is refused: it is for a person at a terminal, and this is none", x.As)
	}
	if from != nil {
		x.Commit = from.Commit
	} else {
		x.Commit = f.Named(c.ctx, "HEAD")
	}
	c.given.commit = x.Commit
	if err := c.here(f, act, by); err != nil {
		return err
	}
	a, err := f.Apply(c.ctx, by, x)
	for _, note := range a.Notes {
		c.say("note: %s", note)
	}
	switch {
	case err != nil:
		return f.UnknownKey(c.ctx, by, act, err)
	case a.Already:
		c.say("%s is already applied", a.Commit)
	default:
		c.say("applied %s", a.Commit)
	}
	return nil
}

func (c call) storyNew(f *host.Factory) error {
	commit, args, err := option(c.args, "--commit")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errUsage
	}
	if commit != "" {
		return c.trial(f, args[0], commit)
	}
	const act = "story new"
	by, err := c.who(f, act)
	if err != nil {
		return err
	}
	var id string
	if item := scriptOf(by); item != "" {
		id, err = c.fromScript(f, item, act, "", args[0])
	} else if c.given.file, err = args[0], c.here(f, act, by); err == nil {
		id, err = c.withFile(func(file string) (string, error) { return f.NewStory(c.ctx, file, by.Actor) })
	}
	var away factory.Away
	if c.forMessage == 0 && errors.As(err, &away) {
		id, err = f.KeepStory(c.ctx, args[0], by.Actor)
		return c.keeps(id, away, f.UnknownKey(c.ctx, by, act, err))
	}
	if err != nil {
		return f.UnknownKey(c.ctx, by, act, err)
	}
	c.raised(f, id)
	return nil
}

func (c call) trial(f *host.Factory, file, commit string) error {
	const act = "trial"
	by, err := c.who(f, act)
	if err != nil {
		return err
	}
	if from := c.given.from; from != nil {
		commit = from.Commit
	} else if commit, err = f.CommitNamed(c.ctx, commit); err != nil {
		return err
	}
	c.given.file, c.given.commit = file, commit
	if err := c.here(f, act, by); err != nil {
		return err
	}
	var notes []string
	id, err := c.withFile(func(file string) (id string, err error) {
		id, notes, err = f.NewTrial(c.ctx, file, commit, by)
		return id, err
	})
	for _, note := range notes {
		fmt.Fprintln(c.err, "note: "+note)
	}
	if err != nil {
		return f.UnknownKey(c.ctx, by, act, err)
	}
	c.raised(f, id)
	return nil
}

func (c call) raised(f *host.Factory, id string) {
	c.say("%s", id)
	if awaits := f.Awaits(id); awaits != "" {
		fmt.Fprintln(c.err, awaits)
	}
}

func scriptOf(by factory.Caller) (item string) {
	if by.IsScript() {
		item = os.Getenv("SATELLE_ITEM")
	}
	return item
}

func (c call) fromScript(f *host.Factory, item, act, about, file string) (id string, err error) {
	id, err = f.FromScript(c.ctx, item, act, about, file)
	var kept lead.Kept
	if errors.As(err, &kept) {
		fmt.Fprintln(c.err, untilPrime(id, kept.Away))
		return id, nil
	}
	return id, err
}

func (c call) storyRevise(f *host.Factory) error {
	const act = "story revise"
	by, err := c.who(f, act)
	if err != nil {
		return err
	}
	if err := f.MayTouch(by, c.args[0]); err != nil {
		return err
	}
	if item := scriptOf(by); item != "" {
		_, err = c.fromScript(f, item, act, c.args[0], c.args[1])
		return f.UnknownKey(c.ctx, by, act, err)
	}
	c.given.file = c.args[1]
	err = c.here(f, act, by, c.args[0])
	var away factory.Away
	if c.forMessage == 0 && errors.As(err, &away) {
		return c.keeps(c.args[0], away, f.UnknownKey(c.ctx, by, act, f.KeepWords(c.ctx, c.args[0], c.args[1], by.Actor)))
	}
	if err != nil {
		return err
	}
	_, err = c.withFile(func(file string) (string, error) { return "", f.ReviseStory(c.ctx, c.args[0], file, by.Actor) })
	return f.UnknownKey(c.ctx, by, act, err)
}

func isID(f *host.Factory, word string) bool {
	if strings.HasPrefix(word, "sto_") || strings.HasPrefix(word, "tsk_") {
		return true
	}
	_, found, _ := f.Book.Item(word)
	return found
}

func (c call) storyTag(f *host.Factory) error {
	add, ids, err := repeated(c.args, "--add")
	if err != nil {
		return err
	}
	remove, ids, err := repeated(ids, "--remove")
	if err != nil {
		return err
	}
	if len(ids) == 0 || len(add)+len(remove) == 0 {
		return errUsage
	}
	reason, last := "", len(c.args)-1
	if len(ids) > 1 && !slices.Contains([]string{"--add", "--remove"}, c.args[last-1]) && !isID(f, c.args[last]) {
		ids, reason = ids[:len(ids)-1], c.args[last]
	}
	by, err := c.change(f, "story tag", ids...)
	if err != nil {
		return err
	}
	changed, err := f.Tag(ids, add, remove, reason, by.Actor)
	if err != nil {
		return err
	}
	if len(changed) == 0 {
		c.say("nothing changed: the tags are already so")
	}
	for _, id := range changed {
		c.say("%s", id)
	}
	return nil
}

func (c call) storyContributor(f *host.Factory) error {
	id, way, name := c.args[0], c.args[1], c.args[2]
	if way != "add" && way != "remove" {
		return errUsage
	}
	by, err := c.change(f, "story contributor", id)
	if err != nil {
		return err
	}
	names, err := f.Contributor(id, name, way == "remove", by.Actor)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		names = []string{"nobody"}
	}
	c.say("%s contributes to %s", strings.Join(names, ", "), id)
	return nil
}

func (c call) request(f *host.Factory) error {
	about := slices.Index(c.args, "--process")
	if about >= 0 {
		c.args = slices.Delete(slices.Clone(c.args), about, about+1)
	}
	process := about >= 0
	s, code, err := c.asked()
	if err != nil {
		return err
	}
	const act = "request"
	by, err := c.who(f, act)
	if err != nil {
		return err
	}
	var id string
	if item := scriptOf(by); item != "" {
		id, err = f.RequestFromScript(c.ctx, item, s, code, process)
	} else if err = c.here(f, act, by); err == nil {
		id, err = f.Request(c.ctx, s, code, process, by.Actor)
	}
	var kept lead.Kept
	var away factory.Away
	switch {
	case errors.As(err, &kept):
		away, err = kept.Away, nil
	case errors.As(err, &away):
		var waits bool
		if id, waits, err = f.KeepRequest(c.ctx, s, code, process, by.Actor); !waits {
			away = factory.Away{}
		}
	}
	if err != nil {
		return f.UnknownKey(c.ctx, by, act, err)
	}
	c.raised(f, id)
	if !away.Since.IsZero() {
		fmt.Fprintln(c.err, untilPrime(id, away))
	}
	j, err := f.Joined()
	switch {
	case err != nil:
		fmt.Fprintf(c.err, "the address of its page is not known: %v\n", factory.Veiled(err))
	case j == nil:
		fmt.Fprintln(c.err, "it has no page: this factory has not joined a server")
	default:
		c.say("%s", j.Page+cloud.StoryAt(id))
	}
	return nil
}

func (c call) handIn(f *host.Factory) error {
	code, rest, err := codeGiven(c.args[1:])
	if err != nil {
		return err
	}
	if code == nil || len(rest) != 0 {
		return errUsage
	}
	by, err := c.change(f, "hand-in", c.args[0])
	if err != nil {
		return err
	}
	if err := f.HandIn(c.ctx, c.args[0], *code, by.Actor); err != nil {
		return err
	}
	c.say("%s", c.args[0])
	return nil
}

func codeGiven(args []string) (*cloud.Code, []string, error) {
	var code cloud.Code
	var err error
	for _, o := range []struct {
		name string
		into *string
	}{{"--repository", &code.Repository}, {"--branch", &code.Branch}, {"--commit", &code.Commit}, {"--fork", &code.Fork}} {
		if *o.into, args, err = option(args, o.name); err != nil {
			return nil, args, err
		}
	}
	switch {
	case code == cloud.Code{}:
		return nil, args, nil
	case code.Repository == "" || code.Branch == "" || code.Commit == "":
		return nil, args, errUsage
	}
	return &code, args, nil
}

func (c call) asked() (s factory.Story, code *cloud.Code, err error) {
	code, args, err := codeGiven(c.args)
	if err != nil {
		return s, nil, err
	}
	for _, o := range []struct {
		name string
		into *string
	}{{"--title", &s.Title}, {"--source", &s.Source}, {"--link", &s.Link}} {
		if *o.into, args, err = option(args, o.name); err != nil {
			return s, nil, err
		}
	}
	s.Text, err = c.wordsGiven(args)
	return s, code, err
}

func (c call) wordsGiven(args []string) (string, error) {
	switch {
	case len(args) > 1 || len(args) == 1 && strings.HasPrefix(args[0], "--") && len(strings.Fields(args[0])) == 1:
		return "", errUsage
	case len(args) == 1:
		return args[0], nil
	case c.typed:
		return "", errUsage
	}
	text, err := io.ReadAll(c.in)
	c.given.text = text
	return string(text), err
}

func (c call) keeps(id string, away factory.Away, err error) error {
	if err == nil {
		c.say("%s", untilPrime(id, away))
	}
	return err
}

func untilPrime(id string, away factory.Away) string {
	return fmt.Sprintf("%s waits for the server, which has not answered since %s; it is carried out when this machine is prime again", id, clock(away.Since))
}

func (c call) seen(f *host.Factory) error {
	event, err := strconv.ParseUint(c.args[0], 10, 64)
	if err != nil {
		return errUsage
	}
	by, err := c.change(f, "seen")
	if err != nil {
		return err
	}
	return f.Saw(event, by.Actor)
}

func (c call) explain(f *host.Factory) error {
	story, args, err := option(c.args, "--story")
	if err != nil {
		return err
	}
	meant := len(args) > 1 && args[1] == "--meant"
	if meant {
		args = slices.Delete(args, 1, 2)
	}
	if meant == (story != "") || len(args) < 2 {
		return errUsage
	}
	event, err := strconv.ParseUint(args[0], 10, 64)
	if err != nil {
		return errUsage
	}
	by, err := c.change(f, "explain", named(story)...)
	if err != nil {
		return err
	}
	return f.Explain(event, story, strings.Join(args[1:], " "), by.Actor)
}

func option(args []string, name string) (value string, rest []string, err error) {
	rest = slices.Clone(args)
	i := slices.Index(rest, name)
	if i < 0 {
		return "", rest, nil
	}
	if i+1 == len(rest) || rest[i+1] == "" {
		return "", nil, errUsage
	}
	value = rest[i+1]
	return value, slices.Delete(rest, i, i+2), nil
}

func repeated(args []string, name string) (values, rest []string, err error) {
	for rest = args; slices.Contains(rest, name); {
		var value string
		if value, rest, err = option(rest, name); err != nil {
			return nil, nil, err
		}
		values = append(values, value)
	}
	return values, rest, nil
}

func (c call) move(f *host.Factory) error {
	id, to := c.args[0], c.args[1]
	rest := c.args[2:]
	at, rest, err := option(rest, "--at")
	if err != nil {
		return err
	}
	adopt := slices.Index(rest, "--adopt")
	if adopt >= 0 {
		rest = slices.Delete(rest, adopt, adopt+1)
	}
	reason := strings.Join(rest, " ")
	act := "move"
	if adopt >= 0 {
		act = "adopt"
	}
	by, err := c.change(f, act, id)
	if err != nil {
		return err
	}
	switch {
	case adopt >= 0:
		err = f.Adopt(id, to, reason, by.Actor)
	case by.IsScript():
		err = f.LetTrialIn(c.ctx, by, id, to, reason)
	default:
		err = f.Move(id, to, at, reason, by.Actor)
	}
	if err != nil {
		return err
	}
	it, _, err := f.Book.Item(id)
	switch {
	case err != nil:
		return err
	case it.Request != nil:
		c.say("%s asks to go to %s, and the gates of that route are judged first", id, it.Request.To)
	default:
		c.say("%s is at %s", id, it.Step)
	}
	return nil
}

func (c call) hold(f *host.Factory) error {
	after, rest, err := option(c.args[1:], "--after")
	if err != nil {
		return err
	}
	at, rest, err := option(rest, "--until")
	if err != nil || after != "" && at != "" {
		return errUsage
	}
	var until time.Time
	if at != "" {
		if until, err = moment(at); err != nil {
			return err
		}
		c.given.args = absolute(c.given.args, at, until)
	}
	by, err := c.change(f, "hold", append(named(after), c.args[0])...)
	if err != nil {
		return err
	}
	if err := f.Hold(c.args[0], after, until, strings.Join(rest, " "), by.Actor); err != nil {
		return err
	}
	c.say("%s", f.Awaits(c.args[0]))
	return nil
}

func moment(text string) (time.Time, error) {
	if at, err := time.Parse(time.RFC3339, text); err == nil {
		return at, nil
	}
	at, err := time.ParseInLocation("2006-01-02T15:04", text, time.Local)
	if err != nil {
		return at, fmt.Errorf("%q is not a time such as 2026-12-24T15:00 or 2026-12-24T15:00:00Z", text)
	}
	return at, nil
}

func (c call) unhold(f *host.Factory) error {
	by, err := c.change(f, "unhold", c.args[0])
	if err != nil {
		return err
	}
	if err := f.Unhold(c.args[0], strings.Join(c.args[1:], " "), by.Actor); err != nil {
		return err
	}
	c.say("%s", f.Awaits(c.args[0]))
	return nil
}

func (c call) order(f *host.Factory) error {
	by, err := c.change(f, "order")
	if err != nil {
		return err
	}
	if err := f.Order(c.args, by.Actor); err != nil {
		return err
	}
	c.say("the order is %s: the next free place goes to the first of them that is ready", strings.Join(c.args, ", "))
	return nil
}

func (c call) answer(f *host.Factory) error {
	if c.args[2] != "yes" && c.args[2] != "no" {
		return errUsage
	}
	by, err := c.change(f, "answer", c.args[0])
	if err != nil {
		return err
	}
	return f.Answer(c.args[0], c.args[1], c.args[2] == "yes", strings.Join(c.args[3:], " "), by.Actor)
}

func (c call) ask(f *host.Factory) error {
	item := c.args[0]
	if _, err := strconv.ParseUint(item, 10, 64); err == nil {
		item = ""
	}
	c.given.file = c.args[1]
	by, err := c.change(f, "ask", named(item)...)
	if err != nil {
		return err
	}
	action, err := c.withFile(func(file string) (string, error) {
		action, err := f.Ask(c.args[0], file, by.Actor)
		return strconv.FormatUint(action, 10), err
	})
	if err != nil {
		return err
	}
	c.say("%s", action)
	return nil
}

func (c call) raise(f *host.Factory) error {
	if len(c.args) == 0 {
		return errUsage
	}
	const act = "raise"
	r := engine.Raising{Kind: c.args[0]}
	story, args, err := option(c.args[1:], "--story")
	if err != nil {
		return err
	}
	if r.Mends, args, err = option(args, "--mends"); err != nil {
		return err
	}
	number, args, err := option(args, "--same")
	if err != nil {
		return err
	}
	same := uint64(0)
	if number != "" {
		if same, err = strconv.ParseUint(number, 10, 64); err != nil || same == 0 {
			return errUsage
		}
	}
	if len(args) != 0 || !c.typed {
		if r.Wrong, err = c.wordsGiven(args); err != nil {
			return err
		}
	}
	by, err := c.who(f, act)
	if err != nil {
		return err
	}
	if by.IsAgentOfAStep() && (!by.Orchestrates() || story == "" || story == by.Item) {
		if story != "" && story != by.Item {
			return fmt.Errorf("raise is refused: this agent works on %s, and raises nothing about %s", by.Item, story)
		}
		action, err := f.RaiseFromAgent(c.ctx, by.Item, cloud.Raise{Kind: r.Kind, Wrong: r.Wrong, Mends: r.Mends, Same: same, Agent: os.Getenv("SATELLE_AGENT"), Session: os.Getenv("SATELLE_SESSION")})
		if err == nil {
			c.say("%s", action)
		}
		return err
	}
	if err := c.here(f, act, by, named(story)...); err != nil {
		return err
	}
	r.Item = story
	action, err := f.Raise(r, same, by.Actor)
	if err == nil {
		c.say("%d", action)
	}
	return err
}

func (c call) findingNew(f *host.Factory) error {
	by, err := c.who(f, "finding new")
	if err != nil {
		return err
	}
	number, err := f.FindingFromAgent(c.ctx, by.Item, cloud.Finding{Kind: c.args[0], Text: c.args[1], Agent: os.Getenv("SATELLE_AGENT"), Session: os.Getenv("SATELLE_SESSION")})
	if err == nil {
		c.say("%s", number)
	}
	return err
}

func (c call) begin(f *host.Factory) error {
	if len(c.args) != 0 {
		by, err := c.change(f, "begin")
		if err != nil {
			return err
		}
		return f.BeginOn(c.args[0], by.Actor)
	}
	by, err := f.Caller(c.ctx, "begin")
	if err != nil {
		return err
	}
	if err := mayRead(f, ""); err != nil {
		return err
	}
	all, err := f.Offers(by.Actor)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, o := range all {
		begun := ""
		if b := o.Begun; b != nil {
			begun = "begun by " + b.By
			if b.Task != "" {
				begun += " of " + b.Task
			}
			begun += " at " + clock(b.Since)
		}
		about := o.Item
		if about == o.What {
			about = ""
		}
		rows = append(rows, []string{o.What, about, "waits since " + clock(o.Since), plain(o.Title), begun, o.Refused})
	}
	c.table(rows)
	return nil
}

func (c call) leave(f *host.Factory) error {
	by, err := c.change(f, "leave")
	if err != nil {
		return err
	}
	return f.Leave(c.args[0], by.Actor)
}

func (c call) reply(f *host.Factory) error {
	action, err := strconv.ParseUint(c.args[0], 10, 64)
	if err != nil {
		return errUsage
	}
	by, err := c.change(f, "reply")
	if err != nil {
		return err
	}
	question, goes := f.Question(action), f.Goes(action, c.args[1])
	if err := f.Reply(action, c.args[1], strings.Join(c.args[2:], " "), by.Actor); err != nil {
		return err
	}
	if question != nil {
		c.say("answered %s: %s", question.Title, engine.Replied{Call: *question, Answer: c.args[1]}.Says())
		return nil
	}
	given := f.Answered(action)
	c.say("answered %s: %s", given.Call.Title, given.Says())
	if given.Call.MoveOf(c.args[1]) != "" {
		c.say("%s", given.Over)
		return nil
	}
	if goes != "" {
		c.say("%s", goes)
	}
	c.say("satelle take-back %d takes it back, until work on the item goes on", given.Event)
	return nil
}

func (c call) takeBack(f *host.Factory) error {
	answer, err := strconv.ParseUint(c.args[0], 10, 64)
	if err != nil {
		return errUsage
	}
	by, err := c.change(f, "take-back")
	if err != nil {
		return err
	}
	item, err := f.TakeBackAnswer(answer, strings.Join(c.args[1:], " "), by.Actor)
	if err != nil {
		return err
	}
	c.say("%s %s", item, f.Awaits(item))
	return nil
}

func (c call) actionPass(f *host.Factory) error {
	return c.rules(f, "action pass", f.ReleaseAction)
}

func (c call) actionWithdraw(f *host.Factory) error {
	return c.rules(f, "action withdraw", f.WithdrawAction)
}

func (c call) actionResolve(f *host.Factory) error {
	action, err := strconv.ParseUint(c.args[0], 10, 64)
	if err != nil {
		return errUsage
	}
	at, reason, err := option(c.args[1:], "--until")
	if err != nil {
		return err
	}
	var until time.Time
	if at != "" {
		if until, err = moment(at); err != nil {
			return err
		}
		c.given.args = absolute(c.given.args, at, until)
	}
	by, err := c.change(f, "action resolve")
	if err != nil {
		return err
	}
	if err := f.ResolveAction(action, strings.Join(reason, " "), until, by.Actor); err != nil || at == "" {
		return err
	}
	if f.Trouble(action).Passed() {
		c.say("action %d was put off three times and is not closed: it is with the operator now", action)
		return nil
	}
	c.say("action %d is closed until %s", action, clock(until))
	return nil
}

func (c call) findingSettle(f *host.Factory) error {
	return c.rules(f, "finding settle", f.SettleFinding)
}

func (c call) rules(f *host.Factory, act string, do func(uint64, string, engine.Actor) error) error {
	action, err := strconv.ParseUint(c.args[0], 10, 64)
	if err != nil {
		return errUsage
	}
	by, err := c.change(f, act)
	if err != nil {
		return err
	}
	return do(action, strings.Join(c.args[1:], " "), by.Actor)
}

func (c call) start(f *host.Factory) error {
	by, err := c.change(f, "start")
	if err != nil {
		return err
	}
	id, err := f.Start(c.args[0], by.Actor)
	if err != nil {
		return err
	}
	c.say("%s", id)
	return nil
}

func settingsIn(args []string) (changes []engine.RunningChange, rest []string) {
	for i, arg := range args {
		key, value, is := strings.Cut(arg, "=")
		if !is || key == "" || strings.ContainsAny(key, " \n") {
			return changes, args[i:]
		}
		changes = append(changes, engine.RunningChange{Key: key, To: value})
	}
	return changes, nil
}

func (c call) setting(f *host.Factory) error {
	machine, args, err := option(c.args, "--machine")
	if err != nil {
		return err
	}
	changes, reason := settingsIn(args)
	if len(changes) == 0 {
		if len(reason) != 0 {
			return errUsage
		}
		if err := mayRead(f, ""); err != nil {
			return err
		}
		all, err := f.Settings(c.ctx, machine)
		if err != nil {
			return err
		}
		c.table(settings(all))
		return nil
	}
	by, err := c.change(f, "setting")
	if err != nil {
		return err
	}
	if err := f.Set(c.ctx, changes, machine, strings.Join(reason, " "), by.Actor); err != nil {
		return err
	}
	c.say("it holds on every machine within a minute, and what runs goes on")
	if slices.ContainsFunc(changes, func(s engine.RunningChange) bool { return s.Key == engine.RunningType && s.To == engine.Dedicated }) {
		c.say("%s: %s", engine.RunningType, engine.NowServer)
	}
	return nil
}

func (c call) scheduleStart(f *host.Factory) error {
	machine, args, err := option(c.args, "--machine")
	if err != nil || len(args) != 1 {
		return errUsage
	}
	by, err := c.change(f, "schedule start")
	if err != nil {
		return err
	}
	ids, err := f.StartSchedule(args[0], machine, by.Actor)
	if err != nil {
		return err
	}
	c.say("%s", strings.Join(ids, "\n"))
	return nil
}

func (c call) scheduleHold(f *host.Factory) error {
	by, err := c.change(f, "schedule hold")
	if err != nil {
		return err
	}
	return f.HoldSchedule(c.args[0], strings.Join(c.args[1:], " "), by.Actor)
}

func (c call) scheduleUnhold(f *host.Factory) error {
	by, err := c.change(f, "schedule unhold")
	if err != nil {
		return err
	}
	return f.UnholdSchedule(c.args[0], by.Actor)
}

func (c call) login(here string) error {
	from, args, err := option(c.args, "--key-from")
	if err != nil {
		return err
	}
	withKey := from != "" || slices.Contains(args, "--key")
	args = slices.DeleteFunc(args, func(a string) bool { return a == "--key" })
	asDevice := slices.Contains(args, "--device")
	args = slices.DeleteFunc(args, func(a string) bool { return a == "--device" })
	if len(args) != 1 || withKey && asDevice {
		return errUsage
	}
	if err := ofMachine(here, "login"); err != nil {
		return err
	}
	var s client.SignIn
	if withKey {
		s, err = c.loginWithKey(args[0], from)
	} else {
		s, err = client.Login(c.ctx, args[0], asDevice, c.say)
	}
	if err != nil {
		return err
	}
	only := ""
	if s.Work {
		only = ", for work only"
	}
	c.say("signed in to %s as %s%s%s", s.Server, s.Principal, with(s.Key), only)
	return nil
}

func (c call) logout(here string) error {
	if len(c.args) > 1 {
		return errUsage
	}
	if err := ofMachine(here, "logout"); err != nil {
		return err
	}
	s, err := client.Logout(c.ctx, strings.Join(c.args, ""))
	if err != nil {
		return err
	}
	c.say("signed out of %s", s.Server)
	return nil
}

func ofMachine(here, act string) error {
	root, err := factory.Find(here)
	if err != nil {
		root = here
	}
	return factory.MachineMayAct(root, act)
}

func (c call) update(here string) error {
	if len(c.args) != 0 {
		return errUsage
	}
	if err := ofMachine(here, "update"); err != nil {
		return err
	}
	return host.Update(c.ctx, Version, c.say)
}

func (c call) joinService(root string) {
	did, err := factory.Install(c.ctx, false, "")
	for _, what := range did {
		c.say("%s", what)
	}
	if err != nil && !errors.As(err, new(factory.Another)) {
		c.say("no service works for this factory: %s\n       satelle serve does the work while it runs", factory.Veiled(err))
		return
	}
	if !c.give(root) {
		return
	}
	service := factory.LookAtService(c.ctx, root, false)
	for _, line := range ofService(service) {
		c.say("%s", line)
	}
	if slices.ContainsFunc(service.Parts, func(p factory.Finding) bool { return p.What == "service runs" && !p.Works }) {
		c.say("satelle serve does the work until the service runs")
	}
}

func (c call) handBack(f *host.Factory) error {
	if _, err := c.who(f, "hand-back"); err != nil {
		return err
	}
	if err := f.HandBack(c.ctx); err != nil {
		return err
	}
	c.say("this machine is prime only when no other can be, until satelle join")
	return nil
}

const moving = 2 * time.Minute

func (c call) lead(f *host.Factory) error {
	by, err := c.change(f, "lead")
	if err != nil {
		return err
	}
	if c.given.from != nil {
		return f.MoveLead(c.ctx, c.args[0], by.Actor)
	}
	return c.leads(f.Lead(c.ctx, c.args[0], moving, by.Actor))
}

func (c call) leads(called string, err error) error {
	if err != nil {
		return err
	}
	c.say("%s is prime", called)
	return nil
}

func (c call) serve(f *host.Factory) error {
	if _, err := c.who(f, "serve"); err != nil {
		return err
	}
	if err := factory.GiveWay(c.ctx); err != nil {
		logged("this serve does not give way to your other programs: " + factory.Veiled(err).Error())
	}
	f.Version = Version
	f.CarriesBy(c.carries)
	return c.goesOn(f.Serve(c.ctx, version(), logged), f)
}

func (c call) goesOn(err error, handed ...*host.Factory) error {
	var next lead.Replaced
	if !errors.As(err, &next) {
		return err
	}
	signal.Reset(ends...)
	if c.ctx.Err() != nil {
		return host.GiveUp(handed)
	}
	return host.GoOn(next, os.Args, c.environment, handed)
}

func logged(s string) { fmt.Fprintln(os.Stderr, time.Now().Format(time.RFC3339), s) }

func (c call) doctor(root string) error {
	findings := factory.Doctor(c.ctx, root, Version, Build == released)
	if c.json {
		if err := c.encode(findings); err != nil {
			return err
		}
	}
	faults := 0
	for _, n := range findings {
		if !n.Works {
			faults++
		}
		what := n.What
		if n.State != "" {
			what += ": " + stateText(n.State, n.Until)
		}
		switch {
		case c.json:
		case n.Note != "":
			c.say("ok     %s: %s", what, n.Note)
		case n.Works:
			c.say("ok     %s", what)
		default:
			c.say("fault  %s: %s\n       fix: %s", what, n.Fault, n.Fix)
		}
	}
	if faults != 0 {
		return errors.New("doctor found faults")
	}
	return nil
}
