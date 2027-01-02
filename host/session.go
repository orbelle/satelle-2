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
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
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

func (f *Factory) launchers(s session) (dir string, err error) {
	dir = filepath.Join(f.sessionDir(s.id), "commands")
	if err := errors.Join(os.RemoveAll(dir), os.MkdirAll(dir, 0o700)); err != nil {
		return "", err
	}
	for _, script := range s.commands {
		if err := os.WriteFile(filepath.Join(dir, calledAs(script)), []byte("#!/bin/sh\nexec "+word(script)+" \"$@\"\n"), 0o700); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func (f *Factory) ask(ctx context.Context, agent Agent, s session, env []string) engine.Report {
	c, err := f.sessionOf(ctx, agent, s, env)
	if err != nil {
		r, _ := f.report(agent, s, answer{}, err)
		return r
	}
	r, _ := f.endOf(ctx, agent, s, c)
	if c.isOver() {
		f.clear(c)
	}
	return r
}

func (f *Factory) sessionOf(ctx context.Context, agent Agent, s session, env []string) (*child, error) {
	if c := handOf(ctx).at(); c != nil {
		return c, nil
	}
	c, err := f.begin(ctx, agent, s, env)
	if err != nil {
		os.RemoveAll(s.attached)
	}
	return c, err
}

func (f *Factory) endOf(ctx context.Context, agent Agent, s session, c *child) (r engine.Report, read bool) {
	agent.Effort = c.agent.Effort
	a, err := f.run(ctx, agent, c)
	return f.report(agent, s, a, err)
}

func (f *Factory) report(agent Agent, s session, a answer, err error) (r engine.Report, read bool) {
	r = engine.Report{Verdict: engine.Cannot, Session: s.id, Family: agent.Family, Model: agent.Model, Effort: agent.Effort}
	r.Session = cmp.Or(a.session, s.id)
	r.Ran = veil(a.ran)
	r.Unstarted = a.unbegun && !a.limited
	if err == nil && s.actions && a.action == nil && a.verdict == "" && slices.Contains(s.answers, a.word) {
		a.verdict = engine.Passed
	}
	switch {
	case err != nil:
		r.Reason = err.Error()
	case s.actions && a.action != nil:
		read = true
		call, err := engine.CallOf(a.action)
		if r.Verdict, r.Reason, r.Call = "", a.reason, call; err != nil {
			r.Verdict, r.Reason = engine.Failed, err.Error()
		}
		r.Asked = len(s.criteria) != 0
	case a.verdict == "":
		r.Reason = fmt.Sprintf("%s ended with no verdict that can be read", agent.Program)
		r.Unread = !a.limited && len(a.refused) == 0 && !r.Unstarted
	default:
		read = true
		r.Verdict = a.verdict
		r.Reason = a.reason
		r.Answer, r.Because = a.word, a.because
		r.Lacks = strings.TrimSpace(a.lacks)
		if a.missed != nil {
			r.Missed = strings.TrimSpace(*a.missed)
		}
		if a.branch.Name != "" {
			r.Branch = &engine.Chosen{Name: veil(a.branch.Name), Reason: veil(a.branch.Reason)}
		}
		if s.raises != nil {
			if r.Stories, err = f.answeredStories(a.stories, a.joins); err != nil && r.Verdict == engine.Passed {
				r.Verdict, r.Reason = engine.Failed, err.Error()
			}
		}
		if len(s.criteria) != 0 {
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
	if a.limited && a.verdict == "" && r.Call == nil {
		now := time.Now()
		named := a.until.After(now)
		if !named {
			a.until = now.Add(agent.again())
		}
		r.Limit = &engine.Limit{Account: engine.Account{Program: agent.Program, Model: agent.Model}, Until: a.until, Named: named}
	}
	r.Refused = a.refused
	if len(a.refused) == 0 || r.Verdict == engine.Passed || r.Call != nil {
		return r, read
	}
	refusal := fmt.Sprintf("%s refused what the agent asked to do: %s", agent.Program, a.refused[len(a.refused)-1])
	if r.Verdict == engine.Cannot {
		if a.missed == nil && r.Limit == nil {
			r.Missed = missedCall(a.refused[len(a.refused)-1], a.commands, a.dir)
		}
		r.Reason = fmt.Sprintf("%s (%s)", refusal, r.Reason)
	} else {
		r.Reason += "; " + refusal
	}
	return r, read
}

func (f *Factory) begin(ctx context.Context, agent Agent, s session, env []string) (*child, error) {
	use := adapters[agent.Program]
	program, err := f.finds(agent.Program)
	if err != nil {
		fault := errors.New(cloud.NotInstalled(agent.Program))
		if why := f.lastFailure(agent.Program); why != "" {
			fault = fmt.Errorf("%w: %s", fault, why)
		}
		return nil, fault
	}
	dir := f.sessionDir(s.id)
	s.file = filepath.Join(dir, "prompt.md")
	if s.reader && use.apart {
		if _, err := readerProgram(); err != nil {
			return nil, err
		}
		s.checkout, s.dir = s.dir, filepath.Join(dir, startFolder)
		if err := errors.Join(os.RemoveAll(s.dir), os.MkdirAll(s.dir, 0o700)); err != nil {
			return nil, err
		}
	}
	if err := f.trusts(agent.Program, append(slices.Clone(s.trusted), s.dir)...); err != nil {
		return nil, err
	}
	around, err := f.around(ctx, s.config, agent)
	if err != nil {
		return nil, err
	}
	if !handOf(ctx).goes(beingStarted) {
		return nil, errHanded
	}
	s.model, s.effort = agent.Model, agent.asks()
	if use.told != nil {
		s.prompt += use.told(s)
	}
	if use.inWords {
		s.prompt += s.inWords()
	}
	s.prompt = veil(s.prompt)
	if s.noTools {
		if use.toolless == nil {
			return nil, errors.New(keepsTools(agent.Program))
		}
		if most := use.toolless.most; len(s.prompt) > most {
			return nil, fmt.Errorf("the prompt has %d bytes, and at most %d reach a reader without tools whole, so nothing was judged", len(s.prompt), most)
		}
		use.sets = slices.Concat(use.sets, use.toolless.sets)
	}
	if err := errors.Join(os.MkdirAll(dir, 0o700), writeFile(s.file, s.prompt)); err != nil {
		return nil, err
	}
	g := &startedWith{Item: s.item, Dir: s.dir, Args: use.args(s), Memory: f.runMemory(s.config).Most}
	if use.inWords {
		g.Words = s.inWords()
	}
	g.Env = slices.Concat(without(withoutMarkers(append(around, env...)), use.outranks), use.sets, []string{"SATELLE_SESSION=" + s.id})
	if len(s.commands) != 0 {
		commands, err := f.launchers(s)
		if err != nil {
			return nil, err
		}
		g.Env = append(g.Env, "PATH="+commands+string(os.PathListSeparator)+f.path())
	}
	given := ""
	if use.stdin != nil {
		given = filepath.Join(dir, "stdin")
		if err := writeFile(given, veil(use.stdin(s))); err != nil {
			return nil, err
		}
	}
	c := &child{agent: agent, session: s.id, attached: s.attached, again: g, answer: answer{commands: s.commands, dir: s.dir}}
	if agent.Limit != 0 {
		c.deadline = time.Now().Add(time.Duration(agent.Limit))
	}
	err = f.starts(ctx, c, program, g, g.Args, given, func(file string, env []string) error {
		return f.keepsLeft(agent.Program, s, file, env)
	})
	if err != nil {
		os.Remove(f.leftFile(s.id))
		return nil, err
	}
	return c, nil
}

func (f *Factory) starts(ctx context.Context, c *child, program string, g *startedWith, args []string, given string, keeps func(file string, env []string) error) error {
	file, through, err := f.registered(ofAgent, g.Item)
	if err != nil {
		return err
	}
	argv := append(append(limited(through, g.Memory), program), args...)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = g.Dir, slices.Clone(g.Env)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if given != "" {
		in, err := os.Open(given)
		if err != nil {
			return err
		}
		defer in.Close()
		cmd.Stdin = in
	}
	out, stdout, err := os.Pipe()
	if err != nil {
		return err
	}
	defer stdout.Close()
	faults, stderr, err := os.Pipe()
	if err != nil {
		out.Close()
		return err
	}
	defer stderr.Close()
	cmd.Stdout, cmd.Stderr = stdout, stderr
	c.file, c.answer.calls, c.doing = file, map[string]string{}, activity{Heard: time.Now()}
	if c.scratch, err = f.folder(file); err == nil {
		cmd.Env = append(cmd.Env, "TMPDIR="+filepath.Join(c.scratch, ownFiles))
		err = c.hears(f, out, faults)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		if err = keeps(file, cmd.Env); err != nil {
			err = fmt.Errorf("what it leaves cannot be recorded: %w", err)
		}
	}
	if err == nil {
		err = c.start(cmd)
	}
	if err != nil {
		out.Close()
		faults.Close()
		c.log.Close()
		ended(file)
		f.removes(file, c.scratch)
		return fmt.Errorf("%s ended with %w", c.agent.Program, err)
	}
	h := handOf(ctx)
	h.works(c)
	if h != nil {
		f.scripts.notes(h.event(), false)
	}
	return nil
}

func (f *Factory) trusts(program string, dirs ...string) error {
	record := adapters[program].records
	if !f.role.started || record == nil {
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

func (f *Factory) distrusted(program string) bool {
	f.trusting.Lock()
	defer f.trusting.Unlock()
	return f.untrusted[program] != ""
}

func (f *Factory) run(ctx context.Context, agent Agent, c *child) (answer, error) {
	if err := c.wait(ctx); err != nil {
		return answer{}, err
	}
	_, err := c.outcome()
	a := c.answer
	a.unbegun = !a.began && !errors.Is(ctx.Err(), context.Canceled) && !cloud.SignedOut(a.fault+"\n"+c.last)
	reach := func(said string) string {
		until, reached := adapters[agent.Program].limit(said, time.Now())
		a.limited = reached
		if a.until.IsZero() {
			a.until = until
		}
		if reached {
			return said
		}
		return agent.unlevelled(said)
	}
	switch {
	case c.late || errors.Is(ctx.Err(), context.DeadlineExceeded):
		return a, fmt.Errorf("%s was stopped: the limit of %s for one session ran out", agent.Program, agent.Limit)
	case c.spent != 0:
		return a, errors.New(f.outOfMemory(agent.Program, c.spent))
	case a.fault != "":
		said := reach(a.fault)
		return a, fmt.Errorf("%s: %s", agent.Program, said)
	case err != nil:
		said := reach(c.last)
		return a, fmt.Errorf("%s ended with %v: %s", agent.Program, err, said)
	}
	return a, nil
}
