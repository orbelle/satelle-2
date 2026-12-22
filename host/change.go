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
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	saysVersion = 2 * time.Second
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
	Program string
	Version string
	*Change `json:",omitempty"`
}

type change struct {
	mu sync.Mutex
	served
	file  string
	start os.FileInfo
	bad   os.FileInfo
	fault error
	said  string
	takes bool
	lacks bool
}

type Replaced struct{ Program string }

func (r Replaced) Error() string { return "serve goes on as the program that is now at " + r.Program }

func (f *Factory) watched(program, version string) (*change, error) {
	start, err := os.Stat(program)
	if err != nil {
		return nil, err
	}
	c := &change{served: served{Program: program, Version: version}, file: f.runtime("serve.json"), start: start}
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

func (c *change) replaced(ctx context.Context) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.look(ctx)
}

func (c *change) back() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now, err := os.Stat(c.Program)
	return err != nil || unchanged(now, c.start) || unchanged(now, c.bad)
}

func (c *change) look(ctx context.Context) bool {
	now, err := os.Stat(c.Program)
	if err != nil || unchanged(now, c.start) || unchanged(now, c.bad) {
		return false
	}
	said, err := versionOf(ctx, c.Program)
	forms, _ := says(ctx, c.Program, "version", Takes)
	if ctx.Err() != nil {
		return false
	}
	c.said, c.fault = said, err
	if err != nil {
		c.bad = now
		return false
	}
	c.takes = !c.lacks && slices.Contains(strings.Fields(forms), strconv.Itoa(Form))
	if c.Change != nil {
		c.Change.Takes = c.takes
	}
	return true
}

func says(ctx context.Context, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, saysVersion)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.WaitDelay = letsGo
	out, err := cmd.Output()
	line, _, _ := strings.Cut(string(out), "\n")
	if err != nil {
		return "", fmt.Errorf("%s does not run: %w", program, errors.Join(err, ctx.Err()))
	}
	return line, nil
}

func versionOf(ctx context.Context, program string) (string, error) {
	line, err := says(ctx, program, "version")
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
		if !s.replaced(ctx) {
			s.unfit()
			return nil
		}
		s.announce()
	}
	if s.canTake() {
		if s.done == nil && s.leave(ctx, nil) {
			return s.goesOn()
		}
		if s.back() && ctx.Err() == nil {
			s.takeBack()
		}
		return nil
	}
	if (s.done != nil || s.f.share.holds()) && !s.late(ctx) {
		return nil
	}
	if !s.replaced(ctx) {
		if ctx.Err() == nil {
			s.takeBack()
		}
		return nil
	}
	if s.canTake() {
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
	if !ready || !s.look(ctx) || !s.takes {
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
		s.fault = nil
	}
}

func (s *shift) note() {
	if err := s.write(); err != nil {
		s.tell("what serve waits for cannot be written: " + err.Error())
	}
}
