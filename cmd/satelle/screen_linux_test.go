package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

type terminal struct {
	w        *world
	ptm, pts *os.File
	cmd      *exec.Cmd
	mu       sync.Mutex
	rows     [24][]rune
	row      int
	own      bool
	fault    string
}

func (w *world) terminal() *terminal {
	w.t.Helper()
	ptm, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	w.must(err)
	w.t.Cleanup(func() { ptm.Close() })
	fd := int(ptm.Fd())
	w.must(unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0))
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	w.must(err)
	w.must(unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: 80}))
	pts, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	w.must(err)
	w.t.Cleanup(func() { pts.Close() })
	return &terminal{w: w, ptm: ptm, pts: pts}
}

func (w *world) screen() *terminal {
	w.t.Helper()
	s := w.terminal()
	s.cmd = w.command()
	s.cmd.Stdin, s.cmd.Stdout, s.cmd.Stderr = s.pts, s.pts, s.pts
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	w.must(s.cmd.Start())
	w.t.Cleanup(func() { s.cmd.Process.Kill() })
	go s.read()
	return s
}

func (s *terminal) read() {
	var held []byte
	part := make([]byte, 4096)
	for {
		n, err := s.ptm.Read(part)
		if err != nil {
			return
		}
		held = append(held, part[:n]...)
		s.mu.Lock()
		held = s.draw(held)
		s.mu.Unlock()
	}
}

func (s *terminal) draw(text []byte) []byte {
	for len(text) != 0 {
		switch {
		case text[0] == '\x1b':
			end := bytes.IndexAny(text, "HKhl")
			if end < 0 {
				return text
			}
			switch code := string(text[1 : end+1]); code {
			case "[H":
				s.row = 0
			case "[2K":
				s.rows[s.row] = nil
			case "[?1049h", "[?1049l":
				s.own = code == "[?1049h"
			case "[?25h", "[?25l", "[?7h", "[?7l":
			default:
				s.fault = "it writes the sequence " + code
			}
			text = text[end+1:]
		case text[0] == '\r':
			text = text[1:]
		case text[0] == '\n':
			if s.row++; s.row > 23 {
				s.row, s.fault = 23, "it scrolls"
			}
			text = text[1:]
		default:
			end := bytes.IndexAny(text, "\x1b\r\n")
			if end < 0 {
				if !utf8.Valid(text) {
					return text
				}
				end = len(text)
			}
			s.rows[s.row] = append(s.rows[s.row], []rune(string(text[:end]))...)
			if len(s.rows[s.row]) > 80 {
				s.fault = "it writes past column 80: " + string(s.rows[s.row])
			}
			text = text[end:]
		}
	}
	return nil
}

func (s *terminal) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fault != "" {
		s.w.t.Error(s.fault)
	}
	var rows []string
	for _, row := range s.rows {
		rows = append(rows, string(row))
	}
	return strings.Join(rows, "\n")
}

func (s *terminal) shows(all ...string) {
	s.w.t.Helper()
	for end := time.Now().Add(patience); ; time.Sleep(50 * time.Millisecond) {
		text, missing := s.text(), ""
		for _, want := range all {
			if !strings.Contains(text, want) {
				missing = want
			}
		}
		if missing == "" {
			return
		}
		if time.Now().After(end) {
			s.w.t.Fatalf("the screen never says %q:\n%s", missing, text)
		}
	}
}

func (s *terminal) press(keys string) {
	s.w.t.Helper()
	_, err := s.ptm.WriteString(keys)
	s.w.must(err)
}

func (s *terminal) mode() unix.Termios {
	s.w.t.Helper()
	mode, err := unix.IoctlGetTermios(int(s.pts.Fd()), unix.TCGETS)
	s.w.must(err)
	return *mode
}

func (s *terminal) ends() {
	s.w.t.Helper()
	done := make(chan error, 1)
	go func() { done <- s.cmd.Wait() }()
	select {
	case err := <-done:
		s.w.must(err)
	case <-time.After(patience):
		s.w.t.Fatal("the screen does not end")
	}
}

func TestScreenShowsTheFactoryAndKeepsItselfUpToDateAC1(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part one", part("one", "2", "2"))
	s := w.screen()
	first := w.git(w.factory, "rev-parse", "HEAD")[:12]
	s.shows("trial: serve is not running", "applied "+first, version(), "no newer commit waits", "no server", "waits 1", id+"  Part one")
	w.edit("satelle.toml", "items = 4", "items = 3")
	w.commit(w.factory, "Fewer items")
	second := w.git(w.factory, "rev-parse", "HEAD")[:12]
	s.shows("a newer commit "+second+" waits", "applied "+first)
	w.ok("apply")
	s.shows("no newer commit waits", "at most 3 items at once, applied "+second)
	w.serve()
	s.shows("trial: serve runs")
	w.stop()
	s.shows("trial: serve is not running")
	s.press("q")
	s.ends()
}

func TestScreenEndsOnlyOnQAndCtrlCAC3(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for _, key := range []string{"q", "\x03"} {
		s := w.screen()
		s.shows("serve is not running")
		s.press("\x1a\x1c\x13\x04\x1b[A\x1b[B\r Qxj\x1b")
		w.edit("satelle.toml", "items = 4", "items = 3")
		w.commit(w.factory, "Fewer items")
		s.shows("a newer commit")
		if during := s.mode(); during.Lflag&(unix.ICANON|unix.ECHO) != 0 {
			t.Error("the terminal is not in the mode of the screen")
		}
		s.press(key)
		s.ends()
		before := w.terminal().mode()
		if after := s.mode(); after != before {
			t.Errorf("%q leaves the terminal as %+v, not %+v", key, after, before)
		}
		w.edit("satelle.toml", "items = 3", "items = 4")
		w.commit(w.factory, "As before")
	}
}

