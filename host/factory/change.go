package factory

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
	saysVersion = 20 * time.Second
	LetsGo      = 100 * time.Millisecond
	ProgramName = "satelle "
)

type Change struct {
	Next  string
	Since time.Time
	Until *time.Time `json:",omitempty"`
	Takes bool       `json:",omitempty"`
}

type Served struct {
	Program   string
	Version   string
	Process   int
	Service   bool     `json:",omitempty"`
	Temporary []string `json:",omitempty"`
	*Change   `json:",omitempty"`
}

type ProgramWatch struct {
	Program string
	Start   os.FileInfo
	Mu      sync.Mutex
	Good    os.FileInfo
	Bad     os.FileInfo
	Fault   error
}

type Lent struct {
	Watch  *ProgramWatch
	Places *Places
	Ready  func(bool) bool
}

func (l *Lent) Together(ready bool) bool {
	if l == nil {
		return ready
	}
	return l.Ready(ready)
}

func (f *Factory) Served() (Served, error) {
	var s Served
	data, err := os.ReadFile(f.Runtime("serve.json"))
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	return s, err
}

func unchanged(a, b os.FileInfo) bool {
	return b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (w *ProgramWatch) Next(ctx context.Context) (said string, bad os.FileInfo, fault error) {
	w.Mu.Lock()
	defer w.Mu.Unlock()
	now, err := os.Stat(w.Program)
	if err != nil || unchanged(now, w.Start) {
		return "", nil, nil
	}
	if unchanged(now, w.Bad) {
		return "", w.Bad, w.Fault
	}
	said, err = VersionOf(ctx, w.Program)
	if ctx.Err() != nil {
		return "", nil, nil
	}
	w.Good = now
	if err != nil {
		w.Good, w.Bad, w.Fault = nil, now, err
	}
	return said, w.Bad, err
}

func (w *ProgramWatch) Same() bool {
	w.Mu.Lock()
	defer w.Mu.Unlock()
	now, err := os.Stat(w.Program)
	return err == nil && unchanged(now, w.Good)
}

func Replies(ctx context.Context, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, saysVersion)
	defer cancel()
	ask := func() ([]byte, error) {
		cmd := exec.CommandContext(ctx, program, args...)
		cmd.Env, cmd.WaitDelay = WithoutMarkers(os.Environ()), Drained
		return cmd.Output()
	}
	out, err := ask()
	for errors.Is(err, syscall.ETXTBSY) && ctx.Err() == nil {
		Wait(ctx, Between)
		out, err = ask()
	}
	line, _, _ := strings.Cut(string(out), "\n")
	if err != nil {
		return "", fmt.Errorf("%s does not run: %w", program, errors.Join(err, ctx.Err()))
	}
	return line, nil
}

func VersionOf(ctx context.Context, program string) (string, error) {
	line, err := Replies(ctx, program, "version")
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(line, ProgramName) {
		return "", fmt.Errorf("%s does not say which satelle it is: %q", program, line)
	}
	return line, nil
}
