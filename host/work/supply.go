package work

import (
	"context"
	"time"

	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) Supply(ctx context.Context, tell func(string)) {
	if f.Lacks(ctx) == nil {
		return
	}
	source, err := f.Source()
	if err != nil {
		return
	}
	s := &f.Supplied
	s.Mu.Lock()
	if s.Commit != source {
		s.Commit, s.Err, s.Next, s.Pause = source, nil, time.Time{}, 0
	}
	early := time.Now().Before(s.Next)
	s.Mu.Unlock()
	if early {
		return
	}
	err = f.HoldCommit(ctx, source)
	if ctx.Err() != nil {
		return
	}
	s.Mu.Lock()
	if s.Err = err; err == nil {
		s.Next, s.Pause = time.Time{}, 0
	} else {
		s.Pause = factory.Longer(s.Pause)
		s.Next = time.Now().Add(s.Pause)
	}
	s.Mu.Unlock()
	if err != nil {
		tell(err.Error())
	}
	f.Share.Hurry.Store(true)
}

func (f *Factory) Address(ctx context.Context) string { return factory.AddressAt(ctx, f.Root) }
