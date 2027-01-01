package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/orbelle/satelle/v2/cloud"
)

const (
	leftOut    = "(left out)"
	httpFault  = "the HTTP server reported a fault, and its text is only in the log of the provider"
	often      = 15 * time.Second
	soon       = time.Second
	lastMoment = time.Second
)

type diary struct {
	full *log.Logger

	mu   sync.Mutex
	last int64
	kept []cloud.Line
}

func newDiary(name string, to io.Writer) *diary {
	return &diary{full: log.New(to, name+": ", log.LstdFlags|log.Lmsgprefix)}
}

func (d *diary) Printf(format string, args ...any) {
	d.full.Printf(format, args...)
	safe := make([]any, len(args))
	for i, arg := range args {
		safe[i] = shown(arg)
	}
	d.keep(fmt.Sprintf(format, safe...))
}

func (d *diary) Write(text []byte) (int, error) {
	d.full.Print(string(text))
	d.keep(httpFault)
	return len(text), nil
}

func (d *diary) keep(text string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.last++
	d.kept = append(d.kept, cloud.Line{At: time.Now(), N: d.last, Text: text})
	d.kept = d.kept[max(0, len(d.kept)-cloud.LinesKept):]
}

func (d *diary) waiting() []cloud.Line {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.kept)
}

func (d *diary) told(lines []cloud.Line) {
	if len(lines) == 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.kept = slices.DeleteFunc(d.kept, func(l cloud.Line) bool { return l.N <= lines[len(lines)-1].N })
}

func shown(arg any) any {
	switch arg := arg.(type) {
	case bool, int, int64, uint64, float64, time.Duration:
		return arg
	case error:
		return reduced(arg)
	}
	return leftOut
}

func reduced(err error) string {
	var own interface{ Shown() string }
	var refused *pgconn.PgError
	var system syscall.Errno
	switch {
	case errors.As(err, &own):
		return own.Shown()
	case errors.As(err, &refused):
		return "SQLSTATE " + refused.Code
	case errors.Is(err, context.DeadlineExceeded):
		return "it took too long"
	case errors.Is(err, context.Canceled):
		return "it was cancelled"
	case errors.As(err, &system):
		return system.Error()
	}
	return fmt.Sprintf("%T", innermost(err))
}

func innermost(err error) error {
	for {
		var next error
		switch of := err.(type) {
		case interface{ Unwrap() error }:
			next = of.Unwrap()
		case interface{ Unwrap() []error }:
			if all := of.Unwrap(); len(all) != 0 {
				next = all[0]
			}
		}
		if next == nil {
			return err
		}
		err = next
	}
}

type teller struct {
	Program
	*diary
	report *Report
	work   Work
	id     string

	started time.Time
	took    *float64
}

func (t *teller) run(ctx context.Context) {
	look := time.NewTicker(soon)
	defer look.Stop()
	var due time.Time
	failed := false
	for {
		if !time.Now().Before(due) || !failed && len(t.waiting()) != 0 {
			err := t.tell(ctx, patience)
			if ctx.Err() != nil {
				return
			}
			if err != nil && !failed {
				t.Printf("what this copy says of itself was not stored, and is told again: %v", err)
			}
			failed, due = err != nil, time.Now().Add(often)
		}
		select {
		case <-ctx.Done():
			return
		case <-look.C:
		}
	}
}

func (t *teller) tell(ctx context.Context, each time.Duration) error {
	return t.report.Task(ctx, KindService, "tell", func(ctx context.Context) error {
		asking, asked := context.WithTimeout(ctx, each)
		began := time.Now()
		health, err := t.stands(asking, t.work.Known)
		if err == nil {
			took := cloud.Milliseconds(time.Since(began))
			t.took = &took
		}
		asked()
		telling, cancel := context.WithTimeout(ctx, each)
		defer cancel()
		lines := t.waiting()
		if err := t.work.Tell(telling, cloud.Copy{Health: health, Vitals: cloud.Vitals{Started: t.started, DatabaseMS: t.took, Errors: t.report.Faults()}, ID: t.id, Figures: t.report.figures(), Lines: lines}); err != nil {
			return err
		}
		t.told(lines)
		return nil
	})
}
