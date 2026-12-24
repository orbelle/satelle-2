package host

import (
	"strings"

	"github.com/orbelle/satelle/v2/engine"
)

func (f *Factory) Tell(id, text string, by engine.Actor) (uint64, error) {
	return f.Book.Tell(id, veil(text), by)
}

func (f *Factory) AnswerWish(message uint64, text string, by engine.Actor) error {
	return f.Book.AnswerWish(message, veil(text), by)
}

func (f *Factory) DeclineWish(message uint64, affects, reason string, by engine.Actor) error {
	return f.Book.DeclineWish(message, strings.TrimSpace(veil(affects)), veil(reason), by)
}
