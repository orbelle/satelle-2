package lead

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const Takes = "--takes"

type Exchange struct {
	mu sync.Mutex
	factory.Served
	Watch *factory.ProgramWatch
	File  string
	bad   os.FileInfo
	fault error
	said  string
	takes bool
	lacks bool
}

type Replaced struct{ Program string }

func (r Replaced) Error() string { return "serve goes on as the program that is now at " + r.Program }

func (c *Exchange) Write() error {
	data, err := json.Marshal(c.Served)
	if err == nil {
		err = factory.WriteFile(c.File+".part", string(data))
	}
	if err != nil {
		return err
	}
	return os.Rename(c.File+".part", c.File)
}

func (s *Shift) replaced(ctx context.Context) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.look(ctx)
}

func (s *Shift) look(ctx context.Context) bool {
	said, bad, fault := s.Watch.Next(ctx)
	if s.bad, s.fault = bad, fault; said == "" {
		return false
	}
	takes := TakesOver(ctx, s.Program)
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

func TakesOver(ctx context.Context, program string) bool {
	forms, _ := factory.Replies(ctx, program, "version", Takes)
	return slices.Contains(strings.Fields(forms), strconv.Itoa(factory.Form))
}

func (f *Factory) setEnds(ends bool) {
	f.Ends.Store(ends)
	f.Share.Hurry.Store(true)
}

func (s *Shift) Step(ctx context.Context) error {
	if ctx.Err() != nil {
		return nil
	}
	if s.Change == nil {
		if !s.replaced(ctx) {
			s.unfit()
			return nil
		}
		s.announce()
	} else if !s.Watch.Same() && !s.replaced(ctx) {
		if ctx.Err() == nil {
			s.takeBack()
		}
		return nil
	}
	if s.canTake() {
		if s.Done == nil && s.Leave(ctx, nil) {
			return s.goesOn()
		}
		return nil
	}
	if ended := s.Done == nil && !s.F.Share.Holds() && !s.F.Share.AtWork(); !s.F.Lent.Together(ended || s.late(ctx)) {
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
	if s.Halt() {
		if err := s.F.lapse(); err != nil {
			return err
		}
	}
	return s.goesOn()
}

func (s *Shift) canTake() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.takes
}

func (s *Shift) announce() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.F.setEnds(true)
	s.Change = &factory.Change{Next: s.said, Since: time.Now(), Takes: s.takes}
	how := "serve goes on as that program when what runs has ended"
	if s.takes {
		how = "serve goes on as that program, which takes over what runs"
	}
	s.Tell(fmt.Sprintf("%s is now %s: nothing new is started, and %s", s.Program, s.Next, how))
	s.note()
}

func (s *Shift) Leave(ctx context.Context, jobs []engine.Action) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || s.Change == nil || !s.takes {
		return false
	}
	ready, idle := s.F.Share.CanLeave(jobs)
	if !s.F.Lent.Together(ready) || !s.look(ctx) || !s.takes {
		return false
	}
	err := s.F.hand(jobs)
	switch {
	case errors.Is(err, errNotReady):
		return false
	case err != nil:
		s.Tell("what serve does cannot be handed over: " + err.Error())
		if idle {
			return true
		}
		s.lacks, s.takes, s.Change.Takes = true, false, false
		s.note()
		return false
	}
	if !idle {
		s.Tell("what runs is handed over to " + s.said)
	}
	return true
}

func (s *Shift) late(ctx context.Context) bool {
	c, err := s.F.Config(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.Tell("how long serve may wait to change its program cannot be read: " + err.Error())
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

func (s *Shift) goesOn() error {
	s.Tell("serve goes on as " + s.said)
	return Replaced{s.Program}
}

func (s *Shift) takeBack() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Change == nil || s.F.Share.Over() {
		return
	}
	s.failed()
	s.Tell("serve does not go on as " + s.Next + ", and stays " + s.Version)
	s.Change, s.takes, s.lacks = nil, false, false
	s.F.Lent.Together(false)
	s.F.setEnds(false)
	s.note()
}

func (s *Shift) unfit() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed()
}

func (s *Shift) failed() {
	if s.fault != nil {
		s.Tell("serve stays as it is: " + s.fault.Error())
		s.F.Program.Refuse(s.bad, s.fault)
		s.fault = nil
	}
}

func (s *Shift) note() {
	if err := s.Write(); err != nil {
		s.Tell("what serve waits for cannot be written: " + err.Error())
	}
}
