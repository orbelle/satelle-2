package factory

import (
	"context"
	"regexp"

	"github.com/orbelle/satelle/v2/engine"
)

var FullID = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

func (f *Factory) mayTry(item string) (may bool) {
	f.Book.View(func(applied engine.Applied, state engine.State) { may = engine.MayTry(applied, state, item) == nil })
	return may
}

func (f *Factory) KeepCommit(ctx context.Context, commit string) error {
	_, err := f.Tree().Git(ctx, "update-ref", "refs/satelle/applied/"+commit, commit)
	return err
}

func (f *Factory) TrialOf(item string) string {
	born, _, _ := f.Book.Born(item)
	return born.Trial
}
