package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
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
		case bytes.HasPrefix(text, []byte("\x1b]")) || len(text) == 1 && text[0] == '\x1b':
			end := bytes.Index(text, []byte("\x1b\\"))
			if end < 0 {
				return text
			}
			if !bytes.HasPrefix(text, []byte("\x1b]8;;")) {
				s.fault = "it writes the sequence " + string(text[1:end])
			}
			text = text[end+2:]
		case text[0] == '\x1b':
			end := bytes.IndexAny(text, "HKhlm")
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
			case red[1:], yellow[1:], magenta[1:], usual[1:]:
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

const (
	idle   = "trial  does not serve  "
	served = "trial  serves  "
	silent = "the factory is not served"
)

func TestScreenShowsTheFactoryAndKeepsItselfUpToDate(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part one", part("one", "2", "2"))
	who, err := host.Username()
	w.must(err)
	s := w.screen()
	s.shows(idle+number(version()), "\ninstalled "+number(version())+"    process "+w.status().Applied[:8]+" of ", silent, " 0/4", "Latest", id+"  "+who+"  created", "backlog 1")
	w.ok("move", id, "blocked", "which", "one")
	s.shows("Actions 1", id+"  blocked", "Part one", id+"  "+who+"  now at blocked")
	other := w.story("Part two", part("two", "2", "2"))
	s.shows(other+"  "+who+"  created", "backlog 1")
	w.serve()
	s.shows(served)
	w.stop()
	s.shows(idle, silent)
	s.press("q")
	s.ends()
}

func TestTheLastLineOfTheScreenBeginsWithTheNewRequests(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", "[depends]", "[requests]\nworkflow = \"article\"\n\n[depends]")
	lines, _ := w.requested("The lamp flickers.")
	s := w.screen()
	s.shows(idle, lines[0], "\ndraft 1")
	w.edit("workflows/factory.toml", "[depends]", `[inbox]
name = "Wishes"
workflow = "article"

[[inbox.status]]
name = "new"
steps = ["draft"]
new = true

[[inbox.status]]
name = "later"
steps = ["sign-off", "publish", "done", "dropped"]

[depends]`)
	w.commit(w.factory, "Name the inbox")
	w.ok("apply")
	s.shows("\nWishes 1    draft 1")
	w.ok("move", lines[0], "dropped", "nobody", "needs", "it")
	s.shows("\nWishes 0")
	s.press("q")
	s.ends()
}

func (w *world) onATerminal(args ...string) string {
	w.t.Helper()
	s := w.terminal()
	cmd := w.command(args...)
	cmd.Stdout = s.pts
	var fault bytes.Buffer
	cmd.Stderr = &fault
	const end = "\x1b[0m"
	said := make(chan string, 1)
	go func() {
		var text []byte
		part := make([]byte, 4096)
		for !bytes.HasSuffix(text, []byte(end)) {
			n, err := s.ptm.Read(part)
			if err != nil {
				break
			}
			text = append(text, part[:n]...)
		}
		said <- string(text)
	}()
	if err := cmd.Run(); err != nil {
		w.t.Fatalf("%v: %v\n%s", args, err, fault.String())
	}
	_, err := s.pts.WriteString(end)
	w.must(err)
	select {
	case text := <-said:
		return text
	case <-time.After(patience):
		w.t.Fatalf("%v: its output does not end", args)
		return ""
	}
}

func TestAMarkedActionIsColouredInATerminal(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "machines.toml", "max_stories = 4", "max_stories = 1", "satelle.toml", "[machine]\n", orchestrated)
	id := w.story("Part one", part("one", "2", "2"))
	file := filepath.Join(w.stage, "action.toml")
	w.write(file, toCopy)
	w.ok("action", "pass", w.ok("ask", id, file), "the account at the printer")
	for _, name := range []string{"status", "log"} {
		if text := w.onATerminal(name); strings.Count(text, "do, "+magenta+"only you"+usual) != 1 {
			t.Errorf("%s does not colour the mark once:\n%q", name, text)
		}
	}
	s := w.screen()
	s.shows("Actions 1", id, "do, only you: Part one")
	s.press("q")
	s.ends()
}

