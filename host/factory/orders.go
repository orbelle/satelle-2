package factory

import (
	"context"

	"github.com/orbelle/satelle/v2/cloud"
)

type NotNow struct{ Why error }

func (n NotNow) Error() string { return n.Why.Error() }

func (f *Factory) AfterSupply(ctx context.Context, read func() error) error {
	err := read()
	if err == nil {
		return nil
	}
	if f.Lacks(ctx) != nil {
		source, _ := f.Source()
		if err := f.HoldCommit(ctx, source); err != nil {
			return NotNow{Why: err}
		}
	}
	return read()
}

func (s Story) Ordered() *cloud.Story {
	story := cloud.Story(s.veiled())
	return &story
}
