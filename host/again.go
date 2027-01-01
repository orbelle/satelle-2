package host

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const asksAnswer = "The answer of this session could not be read. Give that answer now, and nothing else. Do no more work, run nothing and change nothing. " +
	"When the work came to no verdict, the verdict is cannot, with the reason.\n"

type startedWith struct {
	Item   string
	Dir    string
	Words  string
	Args   []string
	Env    []string
	Memory int64
}

func resuming(args []string) []string {
	args = slices.Clone(args)
	args[slices.Index(args, "--session-id")] = "--resume"
	return args
}

func (f *Factory) answerOf(ctx context.Context, agent Agent, s session, env []string) engine.Report {
	c, err := f.sessionOf(ctx, agent, s, env)
	if err != nil {
		r, _ := f.report(agent, s, answer{}, err)
		return r
	}
	r, read := f.endOf(ctx, agent, s, c)
	if r.Unread && c.first == nil {
		if q := f.asksOnce(ctx, c, r); q != nil {
			f.clear(c)
			c = q
			r, read = f.endOf(ctx, agent, s, c)
		}
	}
	if !c.isOver() {
		return r
	}
	f.clear(c)
	if c.first == nil {
		return r
	}
	if !read {
		return *c.first
	}
	r.Session = c.first.Session
	return r
}

func (f *Factory) asksOnce(ctx context.Context, c *child, first engine.Report) *child {
	use := adapters[c.agent.Program]
	if use.goesOn == nil || c.again == nil || ctx.Err() != nil || !c.deadline.IsZero() && !time.Now().Before(c.deadline) {
		return nil
	}
	l, err := readLeft(f.leftFile(c.session))
	if err != nil || l.Session == "" {
		return nil
	}
	program, err := f.finds(c.agent.Program)
	if err != nil || !handOf(ctx).goes(beingStarted) {
		return nil
	}
	dir, prompt := f.sessionDir(c.session), veil(asksAnswer+c.again.Words)
	file, given := filepath.Join(dir, "question.md"), ""
	args, stdin := use.goesOn(c.again.Args, l.Session, file, prompt)
	err = writeFile(file, prompt)
	if stdin != "" {
		given = filepath.Join(dir, "question.stdin")
		err = errors.Join(err, writeFile(given, stdin))
	}
	q := &child{agent: c.agent, session: c.session, attached: c.attached, deadline: c.deadline, first: &first, answer: answer{commands: c.answer.commands, dir: c.answer.dir}}
	if err == nil {
		err = f.starts(ctx, q, program, c.again, args, given, func(file string, _ []string) error {
			l.File = file
			return l.write()
		})
	}
	if err != nil {
		if f.tell != nil {
			f.tell("session " + first.Session + " cannot be asked for its answer: " + err.Error())
		}
		return nil
	}
	c.attached = ""
	return q
}
