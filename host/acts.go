package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type Story struct {
	Title      string   `toml:"title"`
	Text       string   `toml:"text"`
	Category   string   `toml:"category"`
	Tags       []string `toml:"tags"`
	Repository string   `toml:"repository"`
	Source     string   `toml:"source"`
	SourceName string   `toml:"source_name" json:"source_name"`
	Link       string   `toml:"link"`
}

func (f *Factory) wording(ctx context.Context, file string) (c Config, s Story, err error) {
	if c, err = f.Config(ctx); err == nil {
		err = decode(file, &s)
	}
	return c, s, err
}

func (f *Factory) readStory(ctx context.Context, file string) (engine.Created, error) {
	c, s, err := f.wording(ctx, file)
	if err != nil {
		return engine.Created{}, err
	}
	story, err := s.judged(c)
	if err != nil {
		return engine.Created{}, fmt.Errorf("%s: %w", filepath.Base(file), err)
	}
	return story, nil
}

func (s Story) judged(c Config) (engine.Created, error) {
	created := s.created()
	return created, created.Fault(func(name string) bool { _, ok := c.Repositories[name]; return ok })
}

func (s Story) created() engine.Created {
	v := s.veiled()
	return engine.Created{Title: v.Title, Text: v.Text, Category: v.Category, Tags: v.Tags, Repository: v.Repository,
		Origin: engine.Origin{Source: v.Source, Name: v.SourceName, Link: v.Link}}
}

func (s Story) veiled() Story {
	return Story{Title: veil(s.Title), Text: veil(s.Text), Category: veil(s.Category), Tags: veiledTags(s.Tags), Repository: s.Repository,
		Source: veil(s.Source), SourceName: veil(s.SourceName), Link: veil(s.Link)}
}

func (s Story) request(code *cloud.Code, process bool) (engine.Created, error) {
	if !cloud.Story(s).Asks() {
		return engine.Created{}, engine.Refusal("a request needs a text in UTF-8 that is not blank and holds no zero byte")
	}
	v := s.veiled()
	return engine.Created{Title: cloud.Story(v).Named(), Text: v.Text, Code: (*engine.Code)(code), Process: process,
		Origin: engine.Origin{Source: strings.TrimSpace(v.Source), Name: strings.TrimSpace(v.SourceName), Link: strings.TrimSpace(v.Link)}}, nil
}

func veiledTags(tags []string) (veiled []string) {
	for _, tag := range tags {
		veiled = append(veiled, veil(tag))
	}
	return veiled
}

func (f *Factory) NewStory(ctx context.Context, file string, by engine.Actor) (string, error) {
	story, err := f.readStory(ctx, file)
	if err != nil {
		return "", err
	}
	id, err := f.NewID("sto")
	if err != nil {
		return "", err
	}
	return id, f.Book.Create(id, story, by)
}

func (f *Factory) Request(ctx context.Context, s Story, code *cloud.Code, process bool, by engine.Actor) (string, error) {
	if _, err := f.Config(ctx); err != nil {
		return "", err
	}
	id, _, err := f.request(s, code, process, by, f.Book.Request)
	return id, err
}

func (f *Factory) request(s Story, code *cloud.Code, process bool, by engine.Actor, raise func(string, engine.Created, engine.Actor) (string, uint64, error)) (id string, sequence uint64, err error) {
	story, err := s.request(code, process)
	if err != nil {
		return "", 0, err
	}
	fresh, err := f.NewID("sto")
	if err != nil {
		return "", 0, err
	}
	return raise(fresh, story, by)
}

func (f *Factory) HandIn(ctx context.Context, id string, code cloud.Code, by engine.Actor) error {
	if _, err := f.Config(ctx); err != nil {
		return err
	}
	return f.Book.HandIn(id, engine.Code(code), by)
}

func (f *Factory) Take(requests []string, title, text, reason string, by engine.Actor) (string, error) {
	id, err := f.NewID("sto")
	if err != nil {
		return "", err
	}
	return id, f.Book.Take(requests, id, engine.Created{Title: strings.TrimSpace(veil(title)), Text: veil(text), Reason: strings.TrimSpace(veil(reason))}, by)
}

func (f *Factory) Decline(id, reason string, by engine.Actor) error {
	return f.Book.Decline(id, strings.TrimSpace(veil(reason)), by)
}

func (f *Factory) AboutProcess() ([]engine.Item, error) {
	reads, err := f.Reader()
	if err != nil {
		return nil, err
	}
	by, err := f.caller()
	if err != nil {
		return nil, err
	}
	all := f.MayDo(by, engine.RightManage) == nil
	open := []engine.Item{}
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for _, it := range engine.AboutProcess(state) {
			open = append(open, *it)
		}
	})
	return slices.DeleteFunc(open, func(it engine.Item) bool { return !all && reads(it.ID) != nil }), nil
}

func (f *Factory) Became(id string) (became string) {
	f.Book.View(func(_ engine.Applied, state engine.State) {
		if it := state.Items[id]; it != nil {
			became = engine.Became(state, it)
		}
	})
	return became
}

