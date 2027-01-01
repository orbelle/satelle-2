package factory

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/orbelle/satelle/v2/engine"
)

func (f *Factory) Raising(stories []Story, open []string) (*engine.Given, error) {
	if len(stories)+len(open) == 0 {
		return nil, nil
	}
	g := &engine.Given{Open: open}
	for _, s := range stories {
		id, err := f.NewID("sto")
		if err != nil {
			return nil, err
		}
		g.New = append(g.New, engine.NewStory{ID: id, Created: s.Created()})
	}
	return g, nil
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
	return f.Raising(all, open)
}
