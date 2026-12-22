package host

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

func newUUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

type lines struct {
	mu   *sync.Mutex
	keep io.Writer
	rest []byte
	each func([]byte)
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rest = append(l.rest, p...)
	for {
		line, rest, ok := bytes.Cut(l.rest, []byte("\n"))
		if !ok {
			break
		}
		l.line(line, "\n")
		l.rest = bytes.Clone(rest)
	}
	return len(p), nil
}

func (l *lines) line(text []byte, end string) {
	io.WriteString(l.keep, veil(string(text))+end)
	l.each(text)
}

func (l *lines) end() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.rest) != 0 {
		l.line(l.rest, "")
		l.rest = nil
	}
}

func (f *Factory) sessionDir(id string) string { return f.runtime("sessions", id) }

func (f *Factory) ask(ctx context.Context, agent Agent, s session, env []string) engine.Report {
	r := engine.Report{Verdict: engine.Cannot, Session: s.id, Family: agent.Family, Model: agent.Model}
	limited := ctx
	if agent.Limit != 0 {
		var cancel context.CancelFunc
		limited, cancel = context.WithTimeout(ctx, time.Duration(agent.Limit))
		defer cancel()
	}
	s.file = filepath.Join(f.sessionDir(s.id), "prompt.md")
	a, err := f.run(limited, agent, s, env)
	if a.verdict == "" && a.refused != "" && !a.limited && limited.Err() == nil {
		s.id = newUUID()
		s.prompt = strings.TrimRight(s.prompt, "\n") + "\n- refused in the session before this one: " + indented(a.refused) + "\n"
		a, err = f.run(limited, agent, s, env)
	}
	r.Session = cmp.Or(a.session, s.id)
	switch {
	case err != nil:
		r.Reason = err.Error()
	case a.verdict == "":
		r.Reason = fmt.Sprintf("%s ended with no verdict that can be read", agent.Program)
	default:
		r.Verdict = a.verdict
		r.Reason = a.reason
	}
	if a.limited && a.verdict == "" {
		now := time.Now()
		named := a.until.After(now)
		if !named {
			a.until = now.Add(time.Duration(cmp.Or(agent.Again, agent.Limit)))
		}
		r.Limit = &engine.Limit{Account: engine.Account{Program: agent.Program, Model: agent.Model}, Until: a.until, Named: named}
	}
	if a.refused == "" || r.Verdict == engine.Passed {
		return r
	}
	refusal := fmt.Sprintf("%s refused what the agent asked to do: %s", agent.Program, a.refused)
	if r.Verdict == engine.Cannot {
		r.Reason = fmt.Sprintf("%s (%s)", refusal, r.Reason)
	} else {
		r.Reason += "; " + refusal
	}
	return r
}

func (f *Factory) run(ctx context.Context, agent Agent, s session, env []string) (answer, error) {
	a := answer{calls: map[string]string{}}
	use := adapters[agent.Program]
	program, err := exec.LookPath(agent.Program)
	if err != nil {
		return a, fmt.Errorf("%s is not installed on this machine", agent.Program)
	}
	dir := filepath.Dir(s.file)
	s.model = agent.Model
	if use.inWords {
		s.prompt += verdictInWords
	}
	s.prompt = veil(s.prompt)
	if err := errors.Join(os.MkdirAll(dir, 0o700), writeFile(s.file, s.prompt)); err != nil {
		return a, err
	}
	log, err := os.OpenFile(filepath.Join(dir, "output.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return a, err
	}
	defer log.Close()
	file, through, err := f.registered(ofAgent)
	if err != nil {
		return a, err
	}
	defer ended(file)
	argv := append(append(through, program), use.args(s)...)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = s.dir
	cmd.Env = append(withoutMarkers(append(s.config.environ(agent.SignIn...), env...)), "SATELLE_SESSION="+s.id)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	if use.stdin != nil {
		cmd.Stdin = strings.NewReader(use.stdin(s))
	}
	var mu sync.Mutex
	last := ""
	out := &lines{mu: &mu, keep: log, each: func(line []byte) { use.out(line, &a) }}
	faults := &lines{mu: &mu, keep: log, each: func(line []byte) {
		last = cmp.Or(strings.TrimSpace(string(line)), last)
		if use.err != nil {
			use.err(string(line), &a)
		}
	}}
	cmd.Stdout = out
	cmd.Stderr = faults
	err = cmd.Run()
	out.end()
	faults.end()
	mu.Lock()
	defer mu.Unlock()
	reach := func(said string) {
		until, reached := use.limit(said, time.Now())
		a.limited = reached
		if a.until.IsZero() {
			a.until = until
		}
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return a, fmt.Errorf("%s was stopped: the limit of %s for one session ran out", agent.Program, agent.Limit)
	case a.fault != "":
		reach(a.fault)
		return a, fmt.Errorf("%s: %s", agent.Program, a.fault)
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		reach(last)
		return a, fmt.Errorf("%s ended with %v: %s", agent.Program, err, last)
	}
	return a, nil
}