func TestScreenShowsAStoryOnHoldWithAnOpenActionUnderActions(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part one", part("one", "2", "2"))
	file := filepath.Join(w.stage, "action.toml")
	w.write(file, toCopy)
	w.ok("ask", id, file)
	w.ok("hold", id, "no money")
	s := w.screen()
	s.shows("Actions 1", id, "Part one")
	text := s.text()
	if !regexp.MustCompile(id+` +backlog.*operator`).MatchString(text) || strings.Contains(text, "On hold 1") {
		t.Errorf("a story on hold with an open action is not under Actions alone:\n%s", text)
	}
	s.press("q")
	s.ends()
}

func TestTheScreenIsRefusedWithoutTheWholeLedger(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	standsBy(t, w)
	w.losesTheLedger()
	s, cmd := w.terminal(), w.command()
	var said strings.Builder
	cmd.Stdin, cmd.Stdout, cmd.Stderr = s.pts, s.pts, &said
	if err := cmd.Run(); err == nil || !strings.Contains(said.String(), "the screen needs the whole ledger of the factory trial") {
		t.Errorf("the screen ends with %v and says %q", err, said.String())
	}
}

func TestAQuestionWithoutWordsSaysInStatusAndOnTheScreenWhereEachAnswerLeads(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/article.toml", `gates = ["editor", "legal"]`, `gates = [["editor", "legal"]]`)
	w.write(w.path("workflows/note.toml"), "name = \"note\"\nstart = \"first\"\n[steps.first]\nperson = \"owner\"\npass = \"last\"\nfail = \"first\"\n[steps.last]\nend = true\n")
	w.edit("workflows/factory.toml", "[depends]", "[[workflows.rule]]\ncategory = \"note\"\nworkflow = \"note\"\n\n[depends]")
	w.commit(w.factory, "A step that asks a person")
	w.ok("apply")
	article := w.story("On ledgers", "Say what a ledger is.\nmake attachments/article.txt A ledger only grows. | A ledger only grows, still.", `category = "article"`)
	note := w.story("A note", "Read it.", `repository = "child"`, `category = "note"`)
	w.serve()
	asked := map[string]host.Line{}
	w.until("the editor and the owner are asked", func() bool {
		for _, l := range w.status().Person {
			asked[l.Item] = l
		}
		return len(asked) == 2
	})
	status, s := w.ok("status"), w.screen()
	for id, want := range map[string]struct{ step, answers, title, yes, no string }{
		article: {"sign-off", "editor", `Does "On ledgers" pass gate editor at step sign-off?`,
			"The story goes to step publish once these pass: gate legal.", "The story goes to step draft once these have answered: gate legal."},
		note: {"first", "first", `Does "A note" pass step first?`, "The story goes to step last.", "The story begins step first again."},
	} {
		leads := "\n    " + want.title + "\n    yes: " + want.yes + "\n    no: " + want.no + "\n"
		w.contains(status, "\n  "+id+"  "+want.step, leads+"    answer "+id+" "+want.answers+" yes|no REASON\n")
		s.shows(leads)
		q := asked[id].Question
		if q == nil || q.Title != want.title || !slices.Equal(q.Options, []engine.Option{{Title: "yes", Follows: want.yes}, {Title: "no", Follows: want.no}}) {
			t.Errorf("of %s the JSON of status gives %+v", id, q)
		}
	}
	s.press("q")
	s.ends()
	w.stop()
}

func TestAnOpenScreenSaysWhatTheAgentAndThenTheGateDoes(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "satelle.toml", "[machine]\n", "[machine]\nquiet_after = \"1s\"\n",
		"scripts/vet", "for file in", "echo looks at every file\nwhile test -e \"$STAGE/pause-vet\"; do sleep 0.1; done\nfor file in")
	agent, gate := filepath.Join(w.stage, "pause-code"), filepath.Join(w.stage, "pause-vet")
	w.write(agent, "")
	w.write(gate, "")
	w.story("Part one", part("one", "2", "2")+"\nuses make ready")
	s := w.screen()
	w.serve()
	s.shows("coder@", "runs make ready")
	s.shows("quiet for ", ", last: runs make ready")
	w.must(os.Remove(agent))
	s.shows("vet@", "looks at every file")
	s.press("q")
	s.ends()
	w.must(os.Remove(gate))
	w.stop()
}

