package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	saysVersion = 20 * time.Second
	letsGo      = 100 * time.Millisecond
	programName = "satelle "
	Takes       = "--takes"
)

type Change struct {
	Next  string
	Since time.Time
	Until *time.Time `json:",omitempty"`
	Takes bool       `json:",omitempty"`
}

type served struct {
	Program   string
	Version   string
	Process   int
	Service   bool     `json:",omitempty"`
	Temporary []string `json:",omitempty"`
	*Change   `json:",omitempty"`
	Prepares  *cloud.Preparing `json:",omitempty"`
}

type change struct {
	mu sync.Mutex
	served
	watch *programWatch
	file  string
	bad   os.FileInfo
	fault error
	said  string
	takes bool
	lacks bool
}

type programWatch struct {
	program string
	start   os.FileInfo
	mu      sync.Mutex
	good    os.FileInfo
	bad     os.FileInfo
	fault   error
}

type lent struct {
	watch  *programWatch
	places *places
	ready  func(bool) bool
	kept   func(bool) bool
}

func (l *lent) together(ready bool) bool {
	if l == nil {
		return ready
	}
	return l.ready(ready)
}

func (l *lent) allKept(kept bool) bool {
	if l == nil {
		return kept
	}
	return l.kept(kept)
}

func watching(program string) (*programWatch, error) {
	start, err := os.Stat(program)
	return &programWatch{program: program, start: start}, err
}

type Replaced struct{ Program string }

func (r Replaced) Error() string { return "serve goes on as the program that is now at " + r.Program }

func (f *Factory) watched(program, version string) (*change, error) {
	c := &change{served: served{Program: program, Version: version, Process: os.Getpid(), Service: f.lent != nil, Temporary: temporaryIn()}, file: f.runtime("serve.json")}
	if f.lent != nil {
		c.watch = f.lent.watch
		return c, c.write()
	}
	var err error
	if c.watch, err = watching(program); err != nil {
		return nil, err
	}
	return c, c.write()
}

func (c *change) write() error {
	data, err := json.Marshal(c.served)
	if err == nil {
		err = writeFile(c.file+".part", string(data))
	}
	if err != nil {
		return err
	}
	return os.Rename(c.file+".part", c.file)
}

func (f *Factory) served() (served, error) {
	var s served
	data, err := os.ReadFile(f.runtime("serve.json"))
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	return s, err
}

func unchanged(a, b os.FileInfo) bool {
	return b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (w *programWatch) next(ctx context.Context) (said string, bad os.FileInfo, fault error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now, err := os.Stat(w.program)
	if err != nil || unchanged(now, w.start) {
		return "", nil, nil
	}
	if unchanged(now, w.bad) {
		return "", w.bad, w.fault
	}
	said, err = versionOf(ctx, w.program)
	if ctx.Err() != nil {
		return "", nil, nil
	}
	w.good = now
	if err != nil {
		w.good, w.bad, w.fault = nil, now, err
	}
	return said, w.bad, err
}

type Own struct{ watch *programWatch }

func OwnProgram() (*Own, error) {
	program, err := os.Executable()
	if err != nil {
		return nil, err
	}
	watch, err := watching(program)
	return &Own{watch}, err
}

func (o *Own) Next(ctx context.Context) (said string, fault error) {
	said, _, fault = o.watch.next(ctx)
	return said, fault
}

func (o *Own) GoOn(args, environment []string) {
	err := fmt.Errorf("%s cannot be started: %w", o.watch.program, syscall.Exec(o.watch.program, args, environment))
	o.watch.mu.Lock()
	defer o.watch.mu.Unlock()
	o.watch.good, o.watch.bad, o.watch.fault = nil, o.watch.good, err
}

func (w *programWatch) same() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	now, err := os.Stat(w.program)
	return err == nil && unchanged(now, w.good)
}

func (w *programWatch) found() os.FileInfo {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.good
}

func (w *programWatch) is(file os.FileInfo) bool { return unchanged(w.found(), file) }

func (s *shift) replaced(ctx context.Context) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.look(ctx)
}

func (s *shift) look(ctx context.Context) bool {
	said, bad, fault := s.watch.next(ctx)
	if s.bad, s.fault = bad, fault; said == "" {
		return false
	}
	takes := takesOver(ctx, s.Program)
	if ctx.Err() != nil {
		return false
	}
	s.said, s.takes = said, !s.lacks && takes
	if s.Change != nil && (s.Next != said || s.Takes != s.takes) {
		s.Next, s.Takes = said, s.takes
		s.note()
	}
	return true
}

func takesOver(ctx context.Context, program string) bool {
	forms, _ := replies(ctx, program, "version", Takes)
	return slices.Contains(strings.Fields(forms), strconv.Itoa(Form))
}

