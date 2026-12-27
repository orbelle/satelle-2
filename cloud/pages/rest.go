package pages

import (
	"bytes"
	"context"
	"io"
	"sync"
	"time"
)

const stint = time.Millisecond

type clock struct {
	mu   sync.Mutex
	free time.Time
}

type pace struct {
	ctx   context.Context
	clock *clock
	from  time.Time
	read  int
}

func (p *pace) rest() {
	now := time.Now()
	if p.read <= batch {
		p.from = now
		return
	}
	worked := now.Sub(p.from)
	if worked < stint {
		return
	}
	p.clock.mu.Lock()
	if p.clock.free.Before(p.from) {
		p.clock.free = p.from
	}
	p.clock.free = p.clock.free.Add(2 * worked)
	free := p.clock.free
	p.clock.mu.Unlock()
	select {
	case <-time.After(time.Until(free)):
	case <-p.ctx.Done():
	}
	p.from = time.Now()
}

type rested struct {
	to   io.Writer
	pace *pace
}

func (w rested) Write(p []byte) (int, error) {
	w.pace.rest()
	return w.to.Write(p)
}

func (p *pace) render(template string, data any) ([]byte, error) {
	var b bytes.Buffer
	err := templates.ExecuteTemplate(rested{&b, p}, template, data)
	return b.Bytes(), err
}