func TestAStoryIsUnderNextUntilAMachineWorksOnIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	pause := filepath.Join(w.stage, "pause-code")
	w.write(pause, "")
	id := w.story("Part one", part("one", "2", "2"))
	s := w.screen()
	w.serve()
	lack := w.lackIsListed()
	others, withIt := fmt.Sprintf("Actions %d\n", lack), fmt.Sprintf("Actions %d\n", 1+lack)
	s.shows(others, "Running 1\n  "+id+"  code", "Next 0")
	w.stop()
	w.ok("move", id, "blocked", "which", "one")
	s.shows(withIt+"  "+id+"  blocked", "Running 0", "Next 0")
	w.ok("move", id, "code", "this", "one")
	s.shows(others, "Running 0", "Next 1\n  "+id+"  code  Part one", "waits for a machine: step code")
	w.serve()
	s.shows(others, "Running 1\n  "+id+"  code", "Next 0")
	s.press("q")
	s.ends()
	w.must(os.Remove(pause))
	w.stop()
}

func TestScreenEndsOnlyOnQAndCtrlC(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	who, err := host.Username()
	w.must(err)
	for _, key := range []string{"q", "\x03"} {
		s := w.screen()
		s.shows(idle)
		s.press("\x1a\x1c\x13\x04\x1b[A\x1b[B\r Qxj\x1b")
		s.shows(w.story("Part "+strings.Trim(key, "\x03"), "a text") + "  " + who + "  created")
		if during := s.mode(); during.Lflag&(unix.ICANON|unix.ECHO) != 0 {
			t.Error("the terminal is not in the mode of the screen")
		}
		s.press(key)
		s.ends()
		before := w.terminal().mode()
		if after := s.mode(); after != before {
			t.Errorf("%q leaves the terminal as %+v, not %+v", key, after, before)
		}
	}
}

func TestScreenOnlyReadsAndDoesNotStartServe(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.story("Part one", part("one", "2", "2"))
	w.must(os.RemoveAll(w.path("runtime/commits")))
	before := w.snapshot()
	s := w.screen()
	s.shows(idle, "backlog 1")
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

func TestScreenIsNotShownWithoutATerminalOrOutsideAFactory(t *testing.T) {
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

func TestAnOpenScreenGoesOnAsTheNewProgram(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t)
	scratch := filepath.Join(w.stage, "scratch")
	w.must(os.Mkdir(scratch, 0o755))
	w.env = append(w.env, "TMPDIR="+scratch)
	s := w.screen()
	s.shows(idle + older)
	w.ok("update")
	s.shows(idle+newer, silent)
	if strings.Contains(s.text(), older) {
		t.Errorf("the screen still names the program before:\n%s", s.text())
	}
	s.inOrder(true)
	s.quits()
	if left, _ := filepath.Glob(filepath.Join(scratch, "satelle-*")); len(left) != 0 {
		t.Errorf("the screen leaves %q", left)
	}
}

func TestAScreenThatCannotGoOnKeepsWorkingAndSaysHow(t *testing.T) {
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
			who, err := host.Username()
			w.must(err)
			installed := w.program
			next := installed + ".next"
			s := w.screen()
			s.shows(idle + older)
			w.program = built[older]
			w.must(os.WriteFile(next, []byte(text), 0o755))
			w.must(os.Rename(next, installed))
			s.shows("a newer version is installed: q, then satelle, goes on with it", idle+older)
			s.shows(w.story("Part one", "a text")+"  "+who+"  created", idle+older)
			if rows := strings.Split(s.text(), "\n"); !strings.HasPrefix(rows[3], "a newer version is installed: q, then satelle, goes on with it") {
				t.Errorf("under the head stands %q", rows[1:4])
			}
			s.inOrder(true)
			if name == "it does not run" {
				w.must(os.Link(built[newer], next))
				w.must(os.Rename(next, installed))
				s.shows(idle+newer, silent)
				s.inOrder(true)
			}
			s.quits()
		})
	}
}

func TestAScreenOfAnotherVersionNamesBoth(t *testing.T) {
	t.Parallel()
	w := newOlderWorld(t)
	w.serve()
	w.runsAs(older)
	w.program = program
	s := w.screen()
	s.shows(served+older, "another version: serve runs "+older+", this program is "+number(version()))
	s.quits()
	w.stop()
}
