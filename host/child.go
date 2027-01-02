package host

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

const drained = 2 * time.Second

type stream struct {
	file  *os.File
	lines *lines
	over  bool
}

func (o *stream) read() {
	part := make([]byte, 1<<15)
	for {
		n, err := o.file.Read(part)
		o.lines.Write(part[:n])
		if err != nil {
			o.over = !errors.Is(err, os.ErrDeadlineExceeded)
			return
		}
	}
}

type child struct {
	pid      int
	file     string
	scratch  string
	attached string
	signIn   string
	agent    Agent
	session  string
	deadline time.Time
	again    *startedWith
	first    *engine.Report
	uses     func(time.Duration)

	mu     sync.Mutex
	killed bool
	late   bool
	left   bool
	exited bool
	lost   bool
	status syscall.WaitStatus
	spent  int64
	over   chan struct{}

	looks  sync.WaitGroup
	reads  sync.WaitGroup
	saying sync.Mutex
	answer answer
	last   string
	doing  activity
	log    *os.File
	outs   []*stream
}

func (c *child) start(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	c.pid = cmd.Process.Pid
	cmd.Process.Release()
	c.goOn()
	return nil
}

func (c *child) goOn() {
	c.over = make(chan struct{})
	c.listen()
	c.looks.Go(c.watch)
}

func (c *child) hears(f *Factory, outs ...*os.File) (err error) {
	if c.log, err = os.OpenFile(filepath.Join(f.sessionDir(c.session), "output.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err != nil {
		return err
	}
	use := adapters[c.agent.Program]
	named := use.stores.said == nil
	for i, each := range []func([]byte){
		func(line []byte) {
			if !named {
				if session := use.stores.said(line); session != "" {
					err := f.namesLeft(c.session, session)
					if named = err == nil; !named {
						f.tell("what a session of an agent leaves cannot be recorded: " + err.Error())
					}
				}
			}
			use.out(line, &c.answer)
			c.doing.hears(f.shown(c.answer.did))
			c.answer.did = ""
		},
		func(line []byte) {
			c.doing.hears("")
			c.last = cmp.Or(strings.TrimSpace(string(line)), c.last)
		},
	} {
		c.outs = append(c.outs, &stream{file: outs[i], over: outs[i] == nil, lines: &lines{mu: &c.saying, keep: c.log, each: each}})
	}
	return nil
}

func (c *child) listen() {
	for _, o := range c.outs {
		if !o.over {
			o.file.SetReadDeadline(time.Time{})
			c.reads.Go(o.read)
		}
	}
}

func (c *child) until(at time.Time) {
	for _, o := range c.outs {
		o.file.SetReadDeadline(at)
	}
	c.reads.Wait()
}

func (c *child) reap() {
	var used syscall.Rusage
	pid, err := syscall.Wait4(c.pid, &c.status, syscall.WNOHANG, &used)
	for errors.Is(err, syscall.EINTR) {
		pid, err = syscall.Wait4(c.pid, &c.status, syscall.WNOHANG, &used)
	}
	if err == nil && pid == c.pid && c.uses != nil {
		c.uses(time.Duration(used.Utime.Nano() + used.Stime.Nano()))
	}
	c.exited, c.lost = err != nil || pid == c.pid, err != nil
}

func (c *child) look() (goesOn bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.left || c.exited {
		return false
	}
	switch c.reap(); {
	case c.exited:
		return false
	case !c.deadline.IsZero() && !c.killed && !time.Now().Before(c.deadline):
		c.late = true
		c.kill()
	}
	return true
}

var pauses = func(*child) { time.Sleep(between) }

func (c *child) watch() {
	for c.look() {
		pauses(c)
	}
	c.mu.Lock()
	left := c.left
	c.mu.Unlock()
	if left {
		return
	}
	c.until(time.Now().Add(drained))
	for _, o := range c.outs {
		o.lines.end()
		o.file.Close()
	}
	c.log.Close()
	c.mu.Lock()
	c.spent = cmp.Or(c.spent, spentIn(c.file))
	c.mu.Unlock()
	ended(c.file)
	close(c.over)
}

func (c *child) kill() {
	c.killed = true
	group{id: c.pid, kept: isKept(c.file)}.signal()
}

func (c *child) stop() (left bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.left && !c.exited && !c.killed {
		c.kill()
	}
	return c.left
}

func (f *Factory) endChild(c *child) {
	if c.stop() {
		c.looks.Wait()
		c.left = false
		c.over = make(chan struct{})
		c.looks.Go(c.watch)
		c.stop()
	}
	<-c.over
	f.clear(c)
}

func (f *Factory) clear(c *child) {
	f.removes(c.file, c.scratch)
	os.RemoveAll(c.attached)
	os.RemoveAll(c.signIn)
}

func (c *child) wait(ctx context.Context) error {
	select {
	case <-c.over:
		return nil
	case <-ctx.Done():
	}
	if c.stop() {
		return errHanded
	}
	<-c.over
	return nil
}

func (c *child) isOver() bool {
	select {
	case <-c.over:
		return true
	default:
		return false
	}
}

func (c *child) outcome() (code int, err error) {
	switch {
	case c.lost:
		return -1, errors.New("no status")
	case !c.status.Exited():
		return -1, fmt.Errorf("signal: %v", c.status.Signal())
	case c.status.ExitStatus() != 0:
		return c.status.ExitStatus(), fmt.Errorf("exit status %d", c.status.ExitStatus())
	}
	return 0, nil
}
