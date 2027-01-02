package web

import (
	"cmp"
	"context"
	"time"

	"github.com/orbelle/satelle/v2/cloud/service"
)

const (
	fillEach   = time.Minute
	unnameEach = time.Hour
	stint      = time.Millisecond
)

func (w *web) fills(ctx context.Context) error {
	ctx = w.Report.Under(ctx, service.KindService, "fill")
	all, err := w.store.Unfilled(ctx)
	for _, u := range all {
		err = cmp.Or(err, w.store.Fill(ctx, u, rests(ctx, w.Still)))
	}
	if err != nil && ctx.Err() == nil {
		service.Fail(ctx, err)
	}
	return err
}

func (w *web) unnames(ctx context.Context) error {
	ctx = w.Report.Under(ctx, service.KindService, "fill")
	err := w.store.Unname(ctx)
	if err != nil && ctx.Err() == nil {
		service.Fail(ctx, err)
	}
	return err
}

func (w *web) forgets(ctx context.Context) error {
	ctx = w.Report.Under(ctx, service.KindService, "fill")
	err := w.store.ForgetSessions(ctx)
	if err != nil && ctx.Err() == nil {
		service.Fail(ctx, err)
	}
	return err
}

func rests(ctx context.Context, awake bool) func() {
	from := time.Now()
	return func() {
		worked := time.Since(from)
		if awake || worked < stint {
			return
		}
		select {
		case <-time.After(2 * worked):
		case <-ctx.Done():
		}
		from = time.Now()
	}
}
