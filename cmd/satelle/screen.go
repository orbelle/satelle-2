package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/host"
)

const (
	refresh  = 2 * time.Second
	ctrlC    = 3
	narrow   = 8
	headRows = 2
	below    = 76
	enter    = "\x1b[?1049h\x1b[?25l\x1b[?7l"
	leave    = "\x1b[?7h\x1b[?25h\x1b[?1049l"
)

type seen struct {
	status host.Status
	err    error
}

type found struct {
	version string
	fault   error
}

func (c call) screen(root string) error {
	own, err := host.OwnProgram()
	if err != nil {
		return err
	}
	restore, err := raw(os.Stdin)
	if err != nil {
		return err
	}
	defer restore()
	defer fmt.Fprint(c.out, leave)
	if _, err := fmt.Fprint(c.out, enter); err != nil {
		return err
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		keys := make([]byte, 64)
		for {
			n, err := os.Stdin.Read(keys)
			if err != nil || slices.ContainsFunc(keys[:n], func(k byte) bool { return k == 'q' || k == ctrlC }) {
				return
			}
		}
	}()
	for {
		goes, err := c.show(root, own, ended)
		if err != nil || !goes {
			return err
		}
		select {
		case <-ended:
			return nil
		case <-c.ctx.Done():
			return nil
		default:
		}
		if _, err := fmt.Fprint(c.out, leave); err != nil {
			return err
		}
		restore()
		own.GoOn(os.Args, c.environment)
		if _, err := raw(os.Stdin); err != nil {
			return err
		}
		if _, err := fmt.Fprint(c.out, enter); err != nil {
			return err
		}
	}
}

func (c call) show(root string, own *host.Own, ended <-chan struct{}) (goes bool, err error) {
	exports, err := os.MkdirTemp("", "satelle-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(exports)
	ctx, stop := context.WithCancel(c.ctx)
	var readers sync.WaitGroup
	defer readers.Wait()
	defer stop()
	news := make(chan seen)
	readers.Go(func() {
		watch(ctx, news, func() (now seen) {
			now.status, now.err = look(ctx, root, exports)
			return now
		})
	})
	programs := make(chan found)
	readers.Go(func() {
		watch(ctx, programs, func() (next found) {
			next.version, next.fault = own.Next(ctx)
			return next
		})
	})
	now := seen{unread(root), errors.New("the factory is being read")}
	var next found
	for {
		width, height := size(os.Stdout)
		rows := frame(now.status, now.err, width, height)
		if next.fault != nil {
			rows[len(rows)-1] = cut("a newer version is installed: q, then satelle, goes on with it: "+host.Veiled(next.fault).Error(), width)
		}
		if _, err := fmt.Fprint(c.out, "\x1b[H\x1b[2K"+strings.Join(rows, "\r\n\x1b[2K")); err != nil {
			return false, err
		}
		select {
		case now = <-news:
		case next = <-programs:
			if next.version != "" {
				return true, nil
			}
		case <-ended:
			return false, nil
		case <-ctx.Done():
			return false, nil
		}
	}
}

func unread(root string) host.Status {
	return host.Status{Name: filepath.Base(root), Version: version(), Serves: host.Serves(root)}
}

func watch[T any](ctx context.Context, news chan<- T, read func() T) {
	for {
		select {
		case news <- read():
		case <-ctx.Done():
			return
		}
		select {
		case <-time.After(refresh):
		case <-ctx.Done():
			return
		}
	}
}

func look(ctx context.Context, root, exports string) (host.Status, error) {
	f, err := host.Look(root, exports)
	if err != nil {
		return unread(root), err
	}
	defer f.Close()
	s, err := f.Status(ctx)
	if err != nil {
		return unread(root), err
	}
	s.Version = version()
	return s, nil
}

func frame(s host.Status, err error, width, height int) []string {
	top := append([]string{s.Name}, versions(s)...)
	var parts []section
	if err != nil {
		top = append(top, host.Veiled(err).Error())
	} else {
		top, parts = head(s), sections(s)
	}
	var rows []string
	for _, line := range top {
		rows = append(rows, wrapped(line, width)...)
	}
	left := height - len(rows) - len(parts) - 1
	fit := make([]int, len(parts))
	for given := true; given; {
		given = false
		for i, part := range parts {
			if fit[i] < len(part.rows) && left > len(part.below(fit[i])) {
				left -= 1 + len(part.below(fit[i]))
				fit[i]++
				given = true
			}
		}
	}
	for i, part := range parts {
		if left >= len(parts) {
			rows = append(rows, "")
		}
		title := fmt.Sprintf("%s %d", part.title, len(part.rows))
		if fit[i] < len(part.rows) {
			title += fmt.Sprintf(", %d shown", fit[i])
		}
		rows = append(rows, cut(title, width))
		for at, line := range columns(part.rows[:fit[i]], width) {
			rows = append(rows, line)
			for _, under := range part.below(at) {
				rows = append(rows, cut("    "+under, width))
			}
		}
	}
	for len(rows) < height-1 {
		rows = append(rows, "")
	}
	return append(rows[:height-1], cut("q ends", width))
}

func columns(rows [][]string, width int) (lines []string) {
	var wide [5]int
	for _, row := range rows {
		for i, cell := range row {
			wide[i] = max(wide[i], cells(plain(cell)))
		}
	}
	for {
		total := 0
		for _, w := range wide {
			if w != 0 {
				total += 2 + w
			}
		}
		if total <= width {
			break
		}
		widest := 1
		if wide[3] > wide[1] {
			widest = 3
		}
		if wide[widest] <= narrow {
			widest = slices.Index(wide[:], slices.Max(wide[:]))
		}
		if wide[widest] <= 1 {
			break
		}
		wide[widest]--
	}
	for _, row := range rows {
		line := ""
		for i, cell := range row {
			if wide[i] != 0 {
				cell = cut(cell, wide[i])
				line += "  " + cell + strings.Repeat(" ", wide[i]-cells(cell))
			}
		}
		lines = append(lines, cut(strings.TrimRight(line, " "), width))
	}
	return lines
}

func wrapped(line string, width int) (rows []string) {
	line = plain(line)
	for len(rows) < headRows-1 && cells(line) > width {
		first := upTo(line, width)
		if space := strings.LastIndex(first, " "); space > 0 {
			first = first[:space+1]
		}
		rows = append(rows, strings.TrimRight(first, " "))
		line = line[len(first):]
	}
	return append(rows, cut(line, width))
}

func cut(text string, width int) string {
	if text = plain(text); cells(text) <= width {
		return text
	}
	return upTo(text, width-1) + "…"
}

func upTo(text string, width int) string {
	for at, r := range text {
		if width -= cells(string(r)); width < 0 {
			return text[:at]
		}
	}
	return text
}

func plain(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, text)
}

func cells(text string) (n int) {
	for _, r := range text {
		switch {
		case unicode.In(r, unicode.Mn, unicode.Me):
		case r >= 0x1100 && r <= 0x115f, r >= 0x2e80 && r <= 0xa4cf, r >= 0xac00 && r <= 0xd7a3, r >= 0xf900 && r <= 0xfaff,
			r >= 0xfe30 && r <= 0xfe6f, r >= 0xff00 && r <= 0xff60, r >= 0xffe0 && r <= 0xffe6, r >= 0x1f300 && r <= 0x1faff, r >= 0x20000 && r <= 0x3fffd:
			n += 2
		default:
			n++
		}
	}
	return n
}
