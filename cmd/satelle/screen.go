package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	reading  = time.Second
	refresh  = 2 * time.Second
	ctrlC    = 3
	narrow   = 8
	least    = 20
	headRows = 2
	besides  = 4
	newest   = 3
	below    = 76
	red      = "\x1b[31m"
	yellow   = "\x1b[33m"
	magenta  = "\x1b[35m"
	usual    = "\x1b[39m"
	enter    = "\x1b[?1049h\x1b[?25l\x1b[?7l"
	leave    = "\x1b[?7h\x1b[?25h\x1b[?1049l"
)

type seen struct {
	live      host.Live
	err       error
	program   string
	installed error
}

type found struct {
	version string
	fault   error
}

type readers struct {
	live func(ctx context.Context, latest int) (host.Live, error)
	ask  func(ctx context.Context)
	next func(ctx context.Context) found
}

func (c call) screen(root string) error {
	f, err := host.Look(c.ctx, root, "")
	if lacks := (host.NotWhole{}); errors.As(err, &lacks) {
		lacks.What = "the screen"
		return lacks
	}
	if errors.Is(err, host.ErrEnded) {
		return err
	}
	if err == nil {
		err = errors.Join(mayRead(f, ""), f.Close())
		if err != nil {
			return err
		}
	}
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
	view := host.OpenLive(root, exports)
	defer view.Close()
	return c.follow(unread(root), readers{
		live: func(ctx context.Context, latest int) (host.Live, error) {
			l, err := view.Read(ctx, latest)
			if err != nil {
				return unread(root), err
			}
			return l, nil
		},
		ask: view.Ask,
		next: func(ctx context.Context) (next found) {
			next.version, next.fault = own.Next(ctx)
			return next
		},
	}, func() (width, height int) { return size(os.Stdout) }, ended)
}