func (f *Factory) ReviseStory(ctx context.Context, id, file string, by engine.Actor) error {
	story, err := f.readStory(ctx, file)
	if err != nil {
		return err
	}
	return f.Book.Reword(id, story, by)
}

func (f *Factory) Answer(id, gate string, yes bool, reason string, by engine.Actor) error {
	it, err := f.item(id)
	if err != nil {
		return err
	}
	for _, open := range it.Open {
		if open.Gate == gate || open.Gate == "" && it.Step == gate {
			return f.Book.Finish(open.Answer(verdict(yes), veil(reason)), by)
		}
	}
	return cmp.Or(it.AnsweredFirst(gate, 0), fmt.Errorf("%s asks nobody about %s now", id, gate))
}

func (f *Factory) Ask(id, file string, by engine.Actor) (uint64, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return 0, err
	}
	call, err := engine.ReadCall([]byte(veil(string(data))))
	if err != nil {
		return 0, fmt.Errorf("%s: %w", filepath.Base(file), err)
	}
	if action, err := strconv.ParseUint(id, 10, 64); err == nil {
		return action, f.Book.AskAbout(action, *call, by)
	}
	return f.Book.Ask(id, *call, by)
}

func (f *Factory) Raise(r engine.Raising, same uint64, by engine.Actor) (uint64, error) {
	r.Kind, r.Wrong, r.Mends = veil(r.Kind), veil(r.Wrong), veil(r.Mends)
	return f.Book.Raise(r, same, by)
}

func (f *Factory) Reply(action uint64, answer, note string, by engine.Actor) error {
	return f.Book.Reply(action, answer, veil(note), by)
}

func (f *Factory) Question(action uint64) (asked *engine.Call) {
	f.Book.View(func(applied engine.Applied, state engine.State) {
		for id, it := range state.Items {
			for _, open := range it.Open {
				if open.Call != nil && open.Call.ID == action {
					asked = &open.Call.Call
				}
			}
			if open := engine.Question(applied, state, id); open != nil && open.ID == action {
				asked = &open.Call
			}
		}
		for _, t := range state.Troubles {
			if t.Asked() && t.ID == action {
				asked = &t.Call.Call
			}
		}
	})
	return asked
}

func (f *Factory) Goes(action uint64, answer string) (says string) {
	f.Book.View(func(applied engine.Applied, state engine.State) {
		for id, it := range state.Items {
			if it.Call != nil && it.Call.ID == action {
				says, _ = engine.Goes(applied, state, id, answer, engine.Actor{})
			}
		}
	})
	return says
}

func (f *Factory) TakeBackAnswer(answer uint64, reason string, by engine.Actor) (item string, err error) {
	return f.Book.TakeBack(answer, veil(reason), by)
}

func (f *Factory) Answered(action uint64) (last engine.GivenAnswer) {
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for _, it := range state.Items {
			for _, g := range it.Given {
				if g.ID == action && g.Event > last.Event {
					last = g
				}
			}
		}
	})
	return last
}

func (f *Factory) holds(id string, answer uint64) (held bool) {
	f.Book.View(func(_ engine.Applied, state engine.State) {
		it := state.Items[id]
		held = it != nil && slices.ContainsFunc(it.Given, func(g engine.GivenAnswer) bool { return g.Event == answer })
	})
	return held
}

func (f *Factory) ReleaseAction(action uint64, reason string, by engine.Actor) error {
	return f.Book.Release(action, veil(reason), by)
}

func (f *Factory) WithdrawAction(action uint64, reason string, by engine.Actor) error {
	return f.Book.Withdraw(action, veil(reason), by)
}

func (f *Factory) ResolveAction(action uint64, reason string, until time.Time, by engine.Actor) error {
	return f.Book.Resolve(action, veil(reason), until, by)
}

func (f *Factory) Trouble(action uint64) (found engine.Trouble) {
	f.Book.View(func(_ engine.Applied, state engine.State) {
		if i := slices.IndexFunc(state.Troubles, func(t engine.Trouble) bool { return t.ID == action }); i >= 0 {
			found = state.Troubles[i]
		}
	})
	return found
}

func (f *Factory) SettleFinding(number uint64, text string, by engine.Actor) error {
	return f.Book.Settle(number, veil(text), by)
}

func verdict(yes bool) engine.Verdict {
	if yes {
		return engine.Passed
	}
	return engine.Failed
}

func (f *Factory) Move(id, to, at, reason string, by engine.Actor) error {
	return f.Book.Move(id, to, at, veil(reason), by)
}

func (f *Factory) Adopt(id, step, reason string, by engine.Actor) error {
	return f.Book.Adopt(id, step, veil(reason), by)
}

func (f *Factory) Hold(id, after string, until time.Time, reason string, by engine.Actor) error {
	return f.Book.Pause(id, after, until, veil(reason), by)
}

func (f *Factory) Unhold(id, reason string, by engine.Actor) error {
	return f.Book.Unpause(id, veil(reason), by)
}

func (f *Factory) Explain(event uint64, story, reason string, by engine.Actor) error {
	return f.Book.Explain(event, story, veil(reason), by)
}

func (f *Factory) Order(ids []string, by engine.Actor) error { return f.Book.Order(ids, by) }

