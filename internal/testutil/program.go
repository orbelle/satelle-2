package testutil

import (
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

const CoverEnv = "GOCOVERDIR"

type Program struct {
	Cmd   *exec.Cmd
	t     testing.TB
	name  string
	log   string
	ended chan struct{}
	err   error
}

func Start(t testing.TB, cmd *exec.Cmd) *Program {
	t.Helper()
	p := &Program{Cmd: cmd, t: t, name: filepath.Base(cmd.Path), log: filepath.Join(t.TempDir(), "said"), ended: make(chan struct{})}
	log, err := os.Create(p.log)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		defer close(p.ended)
		p.err = cmd.Wait()
	}()
	t.Cleanup(func() {
		if os.Getenv(CoverEnv) != "" {
			p.endByItself()
		}
		p.Kill()
		if t.Failed() {
			t.Logf("%s said:\n%s", p.name, p.Said())
		}
	})
	return p
}

func (p *Program) Said() string {
	p.t.Helper()
	said, err := os.ReadFile(p.log)
	if err != nil {
		p.t.Fatal(err)
	}
	return string(said)
}

func (p *Program) Ended() bool {
	select {
	case <-p.ended:
		return true
	default:
		return false
	}
}

func (p *Program) Alive() {
	p.t.Helper()
	if p.Ended() {
		p.t.Fatalf("%s ended: %v\n%s", p.name, p.err, p.Said())
	}
}

func (p *Program) Wait() error {
	<-p.ended
	return p.err
}

func (p *Program) endByItself() {
	p.Cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.ended:
	case <-time.After(10 * time.Second):
	}
}

func (p *Program) Kill() {
	p.Cmd.Process.Kill()
	<-p.ended
}

func (p *Program) Stop() error {
	p.Cmd.Process.Signal(syscall.SIGTERM)
	return p.Wait()
}

func KillUnder(t Limited, dir string, said func() string) {
	t.Helper()
	Await(t, "nothing runs under "+dir, func() bool {
		left := ProcessesUnder(dir)
		kill(left)
		return len(left) == 0
	}, said)
}

type Address struct {
	URL string
	to  atomic.Pointer[string]
}

func Hold(t testing.TB) *Address {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	a := &Address{URL: "http://" + l.Addr().String()}
	go func() {
		for {
			from, err := l.Accept()
			if err != nil {
				return
			}
			if to := a.to.Load(); to != nil {
				go Pass(from, *to)
			} else {
				from.Close()
			}
		}
	}()
	return a
}

func (a *Address) PassTo(address string) { a.to.Store(&address) }

func (a *Address) PassToNobody() { a.to.Store(nil) }

func Pass(from net.Conn, to string) {
	defer from.Close()
	on, err := net.Dial("tcp", to)
	if err != nil {
		return
	}
	defer on.Close()
	go func() { io.Copy(on, from); on.(*net.TCPConn).CloseWrite() }()
	io.Copy(from, on)
}
