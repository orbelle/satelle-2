package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

const (
	KeepsState  = "keep-state"
	unknownHere = 2
)

type keeping struct {
	file  os.FileInfo
	said  string
	form  string
	again time.Time
	stop  context.CancelFunc
	done  chan error
}

func (s *shift) knows() bool { return s.watch.is(s.keeps.file) }

func (s *shift) nextKept(ctx context.Context) bool { return s.f.lent.allKept(s.keepsNext(ctx)) }

func (s *shift) keepsNext(ctx context.Context) bool {
	k := &s.keeps
	if !s.knows() && !s.asksForm(ctx) {
		return false
	}
	if k.form == "" {
		return true
	}
	if making, failed := s.f.start.now(); making && !failed {
		return false
	}
	var fault error
	ended := false
	if k.done != nil {
		select {
		case fault = <-k.done:
			k.stop()
			k.done, ended = nil, true
		default:
			return false
		}
	}
	if ctx.Err() != nil {
		return false
	}
	unfit := s.f.fitsNext(k.form)
	if unfit == nil {
		s.prepares(nil)
		return true
	}
	if exit := new(exec.ExitError); errors.As(fault, &exit) && exit.ExitCode() == unknownHere {
		s.tell(k.said + " cannot make its state before serve goes on as it, and makes it then")
		k.form = ""
		s.prepares(nil)
		return true
	}
	if ended {
		if fault == nil {
			fault = unfit
		}
		k.again = time.Now().Add(refusedFor)
		s.prepareFailed(fault)
	}
	if !time.Now().Before(k.again) {
		s.makesNext(ctx)
	}
	return false
}

func (s *shift) asksForm(ctx context.Context) bool {
	s.endsKeeping()
	file, form := s.watch.found(), ""
	if by := s.f.start.by; by != nil {
		said, err := replies(ctx, s.Program, "version", "--state")
		exit := new(exec.ExitError)
		if err != nil && !(errors.As(err, &exit) && exit.ExitCode() > 0) {
			if ctx.Err() == nil {
				s.tell("the form of the state is not known, and is asked again: " + err.Error())
			}
			return false
		}
		if err == nil && (said != by.Form || s.f.start.yielded()) {
			form = said
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keeps = keeping{file: file, said: s.said, form: form}
	return s.knows()
}

func (f *Factory) fitsNext(form string) error {
	last, err := f.store.last()
	if err != nil || last == 0 {
		return err
	}
	shelf, err := openShelf(f.runtime(stateFile))
	if err != nil {
		return err
	}
	defer shelf.close()
	return f.store.fits(shelf.stateHead, form, last)
}

func (s *shift) makesNext(ctx context.Context) {
	all, err := s.f.store.last()
	if err != nil {
		s.tell(err.Error())
		return
	}
	s.f.start.yield(true)
	s.tell(fmt.Sprintf("%s is now %s, which makes its state first: serve stays %s and hands out work until that is in place", s.Program, s.keeps.said, s.Version))
	s.prepares(&cloud.Preparing{All: all})
	ctx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	s.keeps.stop, s.keeps.done = stop, done
	go func() { done <- s.runsKeeping(ctx) }()
}

func (s *shift) runsKeeping(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, s.Program, KeepsState, s.f.Root)
	cmd.Env, cmd.WaitDelay = withoutMarkers(os.Environ()), drained
	cmd.Stdout = &lines{mu: &sync.Mutex{}, keep: io.Discard, each: func(line []byte) {
		var p cloud.Preparing
		if _, err := fmt.Sscan(string(line), &p.Done, &p.All); err == nil {
			s.prepares(&p)
		}
	}}
	last := ""
	cmd.Stderr = &lines{mu: &sync.Mutex{}, keep: io.Discard, each: func(line []byte) {
		if said := strings.TrimSpace(string(line)); said != "" {
			last = said
		}
	}}
	err := cmd.Run()
	if err != nil && last != "" {
		return fmt.Errorf("%w: %s", err, last)
	}
	return err
}

func (s *shift) prepares(p *cloud.Preparing) {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.f.prepares.Swap(p)
	if before == nil && p == nil {
		return
	}
	if before == nil || p == nil {
		s.f.share.hurry.Store(true)
	}
	s.Prepares = p
	s.note()
}

func (s *shift) prepareFailed(fault error) {
	why := veil(fault.Error())
	s.tell(fmt.Sprintf("the state for %s is not made, so serve stays %s and hands out work, and that is tried again: %s", s.keeps.said, s.Version, why))
	p := cloud.Preparing{Fault: why}
	if now := s.f.prepares.Load(); now != nil {
		p.Done, p.All = now.Done, now.All
	}
	s.prepares(&p)
}

func (s *shift) endsKeeping() {
	if k := &s.keeps; k.done != nil {
		k.stop()
		<-k.done
		k.done = nil
	}
}

func (s *shift) keepsOwn() {
	s.endsKeeping()
	s.mu.Lock()
	s.keeps = keeping{}
	s.mu.Unlock()
	s.prepares(nil)
	if s.f.start.yield(false) {
		s.f.looksAtStart()
	}
}
