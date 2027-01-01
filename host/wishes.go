package host

import (
	"strings"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) Tell(id, text string, by engine.Actor) (uint64, error) {
	return f.Book.Tell(id, factory.Veil(text), by)
}

func (f *Factory) AnswerWish(message uint64, text string, by engine.Actor) error {
	return f.Book.AnswerWish(message, factory.Veil(text), by)
}

func (f *Factory) DeclineWish(message uint64, affects, reason string, by engine.Actor) error {
	return f.Book.DeclineWish(message, strings.TrimSpace(factory.Veil(affects)), factory.Veil(reason), by)
}
