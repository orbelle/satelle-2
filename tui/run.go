package tui

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"golang.org/x/term"
)

type Options struct {
	Once, JSON, Mine bool
	Answer           Answerer
}

type Answerer func(ctx context.Context, req frame.Approval, choice string) (string, error)

const Refresh = 30 * time.Second

type signals struct {
	input   <-chan byte
	changed <-chan struct{}
	ticks   <-chan time.Time
	resized <-chan os.Signal
}

// Run owns the terminal only for an interactive session. The source is
// read-only; a slow hub snapshot must not prevent quitting or restoring it.
func Run(ctx context.Context, read func(mine bool) (frame.Frame, error), changed <-chan struct{}, opts Options) error {
	s := signals{changed: changed}
	size := func() (int, int) { return 80, 0 }
	if !opts.Once && !opts.JSON {
		in, out := int(os.Stdin.Fd()), int(os.Stdout.Fd())
		if !term.IsTerminal(in) || !term.IsTerminal(out) {
			return errors.New("satelle tui needs a terminal; use --once for plain text or --json for a stream")
		}
		state, err := term.MakeRaw(in)
		if err != nil {
			return err
		}
		defer term.Restore(in, state)
		defer fmt.Print("\x1b[?25h\x1b[?1049l")
		fmt.Print("\x1b[?1049h\x1b[?25l")
		size = func() (int, int) {
			w, h, err := term.GetSize(out)
			if err != nil || w < 1 || h < 1 {
				return 80, 24
			}
			return w, h
		}
		resized, stop := resizes()
		defer stop()
		input := make(chan byte)
		go keys(ctx, os.Stdin, input)
		s.input, s.resized = input, resized
	}
	ticker := time.NewTicker(Refresh)
	defer ticker.Stop()
	s.ticks = ticker.C
	colour := !opts.JSON && colourful(term.IsTerminal(int(os.Stdout.Fd())), os.Getenv)
	return loop(ctx, read, opts, colour, s, os.Stdout, size)
}

func colourful(terminal bool, getenv func(string) string) bool {
	return terminal && getenv("NO_COLOR") == "" && getenv("TERM") != "dumb"
}

func loop(ctx context.Context, read func(bool) (frame.Frame, error), opts Options, colour bool, s signals, out io.Writer, size func() (int, int)) error {
	type update struct {
		f   frame.Frame
		err error
	}
	results := make(chan update, 1)
	busy, again := false, false
	refresh := func() {
		if busy {
			again = true
			return
		}
		busy, again = true, false
		go func(mine bool) {
			f, err := read(mine)
			results <- update{f, err}
		}(opts.Mine)
	}
	var f frame.Frame
	var v View
	var last string
	var cols, rows int
	refresh()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.ticks:
			refresh()
			continue
		case <-s.changed:
			refresh()
			continue
		case <-s.resized:
		case k, ok := <-s.input:
			if !ok || k == 'q' || k == 3 || k == 4 {
				return nil
			}
			if k == 'm' {
				opts.Mine = !opts.Mine
				refresh()
				continue
			}
			v.Press(ctx, f, k, opts.Answer)
			if k == 'a' || k == 'd' {
				refresh()
			}
		case u := <-results:
			busy = false
			if u.err != nil {
				return u.err
			}
			mismatch := (u.f.View == "mine") != opts.Mine
			if again || mismatch {
				refresh()
			}
			if mismatch {
				continue
			}
			if opts.JSON {
				// Sampling time alone is not a change. A lease may expire
				// without advancing the ledger, so compare more than head.
				f.At = u.f.At
				if f.Phases != nil && u.f.Phases != nil {
					f.Phases.From, f.Phases.To = u.f.Phases.From, u.f.Phases.To
				}
				f.Hub.AgeMS = u.f.Hub.AgeMS // elapsed sampling time alone is not a ledger change
				if !reflect.DeepEqual(f, u.f) {
					if err := json.NewEncoder(out).Encode(u.f); err != nil {
						return err
					}
				}
				if opts.Once {
					return nil
				}
				f = u.f
				continue
			}
			v.reselect(f, u.f)
			f = u.f
		}
		w, h := size()
		lines, scroll := draw(f, v, w, h, colour)
		v.Scroll = scroll
		if opts.Once {
			_, err := fmt.Fprintln(out, strings.Join(lines, "\n"))
			return err
		}
		if text := strings.Join(lines, "\r\n"); text != last || cols != w || rows != h {
			if _, err := io.WriteString(out, "\x1b[H\x1b[2J"+text); err != nil {
				return err
			}
			last, cols, rows = text, w, h
		}
	}
}

