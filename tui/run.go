package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/orbelle/satelle/v2/frame"
	"golang.org/x/term"
)

type Options struct {
	Once, JSON, Mine bool
}

// Run owns the terminal only for an interactive session, through a Bubble
// Tea program that restores it on quit. --once and --json never enter it.
func Run(ctx context.Context, read func(mine bool) (frame.Frame, error), opts Options) error {
	if opts.JSON {
		ticker := time.NewTicker(refreshEvery)
		defer ticker.Stop()
		return stream(ctx, read, opts, ticker.C, os.Stdout)
	}
	out := int(os.Stdout.Fd())
	terminal := term.IsTerminal(out)
	lk := look{colour: colourful(terminal, os.Getenv), utf8: utf8Locale(os.Getenv)}
	if opts.Once {
		cols := midWidth
		if w, _, err := term.GetSize(out); terminal && err == nil && w > 0 {
			cols = w
		}
		return once(read, opts, lk, cols, os.Stdout)
	}
	if !terminal || !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("satelle tui needs a terminal; use --once for plain text or --json for a stream")
	}
	m := newModel(read, opts, lk)
	if _, err := tea.NewProgram(m, tea.WithContext(ctx)).Run(); err != nil && !(errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil) {
		return err
	}
	return m.err
}

func colourful(terminal bool, getenv func(string) string) bool {
	return terminal && getenv("NO_COLOR") == "" && getenv("TERM") != "dumb"
}

func once(read func(bool) (frame.Frame, error), opts Options, lk look, cols int, out io.Writer) error {
	f, err := read(opts.Mine)
	if err != nil {
		return err
	}
	text, _ := dashboard(f, View{}, cols, 0, lk)
	_, err = fmt.Fprintln(out, text)
	return err
}

func stream(ctx context.Context, read func(bool) (frame.Frame, error), opts Options, ticks <-chan time.Time, out io.Writer) error {
	results := make(chan frameMsg, 1)
	get := func() {
		go func() {
			f, err := read(opts.Mine)
			results <- frameMsg{f, err}
		}()
	}
	var last frame.Frame
	get()
	for {
		select {
		case <-ctx.Done():
			return nil
		case u := <-results:
			if u.err != nil {
				return u.err
			}
			last.At, last.Hub.AgeMS = u.f.At, u.f.Hub.AgeMS
			if !reflect.DeepEqual(last, u.f) {
				if err := json.NewEncoder(out).Encode(u.f); err != nil {
					return err
				}
			}
			if opts.Once {
				return nil
			}
			last = u.f
			select {
			case <-ctx.Done():
				return nil
			case <-ticks:
			}
			get()
		}
	}
}

func (v View) ids(f frame.Frame) []string {
	var ids []string
	if v.Approvals {
		for _, a := range f.Approvals {
			ids = append(ids, a.ID)
		}
		return ids
	}
	work, held, _ := boardEntries(f)
	for _, e := range slices.Concat(work, held) {
		ids = append(ids, e.id())
	}
	return ids
}

// Keep detail attached to an ID, never the next story to occupy its row.
func (v *View) reselect(old, next frame.Frame) {
	before, after := v.ids(old), v.ids(next)
	if v.Selected < len(before) {
		if i := slices.Index(after, before[v.Selected]); i >= 0 {
			v.Selected = i
			return
		}
	}
	v.Selected = max(0, min(v.Selected, len(after)-1))
	v.Detail, v.Scroll = false, 0
}

const (
	up   = 0x80
	down = 0x81
)

func (v *View) key(f frame.Frame, k byte) {
	switch k {
	case '\t':
		*v = View{Approvals: !v.Approvals}
	case '\r', '\n':
		v.Detail, v.Scroll = !v.Detail && len(v.ids(f)) > 0, 0
	case up, down:
		delta := 1
		if k == up {
			delta = -1
		}
		if v.Detail {
			v.Scroll = max(0, v.Scroll+delta)
		} else {
			v.Selected = max(0, min(v.Selected+delta, len(v.ids(f))-1))
		}
	}
}
