package factory

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const Drained = 2 * time.Second

type stream struct {
	file  *os.File
	Lines *Lines
	over  bool
}

func (o *stream) read() {
	part := make([]byte, 1<<15)
	for {
		n, err := o.file.Read(part)
		o.Lines.Write(part[:n])
		if err != nil {
			o.over = !errors.Is(err, os.ErrDeadlineExceeded)
			return
		}
	}
}

type Child struct {
	pid      int
	File     string
	Scratch  string
	Attached string
	SignIn   string
	Agent    Agent
	Session  string
	Deadline time.Time
	Again    *startedWith
	First    *engine.Report

	Mu     sync.Mutex
	Killed bool
	Late   bool
	Left   bool
	Exited bool
	Lost   bool
	Status syscall.WaitStatus
	Spent  int64
	Over   chan struct{}

	looks  sync.WaitGroup
	reads  sync.WaitGroup
	saying sync.Mutex
	Answer Answer
	last   string
	Doing  Activity
	Log    *os.File
	Outs   []*stream
}

func (c *Child) Start(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	c.pid = cmd.Process.Pid
	cmd.Process.Release()
	c.GoOn()
	return nil
}

func (c *Child) GoOn() {
	c.Over = make(chan struct{})
	c.Listen()
	c.looks.Go(c.watch)
}

func (c *Child) Hears(f *Factory, outs ...*os.File) (err error) {
	if c.Log, err = os.OpenFile(filepath.Join(f.SessionDir(c.Session), "output.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err != nil {
		return err
	}
	use := Adapters[c.Agent.Program]
	named := use.Stores.said == nil
	for i, each := range []func([]byte){
		func(line []byte) {
			if !named {
				if session := use.Stores.said(line); session != "" {
					err := f.namesLeft(c.Session, session)
					if named = err == nil; !named {
						f.Say("what a session of an agent leaves cannot be recorded: " + err.Error())
					}
				}
			}
			use.Out(line, &c.Answer)
			c.Doing.hears(f.shown(c.Answer.Did))
			c.Answer.Did = ""
		},
		func(line []byte) {
			c.Doing.hears("")
			c.last = cmp.Or(strings.TrimSpace(string(line)), c.last)
		},
	} {
		c.Outs = append(c.Outs, &stream{file: outs[i], over: outs[i] == nil, Lines: &Lines{Mu: &c.saying, Keep: c.Log, Each: each}})
	}
	return nil
}

func (c *Child) Listen() {
	for _, o := range c.Outs {
		if !o.over {
			o.file.SetReadDeadline(time.Time{})
			c.reads.Go(o.read)
		}
	}
}

func (c *Child) Until(at time.Time) {
	for _, o := range c.Outs {
		o.file.SetReadDeadline(at)
	}
	c.reads.Wait()
}

func (c *Child) Reap() {
	pid, err := syscall.Wait4(c.pid, &c.Status, syscall.WNOHANG, nil)
	for errors.Is(err, syscall.EINTR) {
		pid, err = syscall.Wait4(c.pid, &c.Status, syscall.WNOHANG, nil)
	}
	c.Exited, c.Lost = err != nil || pid == c.pid, err != nil
}

func (c *Child) look() (goesOn bool) {
	c.Mu.Lock()
	defer c.Mu.Unlock()
	if c.Left || c.Exited {
		return false
	}
	switch c.Reap(); {
	case c.Exited:
		return false
	case !c.Deadline.IsZero() && !c.Killed && !time.Now().Before(c.Deadline):
		c.Late = true
		c.kill()
	}
	return true
}

var Pauses = func(*Child) { time.Sleep(Between) }

func (c *Child) watch() {
	for c.look() {
		Pauses(c)
	}
	c.Mu.Lock()
	left := c.Left
	c.Mu.Unlock()
	if left {
		return
	}
	c.Until(time.Now().Add(Drained))
	for _, o := range c.Outs {
		o.Lines.End()
		o.file.Close()
	}
	c.Log.Close()
	c.Mu.Lock()
	c.Spent = cmp.Or(c.Spent, SpentIn(c.File))
	c.Mu.Unlock()
	EndLeft(c.File)
	close(c.Over)
}

func (c *Child) kill() {
	c.Killed = true
	Group{ID: c.pid, kept: isKept(c.File)}.signal()
}

func (c *Child) stop() (left bool) {
	c.Mu.Lock()
	defer c.Mu.Unlock()
	if !c.Left && !c.Exited && !c.Killed {
		c.kill()
	}
	return c.Left
}

func (f *Factory) EndChild(c *Child) {
	if c.stop() {
		c.looks.Wait()
		c.Left = false
		c.Over = make(chan struct{})
		c.looks.Go(c.watch)
		c.stop()
	}
	<-c.Over
	f.Clear(c)
}

func (f *Factory) Clear(c *Child) {
	f.Removes(c.File, c.Scratch)
	os.RemoveAll(c.Attached)
	os.RemoveAll(c.SignIn)
}

func (c *Child) Wait(ctx context.Context) error {
	select {
	case <-c.Over:
		return nil
	case <-ctx.Done():
	}
	if c.stop() {
		return ErrHanded
	}
	<-c.Over
	return nil
}

func (c *Child) IsOver() bool {
	select {
	case <-c.Over:
		return true
	default:
		return false
	}
}

func (c *Child) Outcome() (code int, err error) {
	switch {
	case c.Lost:
		return -1, errors.New("no status")
	case !c.Status.Exited():
		return -1, fmt.Errorf("signal: %v", c.Status.Signal())
	case c.Status.ExitStatus() != 0:
		return c.Status.ExitStatus(), fmt.Errorf("exit status %d", c.Status.ExitStatus())
	}
	return 0, nil
}