func (f *Factory) Tag(ids, add, remove []string, reason string, by engine.Actor) ([]string, error) {
	return f.Book.Tag(ids, veiledTags(add), remove, veil(reason), by)
}

func (f *Factory) Contributor(id, name string, out bool, by engine.Actor) ([]string, error) {
	if err := f.Book.Contributor(id, name, out, by); err != nil {
		return nil, err
	}
	it, err := f.item(id)
	return it.Contributors(), err
}

func (f *Factory) Start(queue string, by engine.Actor) (string, error) {
	due, err := f.Book.Due()
	if err != nil {
		return "", err
	}
	for _, a := range due {
		if a.Queue != queue || a.Item != "" {
			continue
		}
		if a.Item, err = f.NewID("tsk"); err != nil {
			return "", err
		}
		return a.Item, f.Book.Start(a, by)
	}
	return "", engine.Refusal(fmt.Sprintf("queue %s holds nothing that waits", queue))
}

type start struct {
	top    string
	branch string
	person string
}

func starting(ctx context.Context, root string) (s start, err error) {
	t := tree{dir: root}
	if s.top, err = t.line(ctx, "rev-parse", "--show-toplevel"); err != nil {
		return s, errors.New("init needs a git repository: run git init first")
	}
	if s.branch, err = t.line(ctx, "symbolic-ref", "--short", "HEAD"); err != nil {
		return s, errors.New("init needs a branch checked out")
	}
	s.person, err = Username()
	return s, err
}

func (s start) config(machine string) string {
	name := filepath.Base(s.top)
	if machine != "" {
		machine = "\n" + machine
	}
	return fmt.Sprintf("name = %q\n%s\n[repositories.%q]\npath = \".\"\nbranch = %q\n\n[people]\n%q = []\n", name, machine, name, s.branch, s.person)
}

func Init(ctx context.Context, root string) (top string, wrote []string, err error) {
	s, err := starting(ctx, root)
	if err != nil {
		return "", nil, err
	}
	files := []struct{ name, text string }{{configFile, s.config("")}, {".gitignore", ignored + "\n"}}
	for _, file := range files {
		if exists(filepath.Join(s.top, folder, file.name)) {
			return "", nil, fmt.Errorf("%s is already here", filepath.Join(folder, file.name))
		}
	}
	if err := os.MkdirAll(filepath.Join(s.top, folder), 0o755); err != nil {
		return "", nil, err
	}
	for _, file := range files {
		if err := os.WriteFile(filepath.Join(s.top, folder, file.name), []byte(file.text), 0o644); err != nil {
			return s.top, wrote, err
		}
		wrote = append(wrote, filepath.Join(folder, file.name))
	}
	return s.top, wrote, nil
}

var carrying = []string{"message receive", "message take", "message sent", "message delivered", "message failed"}

var ofItsMachine = []string{"serve", "join", "hand-back", "lead"}

func MayAct(c Caller, act string) error {
	switch {
	case c.Inside == ofAgent && act == "raise":
		return nil
	case act == "finding new" && c.Inside == ofAgent:
		return nil
	case act == "finding new":
		return fmt.Errorf("%s is refused: only the agent of a gate writes what it found", act)
	case act == "message ask" && c.Inside == ofAgent:
		return fmt.Errorf("%s is refused: this is the agent of a step, and only a person of the factory or a session of the orchestrator asks another factory", act)
	case c.Orchestrates() && act == "request":
		return fmt.Errorf("%s is refused: this is the agent of a step that acts as the orchestrator, and nobody who may ask speaks to it", act)
	case c.Inside == ofAgent && (!c.Orchestrates() || slices.Contains(ofItsMachine, act)):
		return fmt.Errorf("%s is refused: this is an agent's session, which reports only through its own verdict", act)
	case c.Inside == ofGate:
		return fmt.Errorf("%s is refused: this is the script of a gate, which only judges", act)
	case c.OfTrial && act == "apply":
		return fmt.Errorf("%s is refused: this is a script of a trial, and a trial puts nothing in force", act)
	case c.Inside == ofScript && c.Trials && (act == "trial" || act == "move"):
		return nil
	case c.Inside == ofScript && act != "apply" && act != "story new" && act != "request" && act != "story revise" && (c.OfTrial || !slices.Contains(carrying, act)):
		return fmt.Errorf("%s is refused: this is a script that Satelle runs, and only a person does it", act)
	case c.Kind == ledger.KindAgent && act == ExceptionBegin:
		return fmt.Errorf("%s is refused: this is a session of %s, and only a person opens an exception", act, c.Name)
	case c.Kind == ledger.KindAgent && act == "seen":
		return fmt.Errorf("%s is refused: this is a session of %s, and only a person says that they saw it", act, c.Name)
	case c.Kind == ledger.KindAgent && act == "explain":
		return fmt.Errorf("%s is refused: this is a session of %s, and only a person says what such a commit was", act, c.Name)
	case c.Kind == ledger.KindAgent && act == "install automode":
		return fmt.Errorf("%s is refused: this is a session of %s, and only a person says yes to it", act, c.Name)
	}
	return nil
}
