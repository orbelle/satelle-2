package factory

import (
	"cmp"
	"context"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
)

func (f *Factory) WriteMessage(id, text string, by engine.Actor) (uint64, error) {
	return f.Book.WriteMessage(id, Veil(text), by)
}

func (f *Factory) ReceiveMessage(ctx context.Context, id string, m engine.Message, by engine.Actor) (uint64, error) {
	c, err := f.Config(ctx)
	if err != nil {
		return 0, err
	}
	m.To = cmp.Or(m.To, c.Name)
	return f.Book.ReceiveMessage(id, VeiledMessage(m), by)
}

func VeiledMessage(m engine.Message) engine.Message {
	for _, text := range []*string{&m.From, &m.To, &m.Way, &m.WayID} {
		*text = strings.TrimSpace(Veil(*text))
	}
	m.Text = Veil(m.Text)
	return m
}