func (v View) ids(f frame.Frame) []string {
	var ids []string
	if v.Flow {
		return nil
	}
	if v.Requests {
		for _, a := range f.Approvals {
			ids = append(ids, a.ID)
		}
	} else {
		rows, _ := activity(f)
		for _, e := range rows {
			ids = append(ids, e.id())
		}
	}
	return ids
}

// Keep detail attached to an ID, never the next story to occupy its row.
func (v *View) reselect(old, next frame.Frame) {
	if v.Flow {
		return
	}
	before, after := v.ids(old), v.ids(next)
	if v.Selected < len(before) {
		if i := slices.Index(after, before[v.Selected]); i >= 0 {
			v.Selected = i
			return
		}
	}
	v.Selected = max(0, min(v.Selected, len(after)-1))
	v.Detail, v.Scroll, v.Option = false, 0, 0
}

func (v *View) Press(ctx context.Context, f frame.Frame, k byte, answer Answerer) {
	if k != 'a' && k != 'd' && k != 'o' {
		v.key(f, k)
		return
	}
	if !v.Requests || len(f.Approvals) == 0 {
		return
	}
	v.Selected = max(0, min(v.Selected, len(f.Approvals)-1))
	req := f.Approvals[v.Selected]
	choices := Choices(req)
	decision := req.Kind == "decision" && len(choices) > 0
	choice := factory.Approved
	switch {
	case k == 'o':
		if decision {
			v.Option = optionIndex(req, v.Option+1)
		}
		return
	case k == 'd':
		choice = factory.Denied
	case decision:
		choice = choices[optionIndex(req, v.Option)].ID
	}
	if answer == nil {
		v.Notice = "answering is refused: this view has no ledger to answer in"
		return
	}
	msg, err := answer(ctx, req, choice)
	if err != nil {
		v.Notice = req.ID + " " + choice + ": " + err.Error()
		return
	}
	v.Notice, v.Option = msg, 0
}

const (
	up   = 0x80
	down = 0x81
)

func (v *View) key(f frame.Frame, k byte) {
	switch k {
	case '\t':
		switch {
		case v.Requests:
			*v = View{Flow: true}
		case v.Flow:
			*v = View{}
		default:
			*v = View{Requests: true}
		}
	case '\r', '\n':
		v.Detail, v.Scroll = !v.Detail && len(v.ids(f)) > 0, 0
	case up, down:
		delta := 1
		if k == up {
			delta = -1
		}
		if v.Detail || v.Flow {
			v.Scroll = max(0, v.Scroll+delta)
		} else {
			v.Selected = max(0, min(v.Selected+delta, len(v.ids(f))-1))
			v.Option = 0
		}
	}
}

func keys(ctx context.Context, in io.Reader, out chan<- byte) {
	defer close(out)
	r := bufio.NewReader(in)
	for {
		k, err := r.ReadByte()
		if err != nil {
			return
		}
		if k == 27 {
			prefix, _ := r.ReadByte()
			if prefix == '[' || prefix == 'O' {
				switch key, _ := r.ReadByte(); key {
				case 'A', 'D':
					k = up
				case 'B', 'C':
					k = down
				default:
					continue
				}
			} else {
				k = prefix
			}
		}
		select {
		case out <- k:
		case <-ctx.Done():
			return
		}
		if k == 'q' || k == 3 || k == 4 {
			return
		}
	}
}
