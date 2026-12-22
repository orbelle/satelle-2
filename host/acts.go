package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type Story struct {
	Title      string
	Text       string
	Category   string
	Tags       []string
	Repository string
}

func (f *Factory) readStory(ctx context.Context, file string) (engine.Created, error) {
	c, err := f.Config(ctx)
	if err != nil {
		return engine.Created{}, err
	}
	var s Story
	if err := decode(file, &s); err != nil {
		return engine.Created{}, err
	}
	if s.Title == "" {
		return engine.Created{}, fmt.Errorf("%s: title is missing", filepath.Base(file))
	}
	if _, ok := c.Repositories[s.Repository]; s.Repository != "" && !ok {
		return engine.Created{}, fmt.Errorf("%s: repository %q is not in %s", filepath.Base(file), s.Repository, configFile)
	}
	for i, tag := range s.Tags {
		s.Tags[i] = veil(tag)
	}
	return engine.Created{Title: veil(s.Title), Text: veil(s.Text), Category: veil(s.Category), Tags: s.Tags, Repository: s.Repository}, nil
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
	verdict := engine.Failed
	if yes {
		verdict = engine.Passed
	}
	for _, open := range it.Open {
		if open.Gate == gate || open.Gate == "" && it.Step == gate {
			return f.Book.Finish(open.Answer(verdict, veil(reason)), by)
		}
	}
	return fmt.Errorf("%s asks nobody about %s now", id, gate)
}

func (f *Factory) Move(id, to, at, reason string, by engine.Actor) error {
	return f.Book.Move(id, to, at, veil(reason), by)
}

func (f *Factory) Adopt(id, step, reason string, by engine.Actor) error {
	return f.Book.Adopt(id, step, veil(reason), by)
}

func (f *Factory) Start(queue string, by engine.Actor) (string, error) {
	due, err := f.Book.Due()
	if err != nil {
		return "", err
	}
	why := "holds nothing that waits"
	for _, a := range due {
		if a.Queue != queue || a.Item != "" {
			continue
		}
		if a.Kind != engine.KindOffer {
			why = "is not waiting to be started: " + a.Reason
			continue
		}
		if a.Item, err = f.NewID("tsk"); err != nil {
			return "", err
		}
		return a.Item, f.Book.Do(a, by, "")
	}
	return "", fmt.Errorf("queue %s %s", queue, why)
}

func Init(ctx context.Context, root string) ([]string, error) {
	t := tree{dir: root}
	top, err := t.line(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, errors.New("init needs a git repository: run git init first")
	}
	branch, err := t.line(ctx, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return nil, errors.New("init needs a branch checked out")
	}
	person, err := Username()
	if err != nil {
		return nil, err
	}
	name := filepath.Base(top)
	config := fmt.Sprintf("name = %q\n\n[machine]\nitems = 1\n\n[repositories.%q]\npath = \".\"\nbranch = %q\n\n[people]\n%q = []\n", name, name, branch, person)
	files := []struct{ name, text string }{{configFile, config}, {".gitignore", "/runtime/\n"}}
	var wrote []string
	for _, file := range files {
		if exists(filepath.Join(top, folder, file.name)) {
			return nil, fmt.Errorf("%s is already here", filepath.Join(folder, file.name))
		}
	}
	if err := os.MkdirAll(filepath.Join(top, folder), 0o755); err != nil {
		return nil, err
	}
	for _, file := range files {
		if err := os.WriteFile(filepath.Join(top, folder, file.name), []byte(file.text), 0o644); err != nil {
			return wrote, err
		}
		wrote = append(wrote, filepath.Join(folder, file.name))
	}
	return wrote, nil
}

func MayAct(c Caller, act string) error {
	switch {
	case c.Inside == ofAgent:
		return fmt.Errorf("%s is refused: this is an agent's session, which reports only through its own verdict", act)
	case c.Inside == ofGate:
		return fmt.Errorf("%s is refused: this is the script of a gate, which only judges", act)
	case c.Inside == ofScript && act != "apply" && act != "story new" && act != "story revise":
		return fmt.Errorf("%s is refused: this is a script that Satelle runs, and only a person does it", act)
	case c.Kind == ledger.KindAgent && act == "answer":
		return fmt.Errorf("%s is refused: this is a session of %s, and the workflow asks a person", act, c.Name)
	}
	return nil
}