func (c call) follow(first host.Live, from readers, size func() (width, height int), ended <-chan struct{}) (goes bool, err error) {
	ctx, stop := context.WithCancel(c.ctx)
	var all sync.WaitGroup
	defer all.Wait()
	defer stop()
	news, programs := make(chan seen), make(chan found)
	all.Go(func() {
		repeat(ctx, reading, news, func() (now seen) {
			_, height := size()
			now.live, now.err = from.live(ctx, height)
			return now
		})
	})
	all.Go(func() { repeat(ctx, refresh, programs, func() found { return from.next(ctx) }) })
	asked := make(chan struct{})
	all.Go(func() {
		repeat(ctx, refresh, asked, func() (done struct{}) {
			from.ask(ctx)
			return done
		})
	})
	now := seen{live: first, err: errors.New("the factory is being read")}
	var next found
	for {
		now.program, now.installed = version(), next.fault
		width, height := size()
		if _, err := fmt.Fprint(c.out, "\x1b[H\x1b[2K"+strings.Join(frame(now, time.Now(), width, height), "\r\n\x1b[2K")); err != nil {
			return false, err
		}
		select {
		case now = <-news:
		case <-asked:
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

func unread(root string) host.Live {
	serves := host.Serves(root)
	return host.Live{Name: filepath.Base(root), Serving: serves != "", Serves: serves}
}

func repeat[T any](ctx context.Context, every time.Duration, news chan<- T, read func() T) {
	for {
		select {
		case news <- read():
		case <-ctx.Done():
			return
		}
		select {
		case <-time.After(every):
		case <-ctx.Done():
			return
		}
	}
}

type cell struct{ text, to, colour string }

func drawn(width int, parts ...cell) string {
	line, end := "", 0
	for _, p := range parts {
		text := cut(p.text, width)
		if text == "" {
			continue
		}
		width -= cells(text)
		if p.to != "" && p.to == plain(p.to) {
			text = "\x1b]8;;" + p.to + "\x1b\\" + text + "\x1b]8;;\x1b\\"
		}
		if p.colour != "" {
			text = p.colour + text + usual
		}
		if line += text; strings.TrimSpace(p.text) != "" {
			end = len(line)
		}
	}
	return line[:end]
}

func pad(text string, width int) string {
	return strings.Repeat(" ", max(0, width-cells(plain(text))))
}

type list struct {
	engine.View
	kept int
	rest string
	does [][]deed
}

type deed struct {
	lead, what, end string
	quiet, asks     bool
}

func (l list) hidden() int { return len(l.Entries) - l.kept }

func (l list) rows() int { return 1 + l.kept + min(1, l.hidden()) }

func frame(s seen, now time.Time, width, height int) []string {
	rows := []string{headOf(s, width)}
	if s.err != nil {
		if line := versionsOf(s); line != "" {
			rows = append(rows, cut(line, width))
		}
		return filled(append(rows, wrapped(host.Veiled(s.err).Error(), width, headRows)...), "", height)
	}
	for _, line := range faultsOf(s, now) {
		rows = append(rows, cut(line, width))
	}
	to := func(path string) string {
		if s.live.Page == "" {
			return ""
		}
		return s.live.Page + path
	}
	lists, others := listsOf(s.live.Views, engine.InActions, engine.InRunning)
	lists = append(lists, listOf(s.live.Next))
	if w := s.live.Wishes; w != nil {
		lists = slices.Insert(lists, 0, listOf(*w))
	}
	if s.live.Inbox != nil {
		others = slices.Insert(others, 0, *s.live.Inbox)
	}
	planned := schedulesOf(s.live.Schedules, now, width)
	room, second, plans, does, events := height-1-len(rows), 1, len(planned), tell(lists, s.live, now, width, math.MaxInt), min(newest, len(s.live.Latest))
	left := fit(lists, room-second-plans-does-events-min(1, events), engine.InNext)
	give := func(n *int) {
		given := min(*n, max(0, -left))
		*n -= given
		left += given
	}
	if give(&events); events == 0 && len(s.live.Latest) != 0 {
		left++
	}
	give(&does)
	give(&second)
	give(&plans)
	if left < 0 {
		left = fit(lists, room, engine.InWishes, engine.InRunning, engine.InActions)
	}
	tell(lists, s.live, now, width, does)
	if second != 0 {
		rows = slices.Insert(rows, 1, technical(s, width))
	}
	if left > 0 {
		rows = append(rows, "")
		events = min(len(s.live.Latest), events+max(0, left-2))
	}
	rows = append(append(rows, listed(lists, to, now, width)...), planned[:plans]...)
	if events != 0 {
		rows = append(append(rows, cut("Latest", width)), latest(s.live, events, to, width)...)
	}
	return filled(rows, counts(others, to, width), height)
}

func filled(rows []string, last string, height int) []string {
	for len(rows) < height-1 {
		rows = append(rows, "")
	}
	return append(rows[:height-1], last)
}

func headOf(s seen, width int) string {
	serves := "  does not serve  "
	if s.live.Serving {
		serves = "  serves  "
	}
	parts := []cell{{text: s.live.Name, to: s.live.Page}, {text: serves + number(cmp.Or(s.live.Serves, s.program))}}
	gap := "      "
	for _, m := range s.live.Machines {
		who := m.Machine
		if m.Of != "" {
			who += " of " + m.Of
		}
		if m.Does != "" {
			who += ", " + m.Does
		}
		parts = append(parts, cell{text: fmt.Sprintf("%s%s %d/%d", gap, who, m.Items, m.Places)})
		gap = "  "
	}
	return drawn(width, parts...)
}

func technical(s seen, width int) string {
	const gap = "    "
	program, process := "installed ", s.live.Process
	if s.installed != nil {
		program = "this program "
	}
	parts := []cell{{text: program + number(s.program) + gap + "process "}, {text: fmt.Sprintf("%.8s", process.Commit), to: process.Link}}
	if !process.Date.IsZero() {
		parts = append(parts, cell{text: " of " + process.Date.Local().Format("2006-01-02 15:04")})
	}
	if waits := newerCommit(process.Newer, process.Applies); waits != "" {
		parts = append(parts, cell{text: gap + waits})
	}
	if s.live.Server != "" {
		_, server, _ := strings.Cut(s.live.Server, "://")
		parts = append(parts, cell{text: gap + "server " + cmp.Or(server, s.live.Server)})
	}
	return drawn(width, parts...)
}

func number(program string) string {
	if words := strings.Fields(program); len(words) > 1 {
		return words[1]
	}
	return program
}

func faultsOf(s seen, now time.Time) (lines []string) {
	l := s.live
	if !l.Serving {
		lines = append(lines, "the factory is not served: run satelle serve")
	}
	if !l.Away.IsZero() {
		lines = append(lines, "the server has not answered for "+age(now.Sub(l.Away)))
	}
	if l.Unsent != 0 {
		lines = append(lines, fmt.Sprintf("%d events wait to be sent, the first for %s", l.Unsent, age(now.Sub(l.Waits))))
	}
	var agents, lacks []string
	for _, a := range l.Agents {
		agents = append(agents, a.Agent+"@"+a.Machine+" is "+a.State)
	}
	for _, m := range l.Lacks {
		lacks = append(lacks, m.Machine+" lacks "+m.What)
	}
	for _, line := range []struct {
		what string
		of   []string
	}{{"an agent does not work: ", agents}, {"a machine lacks something: ", lacks}} {
		if len(line.of) != 0 {
			lines = append(lines, line.what+strings.Join(line.of, ", "))
		}
	}
	if line := versionsOf(s); line != "" {
		lines = append(lines, line)
	}
	return lines
}

func versionsOf(s seen) string {
	var said []string
	if s.installed != nil {
		said = append(said, "a newer version is installed: q, then satelle, goes on with it")
	}
	if runs := s.live.Serves; runs != "" && runs != s.program {
		own := s.program
		if number(runs) != number(own) {
			runs, own = number(runs), number(own)
		}
		said = append(said, "serve runs "+runs+", this program is "+own)
	}
	for _, m := range s.live.Differs {
		said = append(said, m.Machine+" runs "+strings.TrimPrefix(m.Version, "satelle "))
	}
	if len(said) == 0 {
		return ""
	}
	line := strings.Join(said, "; ")
	if s.installed != nil {
		return line + ": " + host.Veiled(s.installed).Error()
	}
	return "another version: " + line
}

func listOf(v engine.View) list {
	l := list{View: v, kept: len(v.Entries), rest: "%d more"}
	if v.Kind == engine.InRunning {
		l.rest = "%d older ones run too"
		l.Entries = slices.SortedStableFunc(slices.Values(v.Entries), func(a, b engine.Entry) int { return b.Since.Compare(a.Since) })
	}
	return l
}

func listsOf(views []engine.View, shown ...string) (lists []list, others []engine.View) {
	for _, kind := range shown {
		for _, v := range views {
			if v.Kind == kind {
				lists = append(lists, listOf(v))
			}
		}
	}
	for _, v := range views {
		if !slices.Contains(shown, v.Kind) && len(v.Entries) != 0 {
			others = append(others, v)
		}
	}
	return lists, others
}

func fit(lists []list, height int, gives ...string) (left int) {
	left = height
	for _, l := range lists {
		left -= l.rows()
	}
	for _, kind := range gives {
		for i := range lists {
			l := &lists[i]
			for l.Kind == kind && left < 0 && l.kept > 0 {
				left += l.rows()
				l.kept--
				left -= l.rows()
			}
		}
	}
	return left
}

func tell(lists []list, l host.Live, now time.Time, width, most int) (lines int) {
	for i := range lists {
		if lists[i].Kind != engine.InActions && lists[i].Kind != engine.InRunning {
			continue
		}
		lists[i].does = nil
		for _, e := range lists[i].Entries {
			var under []deed
			for _, q := range l.Questions[e.ID] {
				if asks := posed(q, width); len(asks) <= most-lines {
					lines += len(asks)
					under = append(under, asks...)
				}
			}
			does := deeds(l, e, now)
			does = does[:min(len(does), most-lines)]
			lines += len(does)
			lists[i].does = append(lists[i].does, append(under, does...))
		}
	}
	return lines
}

func posed(q engine.Call, width int) (all []deed) {
	for _, line := range leads(q) {
		for _, row := range wrapped(line, max(least, width-besides), math.MaxInt) {
			all = append(all, deed{what: row, asks: true})
		}
	}
	return all
}

func deeds(l host.Live, e engine.Entry, now time.Time) (all []deed) {
	for _, r := range e.Runs {
		did, ok := l.Does[r.Event]
		d := deed{what: did.What, end: ", " + age(now.Sub(did.At)) + " ago"}
		if still := now.Sub(did.Heard); ok && still >= l.Quiet {
			d.lead, d.end, d.quiet = "quiet for "+age(still), "", true
			if d.what != "" {
				d.lead += ", last: "
			}
		} else if d.what == "" {
			continue
		}
		if len(e.Runs) > 1 {
			d.lead = r.Who + ": " + d.lead
		}
		all = append(all, d)
	}
	return all
}

func (d deed) line(indent, width int) string {
	if d.asks {
		indent = besides
	}
	room := width - indent - cells(plain(d.lead)) - cells(d.end)
	text := cut(strings.Repeat(" ", indent)+d.lead+cut(d.what, room)+d.end, width)
	if d.quiet {
		return yellow + text + usual
	}
	return text
}

func listed(lists []list, to func(string) string, now time.Time, width int) (rows []string) {
	type line struct {
		id, step, who, age, waits cell
		title                     []cell
	}
	var lines [][]line
	var id, step, who, ago, awaits int
	room, longest := least, 1
	for _, l := range lists {
		var of []line
		for _, e := range l.Entries[:l.kept] {
			n := line{id: cell{text: e.Queue, to: to(cloud.ViewAt(engine.InQueue, e.Queue))}, title: titleOf(e), step: stepOf(e), who: cell{text: whoOf(e)}}
			if l.Kind == engine.InActions && n.who.text == engine.Operator {
				n.who.colour = yellow
			}
			if l.Kind == engine.InNext {
				n.title, n.waits = []cell{{text: e.Title}}, cell{text: e.What}
				awaits, longest = max(awaits, cells(plain(e.What))), max(longest, cells(plain(e.Title)))
			}
			if e.Trouble != nil {
				n.id = cell{text: idOf(e)}
			}
			if e.ID != "" {
				n.id = cell{text: e.ID, to: to(cloud.StoryAt(e.ID))}
			}
			if !e.Since.IsZero() {
				n.age.text = age(now.Sub(e.Since))
			}
			id, step, who, ago = max(id, cells(plain(n.id.text))), max(step, cells(plain(n.step.text))), max(who, cells(plain(n.who.text))), max(ago, cells(n.age.text))
			begins := 1
			for _, c := range n.title[:len(n.title)-1] {
				begins += cells(c.text)
			}
			room = max(room, min(begins, width/2))
			of = append(of, n)
		}
		lines = append(lines, of)
	}
	title := func() int {
		left := width - 2 - ago
		for _, w := range []int{id, step, who} {
			if w != 0 {
				left -= 2 + w
			}
		}
		return left - 2
	}
	for title() < room {
		widest := &step
		if who > step {
			widest = &who
		}
		if *widest <= narrow && id > *widest {
			widest = &id
		}
		if *widest <= 1 {
			break
		}
		*widest--
	}
	type column struct {
		of    []cell
		width int
	}
	for i, l := range lists {
		rows = append(rows, drawn(width, headingOf(l, to)...))
		for at, n := range lines[i] {
			var parts []cell
			columns := []column{{[]cell{n.id}, id}, {[]cell{n.step}, step}, {[]cell{n.who}, who}, {n.title, max(0, title())}}
			if l.Kind == engine.InNext {
				both := max(0, title())
				if who != 0 {
					both += 2 + who
				}
				if wait := min(awaits, max((both-2)/2, both-2-longest)); wait > 0 {
					columns = append(columns[:2], column{n.title, both - 2 - wait}, column{[]cell{n.waits}, wait})
				} else {
					columns = append(columns[:2], column{n.title, both})
				}
			}
			for _, c := range columns {
				if c.width == 0 {
					continue
				}
				parts = append(parts, cell{text: "  "})
				for _, p := range c.of {
					p.text = cut(p.text, c.width)
					c.width -= cells(p.text)
					parts = append(parts, p)
				}
				parts = append(parts, cell{text: strings.Repeat(" ", c.width)})
			}
			rows = append(rows, drawn(width, append(parts, cell{text: "  " + pad(n.age.text, ago)}, n.age)...))
			if l.does != nil {
				for _, d := range l.does[at] {
					rows = append(rows, d.line(besides+id, width))
				}
			}
		}
		if l.hidden() != 0 {
			rows = append(rows, cut("  "+fmt.Sprintf(l.rest, l.hidden()), width))
		}
	}
	return rows
}

func headingOf(l list, to func(string) string) []cell {
	link := to(cloud.ViewAt(l.Kind, l.Name))
	switch l.Kind {
	case engine.InWishes:
		link = ""
	case engine.InNext:
		link = to("")
	}
	size := cell{text: sizeOf(l.View), to: link}
	if l.Kind == engine.InActions && slices.ContainsFunc(l.Entries, func(e engine.Entry) bool { return whoOf(e) == engine.Operator }) {
		size.colour = yellow
	}
	return []cell{{text: l.Label + " ", to: link}, size}
}

func titleOf(e engine.Entry) []cell {
	title := cell{text: e.Line()}
	switch {
	case e.Call == nil:
		return []cell{title}
	case e.Call.Mark == "":
		return []cell{{text: kindOf(e.Call.Kind, "", e.Call.Unmarked()) + ": "}, title}
	}
	return []cell{{text: e.Call.Kind + ", "}, {text: onlyYou, colour: magenta}, {text: ": "}, title}
}

func schedulesOf(schedules []engine.Scheduled, now time.Time, width int) (rows []string) {
	if len(schedules) == 0 {
		return nil
	}
	schedules = slices.Clone(schedules)
	for i := range schedules {
		schedules[i].Machine = ""
	}
	rows = append(rows, cut(fmt.Sprintf("Schedules %d", len(schedules)), width))
	for _, line := range aligned(timetable(schedules, now)) {
		rows = append(rows, cut("  "+strings.TrimSpace(line), width))
	}
	return rows
}

func stepOf(e engine.Entry) cell {
	if e.Fault {
		return cell{text: "! " + e.Step, colour: red}
	}
	return cell{text: e.Step}
}

func whoOf(e engine.Entry) string {
	var who []string
	for _, r := range e.Runs {
		if !slices.Contains(who, r.Who) {
			who = append(who, r.Who)
		}
	}
	return cmp.Or(strings.Join(who, ", "), e.Stands, e.Asks)
}

func sizeOf(v engine.View) string {
	if v.Room != nil {
		return fmt.Sprintf("%d of %d", v.Room.Waiting, v.Room.Limit)
	}
	return fmt.Sprint(len(v.Entries))
}

func latest(l host.Live, n int, to func(string) string, width int) (rows []string) {
	var events []ledger.Event
	for _, e := range l.Latest[:n] {
		events = append(events, e.Event)
	}
	list := entries(events)
	o, wide, who := othersIn(list, l.Hosts), 0, 0
	for i, e := range list {
		wide = max(wide, cells(plain(wordsOf(e, o).item)))
		who = max(who, cells(plain(l.Latest[i].Who)))
	}
	for i, e := range list {
		said := wordsOf(e, o)
		subject := cell{text: said.item}
		if l.Latest[i].Item {
			subject.to = to(cloud.StoryAt(e.Item))
		}
		gap := ""
		if wide != 0 {
			gap = pad(said.item, wide) + "  "
		}
		if who != 0 {
			gap += l.Latest[i].Who + pad(l.Latest[i].Who, who) + "  "
		}
		rows = append(rows, drawn(width, cell{text: "  " + said.at.Local().Format("15:04") + "  "}, subject, cell{text: gap + said.happened(e)}))
	}
	return rows
}

func counts(views []engine.View, to func(string) string, width int) string {
	names := make([]string, len(views))
	for i, v := range views {
		names[i] = plain(v.Label)
	}
	line := func(gap string) (parts []cell, wide int) {
		for i, v := range views {
			if i != 0 {
				parts = append(parts, cell{text: gap})
			}
			parts = append(parts, cell{text: names[i] + " " + sizeOf(v), to: to(cloud.ViewAt(v.Kind, v.Name))})
		}
		for _, p := range parts {
			wide += cells(p.text)
		}
		return parts, wide
	}
	parts, wide := line("    ")
	if wide > width {
		parts, wide = line("  ")
	}
	for wide > width {
		longest := slices.IndexFunc(names, func(name string) bool {
			return !slices.ContainsFunc(names, func(other string) bool { return cells(other) > cells(name) })
		})
		if cells(names[longest]) <= 1 {
			break
		}
		names[longest] = cut(names[longest], cells(names[longest])-1)
		parts, wide = line("  ")
	}
	return drawn(width, parts...)
}

func wrapped(line string, width, most int) (rows []string) {
	line = plain(line)
	for len(rows) < most-1 && cells(line) > width {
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
	if width < 1 {
		return ""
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