func replies(ctx context.Context, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, saysVersion)
	defer cancel()
	ask := func() ([]byte, error) {
		cmd := exec.CommandContext(ctx, program, args...)
		cmd.Env, cmd.WaitDelay = withoutMarkers(os.Environ()), drained
		return cmd.Output()
	}
	out, err := ask()
	for errors.Is(err, syscall.ETXTBSY) && ctx.Err() == nil {
		wait(ctx, between)
		out, err = ask()
	}
	line, _, _ := strings.Cut(string(out), "\n")
	if err != nil {
		return "", fmt.Errorf("%s does not run: %w", program, errors.Join(err, ctx.Err()))
	}
	return line, nil
}

func versionOf(ctx context.Context, program string) (string, error) {
	line, err := replies(ctx, program, "version")
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(line, programName) {
		return "", fmt.Errorf("%s does not say which satelle it is: %q", program, line)
	}
	return line, nil
}

func (f *Factory) setEnds(ends bool) {
	f.ends.Store(ends)
	f.share.hurry.Store(true)
}

func (s *shift) step(ctx context.Context) error {
	if ctx.Err() != nil {
		return nil
	}
	if s.Change == nil {
		if !(s.knows() && s.watch.same()) && !s.replaced(ctx) {
			if ctx.Err() == nil {
				s.keepsOwn()
				s.unfit()
			}
			return nil
		}
		if !s.nextKept(ctx) {
			return nil
		}
		s.announce()
	} else if !s.watch.same() && !s.replaced(ctx) || !s.nextKept(ctx) {
		if ctx.Err() == nil {
			s.takeBack()
		}
		return nil
	}
	if s.canTake() {
		if s.done == nil && s.leave(ctx, nil) {
			return s.goesOn()
		}
		return nil
	}
	if ended := s.done == nil && !s.f.share.holds() && !s.f.share.atWork(); !s.f.lent.together(ended || s.late(ctx)) {
		return nil
	}
	if !s.replaced(ctx) {
		if ctx.Err() == nil {
			s.takeBack()
		}
		return nil
	}
	if s.canTake() || !s.knows() {
		return nil
	}
	if s.halt() {
		if err := s.f.lapse(); err != nil {
			return err
		}
	}
	return s.goesOn()
}

func (s *shift) canTake() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.takes
}

func (s *shift) announce() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.f.setEnds(true)
	s.Change = &Change{Next: s.said, Since: time.Now(), Takes: s.takes}
	how := "serve goes on as that program when what runs has ended"
	if s.takes {
		how = "serve goes on as that program, which takes over what runs"
	}
	s.tell(fmt.Sprintf("%s is now %s: nothing new is started, and %s", s.Program, s.Next, how))
	s.note()
}

func (s *shift) leave(ctx context.Context, jobs []engine.Action) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || s.Change == nil || !s.takes {
		return false
	}
	ready, idle := s.f.share.canLeave(jobs)
	if !s.f.lent.together(ready) || !s.look(ctx) || !s.takes || !s.watch.is(s.keeps.file) {
		return false
	}
	err := s.f.hand(jobs)
	switch {
	case errors.Is(err, errNotReady):
		return false
	case err != nil:
		s.tell("what serve does cannot be handed over: " + err.Error())
		if idle {
			return true
		}
		s.lacks, s.takes, s.Change.Takes = true, false, false
		s.note()
		return false
	}
	if !idle {
		s.tell("what runs is handed over to " + s.said)
	}
	return true
}

func (s *shift) late(ctx context.Context) bool {
	c, err := s.f.Config(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.tell("how long serve may wait to change its program cannot be read: " + err.Error())
		}
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var until *time.Time
	if wait := time.Duration(c.Machine.ChangeWait); wait != 0 {
		at := s.Since.Add(wait)
		until = &at
	}
	if (until == nil) != (s.Until == nil) || until != nil && !until.Equal(*s.Until) {
		s.Until = until
		s.note()
	}
	return until != nil && !time.Now().Before(*until)
}

func (s *shift) goesOn() error {
	s.tell("serve goes on as " + s.said)
	return Replaced{s.Program}
}

func (s *shift) takeBack() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Change == nil || s.f.share.over() {
		return
	}
	s.failed()
	s.tell("serve does not go on as " + s.Next + ", and stays " + s.Version)
	s.Change, s.takes, s.lacks = nil, false, false
	s.f.lent.together(false)
	s.f.setEnds(false)
	s.note()
}

func (s *shift) unfit() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed()
}

func (s *shift) failed() {
	if s.fault != nil {
		s.tell("serve stays as it is: " + s.fault.Error())
		s.f.program.refuse(s.bad, s.fault)
		s.fault = nil
	}
}

func (s *shift) note() {
	if err := s.write(); err != nil {
		s.tell("what serve waits for cannot be written: " + err.Error())
	}
}
