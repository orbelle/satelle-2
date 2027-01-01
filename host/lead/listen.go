package lead

import (
	"context"

	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) Listen(ctx context.Context) {
	f.Hearing.Keeps(ctx, func(ctx context.Context, to factory.Speaker, opened func()) {
		to.At.Listen(ctx, to.Name, opened, func() {
			f.Share.Hurry.Store(true)
			f.Hearing.Wakes()
		})
	})
}