func TestScreenOnlyReadsAndDoesNotStartServeAC4(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.story("Part one", part("one", "2", "2"))
	w.must(os.RemoveAll(w.path("runtime/commits")))
	before := w.snapshot()
	s := w.screen()
	s.shows("trial: serve is not running", "waits 1")
	time.Sleep(refresh + refresh/2)
	s.press("q")
	s.ends()
	if after := w.snapshot(); after != before {
		t.Errorf("the screen changed the factory from\n%s\nto\n%s", before, after)
	}
	if _, err := os.Stat(w.path("runtime/commits")); err == nil {
		t.Error("the screen wrote the applied commit into the factory")
	}
	if w.status().Serving {
		t.Error("the screen started serve")
	}
	w.must(os.RemoveAll(w.path("runtime")))
	s = w.screen()
	s.shows("factory", "nothing is applied yet")
	s.press("q")
	s.ends()
	if _, err := os.Stat(w.path("runtime")); err == nil {
		t.Error("the screen made the runtime folder")
	}
}

func TestScreenIsNotShownWithoutATerminalOrOutsideAFactoryAC5(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	pts := w.terminal().pts
	for name, change := range map[string]func(*exec.Cmd, *bytes.Buffer){
		"outside a factory":        func(c *exec.Cmd, _ *bytes.Buffer) { c.Dir, c.Stdin, c.Stdout = filepath.Dir(w.stage), pts, pts },
		"no output to a terminal":  func(c *exec.Cmd, out *bytes.Buffer) { c.Stdin, c.Stdout = pts, out },
		"no input from a terminal": func(c *exec.Cmd, _ *bytes.Buffer) { c.Stdout = pts },
	} {
		var out, fault bytes.Buffer
		cmd := w.command()
		cmd.Stderr = &fault
		change(cmd, &out)
		cmd.Run()
		if cmd.ProcessState.ExitCode() != 2 || fault.String() != usage || out.Len() != 0 {
			t.Errorf("%s: it ends with %v and says\n%s%s", name, cmd.ProcessState, out.String(), fault.String())
		}
	}
}

func (s *terminal) inOrder(open bool) {
	s.w.t.Helper()
	s.mu.Lock()
	own := s.own
	s.mu.Unlock()
	if own != open {
		s.w.t.Errorf("the page of the screen is shown: %v, not %v", own, open)
	}
	mode, before := s.mode(), s.w.terminal().mode()
	if open && mode.Lflag&(unix.ICANON|unix.ECHO) != 0 || !open && mode != before {
		s.w.t.Errorf("the terminal is in the mode %+v, and began as %+v", mode, before)
	}
}

func (s *terminal) quits() {
	s.w.t.Helper()
	s.press("q")
	s.ends()
	s.w.until("the page from before the screen is back", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return !s.own
	})
	s.inOrder(false)
}

func TestAC1AC4AnOpenScreenGoesOnAsTheNewProgram(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t)
	scratch := filepath.Join(w.stage, "scratch")
	w.must(os.Mkdir(scratch, 0o755))
	w.env = append(w.env, "TMPDIR="+scratch)
	s := w.screen()
	s.shows("trial: serve is not running", line(older))
	w.ok("update")
	s.shows("trial: serve is not running", line(newer), "q ends")
	if strings.Contains(s.text(), older) {
		t.Errorf("the screen still names the program before:\n%s", s.text())
	}
	s.inOrder(true)
	s.quits()
	if left, _ := filepath.Glob(filepath.Join(scratch, "satelle-*")); len(left) != 0 {
		t.Errorf("the screen leaves %q", left)
	}
}

func TestAC2AScreenThatCannotGoOnKeepsWorkingAndSaysHow(t *testing.T) {
	t.Parallel()
	for name, text := range map[string]string{
		"it does not run":      "no program",
		"it cannot be gone to": "#!/bin/sh\necho '" + line(newer) + "'\nchmod a-x \"$0\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newOlderWorld(t)
			built, err := stamped()
			w.must(err)
			installed := w.program
			next := installed + ".next"
			s := w.screen()
			s.shows("trial: serve is not running", line(older))
			w.program = built[older]
			w.must(os.WriteFile(next, []byte(text), 0o755))
			w.must(os.Rename(next, installed))
			s.shows("a newer version is installed: q, then satelle, goes on with it", line(older))
			w.edit("satelle.toml", "items = 4", "items = 3")
			w.commit(w.factory, "Fewer items")
			s.shows("trial: serve is not running", "a newer commit")
			if rows := strings.Split(s.text(), "\n"); !strings.HasPrefix(rows[23], "a newer version is installed: q, then satelle, goes on with it") {
				t.Errorf("the last row is %q", rows[23])
			}
			s.inOrder(true)
			if name == "it does not run" {
				w.must(os.Link(built[newer], next))
				w.must(os.Rename(next, installed))
				s.shows("trial: serve is not running", line(newer), "q ends")
				s.inOrder(true)
			}
			s.quits()
		})
	}
}

func TestAC3AScreenOfAnotherVersionNamesBoth(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t)
	w.serve()
	w.runsAs(older)
	w.program = program
	s := w.screen()
	s.shows("trial: serve runs", "serve runs "+line(older), "this program is "+version())
	s.quits()
	w.stop()
}
