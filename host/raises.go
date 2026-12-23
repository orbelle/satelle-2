package host

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	raiseFolder = "raise"
	joinFile    = "join"
)

func (f *Factory) raising(stories []Story, open []string) (*engine.Given, error) {
	if len(stories)+len(open) == 0 {
		return nil, nil
	}
	g := &engine.Given{Open: open}
	for _, s := range stories {
		id, err := f.NewID("sto")
		if err != nil {
			return nil, err
		}
		g.New = append(g.New, engine.NewStory{ID: id, Created: s.created()})
	}
	return g, nil
}

func (f *Factory) writtenStories(scratch string) (*engine.Given, error) {
	files, err := os.ReadDir(filepath.Join(scratch, raiseFolder))
	if err != nil {
		return nil, err
	}
	var stories []Story
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".toml") {
			continue
		}
		var s Story
		if err := decode(filepath.Join(scratch, raiseFolder, file.Name()), &s); err != nil {
			return nil, err
		}
		stories = append(stories, s)
	}
	open, err := os.ReadFile(filepath.Join(scratch, joinFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return f.raising(stories, strings.Fields(string(open)))
}

func (f *Factory) answeredStories(stories, joins json.RawMessage) (*engine.Given, error) {
	var all []Story
	var open []string
	for _, of := range []struct {
		name string
		text json.RawMessage
		into any
	}{{"stories", stories, &all}, {"joins", joins, &open}} {
		if len(of.text) == 0 {
			continue
		}
		d := json.NewDecoder(bytes.NewReader(of.text))
		d.DisallowUnknownFields()
		if err := d.Decode(of.into); err != nil {
			return nil, fmt.Errorf("%s of the answer cannot be read: %w", of.name, err)
		}
	}
	return f.raising(all, open)
}

func OriginOf(it *engine.Item) engine.Origin { return raisedBy(it).With(it.Origin) }

func raisedBy(it *engine.Item) engine.Origin {
	switch {
	case it.Queue != "":
		return engine.Origin{Source: "a queue", Name: it.Queue}
	case it.Run != nil:
		return engine.Origin{Source: "a schedule", Name: it.Run.Schedule}
	case it.Raised.Item != "":
		return engine.Origin{Source: "a step", Name: it.Raised.Item}
	}
	return engine.Origin{Source: cloud.Means(it.Raised.Kind, it.Raised.Host), Name: it.Raised.By}
}

func (f *Factory) StoriesOf(it engine.Item) (all []engine.Linked) {
	f.Book.View(func(_ engine.Applied, state engine.State) { all = state.Linked(it.Stories) })
	return all
}

func linked(views []engine.View, state engine.State) {
	for _, v := range views {
		for i, e := range v.Entries {
			if it := state.Items[e.ID]; it != nil {
				v.Entries[i].Origin, v.Entries[i].From, v.Entries[i].Stories = OriginOf(it), it.From, state.Linked(it.Stories)
			}
		}
	}
}
