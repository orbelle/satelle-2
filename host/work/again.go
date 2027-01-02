package work

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const AsksAnswer = "The answer of this session could not be read. Give that answer now, and nothing else. Do no more work, run nothing and change nothing. " +
	"When the work came to no verdict, the verdict is cannot, with the reason.\n"

func (f *Factory) AnswerOf(ctx context.Context, agent factory.Agent, s factory.AgentSession, env []string) engine.Report {
	c, err := f.SessionOf(ctx, agent, s, env)
	if err != nil {
		r, _ := f.Report(agent, s, factory.Answer{}, err)
		return r
	}
	r, read := f.EndOf(ctx, agent, s, c)
	if r.Unread && c.First == nil {
		if q := f.asksOnce(ctx, c, r); q != nil {
			f.Clear(c)
			c = q
			r, read = f.EndOf(ctx, agent, s, c)
		}
	}
	if !c.IsOver() {
		return r
	}
	f.Clear(c)
	if c.First == nil {
		return r
	}
	if !read {
		return *c.First
	}
	r.Session = c.First.Session
	return r
}

func (f *Factory) asksOnce(ctx context.Context, c *factory.Child, first engine.Report) *factory.Child {
	use := factory.Adapters[c.Agent.Program]
	if use.GoesOn == nil || c.Again == nil || ctx.Err() != nil || !c.Deadline.IsZero() && !time.Now().Before(c.Deadline) {
		return nil
	}
	l, err := factory.ReadLeft(f.LeftFile(c.Session))
	if err != nil || l.Session == "" {
		return nil
	}
	program, err := f.Finds(c.Agent.Program)
	if err != nil || !factory.HandOf(ctx).Goes(factory.BeingStarted) {
		return nil
	}
	dir, prompt := f.SessionDir(c.Session), factory.Veil(AsksAnswer+c.Again.Words)
	file, given := filepath.Join(dir, "question.md"), ""
	args, stdin := use.GoesOn(c.Again.Args, l.Session, file, prompt)
	err = factory.WriteFile(file, prompt)
	if stdin != "" {
		given = filepath.Join(dir, "question.stdin")
		err = errors.Join(err, factory.WriteFile(given, stdin))
	}
	q := &factory.Child{Agent: c.Agent, Session: c.Session, Attached: c.Attached, Deadline: c.Deadline, First: &first, Answer: factory.Answer{Commands: c.Answer.Commands, Dir: c.Answer.Dir}}
	if err == nil {
		err = f.Starts(ctx, q, program, c.Again, args, given, func(file string, _ []string) error {
			l.File = file
			return l.Write()
		})
	}
	if err != nil {
		if f.Say != nil {
			f.Say("session " + first.Session + " cannot be asked for its answer: " + err.Error())
		}
		return nil
	}
	c.Attached = ""
	return q
}
