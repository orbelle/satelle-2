package factory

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
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func NewUUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

type Lines struct {
	Mu   *sync.Mutex
	Keep io.Writer
	rest []byte
	Each func([]byte)
}

func (l *Lines) Write(p []byte) (int, error) {
	l.Mu.Lock()
	defer l.Mu.Unlock()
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

func (l *Lines) line(text []byte, end string) {
	io.WriteString(l.Keep, Veil(string(text))+end)
	l.Each(text)
}

func (l *Lines) End() {
	l.Mu.Lock()
	defer l.Mu.Unlock()
	if len(l.rest) != 0 {
		l.line(l.rest, "")
		l.rest = nil
	}
}

func (f *Factory) SessionDir(id string) string { return f.Runtime("sessions", id) }

func (f *Factory) launchers(s AgentSession) (dir string, err error) {
	dir = filepath.Join(f.SessionDir(s.ID), "commands")
	if err := errors.Join(os.RemoveAll(dir), os.MkdirAll(dir, 0o700)); err != nil {
		return "", err
	}
	for _, script := range s.Commands {
		if err := os.WriteFile(filepath.Join(dir, CalledAs(script)), []byte("#!/bin/sh\nexec "+Word(script)+" \"$@\"\n"), 0o700); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func (f *Factory) AskAgent(ctx context.Context, agent Agent, s AgentSession, env []string) engine.Report {
	if c := HandOf(ctx).At(); c != nil {
		agent.Effort = c.Agent.Effort
	}
	r := engine.Report{Verdict: engine.Cannot, Session: s.ID, Family: agent.Family, Model: agent.Model, Effort: agent.Effort}
	a, err := f.run(ctx, agent, s, env)
	r.Session = cmp.Or(a.Session, s.ID)
	r.Ran = Veil(a.Ran)
	r.Unstarted = a.unbegun && !a.limited
	if err == nil && s.Actions && a.Action == nil && a.Verdict == "" && slices.Contains(s.Answers, a.Word) {
		a.Verdict = engine.Passed
	}
	switch {
	case err != nil:
		r.Reason = err.Error()
	case s.Actions && a.Action != nil:
		call, err := engine.CallOf(a.Action)
		if r.Verdict, r.Reason, r.Call = "", a.Reason, call; err != nil {
			r.Verdict, r.Reason = engine.Failed, err.Error()
		}
		r.Asked = len(s.Criteria) != 0
	case a.Verdict == "":
		r.Reason = fmt.Sprintf("%s ended with no verdict that can be read", agent.Program)
		r.Unread = !a.limited && len(a.Refused) == 0 && !r.Unstarted
	default:
		r.Verdict = a.Verdict
		r.Reason = a.Reason
		r.Answer, r.Because = a.Word, a.Because
		r.Lacks = strings.TrimSpace(a.Lacks)
		if a.Missed != nil {
			r.Missed = strings.TrimSpace(*a.Missed)
		}
		if a.Branch.Name != "" {
			r.Branch = &engine.Chosen{Name: Veil(a.Branch.Name), Reason: Veil(a.Branch.Reason)}
		}
		if s.Raises != nil {
			if r.Stories, err = f.answeredStories(a.stories, a.joins); err != nil && r.Verdict == engine.Passed {
				r.Verdict, r.Reason = engine.Failed, err.Error()
			}
		}
		if len(s.Criteria) != 0 {
			if r.Criteria, err = a.criteria(); err != nil {
				r.Verdict, r.Reason = engine.Cannot, err.Error()
			}
		}
	}
	if err == nil {
		var unread error
		if r.Tags, unread = a.tagged(); unread != nil {
			r.Reason = strings.TrimPrefix(r.Reason+"; "+unread.Error(), "; ")
		}
	}
	if a.limited && a.Verdict == "" && r.Call == nil {
		now := time.Now()
		named := a.Until.After(now)
		if !named {
			a.Until = now.Add(agent.AgainAfter())
		}
		r.Limit = &engine.Limit{Account: engine.Account{Program: agent.Program, Model: agent.Model}, Until: a.Until, Named: named}
	}
	r.Refused = a.Refused
	if len(a.Refused) == 0 || r.Verdict == engine.Passed || r.Call != nil {
		return r
	}
	refusal := fmt.Sprintf("%s refused what the agent asked to do: %s", agent.Program, a.Refused[len(a.Refused)-1])
	if r.Verdict == engine.Cannot {
		if a.Missed == nil && r.Limit == nil {
			r.Missed = missedCall(a.Refused[len(a.Refused)-1], a.Commands, a.Dir)
		}
		r.Reason = fmt.Sprintf("%s (%s)", refusal, r.Reason)
	} else {
		r.Reason += "; " + refusal
	}
	return r
}

func (f *Factory) begin(ctx context.Context, agent Agent, s AgentSession, env []string) (*Child, error) {
	use := Adapters[agent.Program]
	program, err := f.Finds(agent.Program)
	if err != nil {
		fault := errors.New(cloud.NotInstalled(agent.Program))
		if why := f.lastFailure(agent.Program); why != "" {
			fault = fmt.Errorf("%w: %s", fault, why)
		}
		return nil, fault
	}
	if err := f.Trusts(agent.Program, append(slices.Clone(s.Trusted), s.Dir)...); err != nil {
		return nil, err
	}
	around, err := f.around(ctx, s.Config, agent)
	if err != nil {
		return nil, err
	}
	h := HandOf(ctx)
	if !h.Goes(BeingStarted) {
		return nil, ErrHanded
	}
	dir := f.SessionDir(s.ID)
	s.Model, s.Effort = agent.Model, agent.asks()
	if use.InWords {
		s.Prompt += s.InWords()
	}
	s.Prompt = Veil(s.Prompt)
	if s.NoTools {
		if use.toolless == nil {
			return nil, errors.New(keepsTools(agent.Program))
		}
		if most := use.toolless.most; len(s.Prompt) > most {
			return nil, fmt.Errorf("the prompt has %d bytes, and at most %d reach a reader without tools whole, so nothing was judged", len(s.Prompt), most)
		}
		use.sets = slices.Concat(use.sets, use.toolless.sets)
	}
	s.File = filepath.Join(dir, "prompt.md")
	if err := errors.Join(os.MkdirAll(dir, 0o700), WriteFile(s.File, s.Prompt)); err != nil {
		return nil, err
	}
	file, through, err := f.Registered(OfAgent, s.Item)
	if err != nil {
		return nil, err
	}
	argv := append(append(f.Limited(through, s.Config), program), use.Args(s)...)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = s.Dir
	cmd.Env = slices.Concat(Without(WithoutMarkers(append(around, env...)), use.outranks), use.sets, []string{"SATELLE_SESSION=" + s.ID})
	if len(s.Commands) != 0 {
		commands, err := f.launchers(s)
		if err != nil {
			return nil, err
		}
		cmd.Env = append(cmd.Env, "PATH="+commands+string(os.PathListSeparator)+f.path())
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if use.Stdin != nil {
		given := filepath.Join(dir, "stdin")
		if err := WriteFile(given, Veil(use.Stdin(s))); err != nil {
			return nil, err
		}
		in, err := os.Open(given)
		if err != nil {
			return nil, err
		}
		defer in.Close()
		cmd.Stdin = in
	}
	out, stdout, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer stdout.Close()
	faults, stderr, err := os.Pipe()
	if err != nil {
		out.Close()
		return nil, err
	}
	defer stderr.Close()
	cmd.Stdout, cmd.Stderr = stdout, stderr
	c := &Child{File: file, Agent: agent, Session: s.ID, Attached: s.Attached, Answer: Answer{Calls: map[string]string{}, Commands: s.Commands, Dir: s.Dir}, Doing: Activity{Heard: time.Now()}}
	if c.Scratch, err = f.Folder(file); err == nil {
		cmd.Env = append(cmd.Env, "TMPDIR="+filepath.Join(c.Scratch, OwnFiles))
		err = c.Hears(f, out, faults)
	}
	if err == nil {
		err = ctx.Err()
	}
	if agent.Limit != 0 {
		c.Deadline = time.Now().Add(time.Duration(agent.Limit))
	}
	if err == nil {
		if err = f.keepsLeft(agent.Program, s, file, cmd.Env); err != nil {
			err = fmt.Errorf("what it leaves cannot be recorded: %w", err)
		}
	}
	if err == nil {
		err = c.Start(cmd)
	}
	if err != nil {
		os.Remove(f.LeftFile(s.ID))
		out.Close()
		faults.Close()
		c.Log.Close()
		EndLeft(file)
		f.Removes(file, c.Scratch)
		return nil, fmt.Errorf("%s ended with %w", agent.Program, err)
	}
	h.Works(c)
	return c, nil
}

func (f *Factory) Trusts(program string, dirs ...string) error {
	record := Adapters[program].Records
	if !f.Role.Started || record == nil {
		return nil
	}
	f.trusting.Lock()
	defer f.trusting.Unlock()
	if kept := f.untrusted[program]; kept != "" {
		dirs = append([]string{kept}, dirs...)
	}
	for _, dir := range dirs {
		if err := record(dir); err != nil {
			if f.untrusted == nil {
				f.untrusted = map[string]string{}
			}
			f.untrusted[program] = dir
			return fmt.Errorf("the folder %s cannot be recorded as trusted: %w", dir, err)
		}
	}
	delete(f.untrusted, program)
	return nil
}

func (f *Factory) Distrusted(program string) bool {
	f.trusting.Lock()
	defer f.trusting.Unlock()
	return f.untrusted[program] != ""
}

func (f *Factory) run(ctx context.Context, agent Agent, s AgentSession, env []string) (Answer, error) {
	c := HandOf(ctx).At()
	if c == nil {
		var err error
		if c, err = f.begin(ctx, agent, s, env); err != nil {
			os.RemoveAll(s.Attached)
			return Answer{}, err
		}
	}
	if err := c.Wait(ctx); err != nil {
		return Answer{}, err
	}
	f.Clear(c)
	_, err := c.Outcome()
	a := c.Answer
	a.unbegun = !a.Began && !errors.Is(ctx.Err(), context.Canceled) && !cloud.SignedOut(a.Fault+"\n"+c.last)
	reach := func(said string) string {
		until, reached := Adapters[agent.Program].Limit(said, time.Now())
		a.limited = reached
		if a.Until.IsZero() {
			a.Until = until
		}
		if reached {
			return said
		}
		return agent.unlevelled(said)
	}
	switch {
	case c.Late || errors.Is(ctx.Err(), context.DeadlineExceeded):
		return a, fmt.Errorf("%s was stopped: the limit of %s for one session ran out", agent.Program, agent.Limit)
	case c.Spent != 0:
		return a, errors.New(f.OutOfMemory(agent.Program, c.Spent))
	case a.Fault != "":
		said := reach(a.Fault)
		return a, fmt.Errorf("%s: %s", agent.Program, said)
	case err != nil:
		said := reach(c.last)
		return a, fmt.Errorf("%s ended with %v: %s", agent.Program, err, said)
	}
	return a, nil
}
