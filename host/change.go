package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	saysVersion = 2 * time.Second
	letsGo      = 100 * time.Millisecond
	programName = "satelle "
)

type Change struct {
	Next  string
	Since time.Time
	Until *time.Time `json:",omitempty"`
}

type served struct {
	Program string
	Version string
	Service bool `json:",omitempty"`
	*Change `json:",omitempty"`
}

type change struct {
	served
	watch *programWatch
	file  string
	bad   os.FileInfo
	fault error
	said  string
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
	watch *programWatch
	ready func(bool) bool
}

func (l *lent) together(ready bool) bool {
	if l == nil {
		return ready
	}
	return l.ready(ready)
}

func watching(program string) (*programWatch, error) {
	start, err := os.Stat(program)
	return &programWatch{program: program, start: start}, err
}

type Replaced struct{ Program string }

func (r Replaced) Error() string { return "serve goes on as the program that is now at " + r.Program }

func (f *Factory) watched(program, version string) (*change, error) {
	c := &change{served: served{Program: program, Version: version, Service: f.lent != nil}, file: f.runtime("serve.json")}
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

func (w *programWatch) same() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	now, err := os.Stat(w.program)
	return err == nil && unchanged(now, w.good)
}

func (c *change) replaced(ctx context.Context) bool {
	said, bad, fault := c.watch.next(ctx)
	if c.bad, c.fault = bad, fault; said != "" {
		c.said = said
	}
	return said != ""
}

func versionOf(ctx context.Context, program string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, saysVersion)
	defer cancel()
	says := func() ([]byte, error) {
		cmd := exec.CommandContext(ctx, program, "version")
		cmd.WaitDelay = letsGo
		return cmd.Output()
	}
	out, err := says()
	for errors.Is(err, syscall.ETXTBSY) && ctx.Err() == nil {
		wait(ctx, between)
		out, err = says()
	}
	line, _, _ := strings.Cut(string(out), "\n")
	if err != nil {
		return "", fmt.Errorf("%s does not run: %w", program, errors.Join(err, ctx.Err()))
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
		if !s.replaced(ctx) {
			s.unfit()
			return nil
		}
		s.f.setEnds(true)
		s.Change = &Change{Next: s.said, Since: time.Now()}
		s.tell(fmt.Sprintf("%s is now %s: nothing new is started, and serve goes on as that program when what runs has ended", s.Program, s.Next))
		s.note()
	} else if !s.watch.same() && !s.replaced(ctx) {
		if ctx.Err() == nil {
			s.takeBack()
		}
		return nil
	}
	if ended := s.done == nil && !s.f.share.holds(); !s.f.lent.together(ended || s.late(ctx)) {
		return nil
	}
	if !s.replaced(ctx) {
		if ctx.Err() == nil {
			s.takeBack()
		}
		return nil
	}
	if s.halt() {
		if err := s.f.lapse(); err != nil {
			return err
		}
	}
	return s.goesOn()
}

func (s *shift) late(ctx context.Context) bool {
	c, err := s.f.Config(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.tell("how long serve may wait to change its program cannot be read: " + err.Error())
		}
		return false
	}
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
	if s.Change == nil {
		return
	}
	s.unfit()
	s.tell("serve does not go on as " + s.Next + ", and stays " + s.Version)
	s.Change = nil
	s.f.lent.together(false)
	s.f.setEnds(false)
	s.note()
}

func (s *shift) unfit() {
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
