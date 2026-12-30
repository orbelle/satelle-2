package pages

import (
	"context"
	"time"
)

const stint = time.Millisecond

type pace struct {
	ctx   context.Context
	from  time.Time
	awake bool
}

func Rests(ctx context.Context) func() { return (&pace{ctx: ctx, from: time.Now()}).rest }

func (p *pace) rest() {
	if p.awake {
		return
	}
	worked := time.Since(p.from)
	if worked < stint {
		return
	}
	select {
	case <-time.After(2 * worked):
	case <-p.ctx.Done():
	}
	p.from = time.Now()
}
