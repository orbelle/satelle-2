package work

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func StoppedRef(id, step, gate, commit string) string {
	return factory.StoppedRefs + id + "/" + factory.RefName(step, gate) + "/" + commit
}

func UnjudgedRef(id, step, commit string) string {
	return factory.UnjudgedRefs + id + "/" + step + "/" + commit
}

func (f *Factory) keepsUnjudged(ctx context.Context, p factory.Place, step, revision string) error {
	ref := UnjudgedRef(p.ID, step, revision)
	if _, err := p.Git(ctx, "update-ref", ref, revision); err != nil {
		return err
	}
	f.Say(fmt.Sprintf("%s %s of %s was not judged before the push, and is kept here as %s", p.Kind(), revision, p.ID, ref))
	return nil
}

func (f *Factory) marksStart(ctx context.Context, a engine.Action) error {
	p, err := f.Place(ctx, a.Item)
	named := len(f.GatesBeforePush(a)) != 0
	if err != nil && !named {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	defer f.Steady(p.ID)()
	if named {
		stands, err := p.Stands(ctx)
		if err != nil {
			return err
		}
		return p.MarksJudged(ctx, p.ID, a.Step, stands)
	}
	if _, judged, err := p.Judged(ctx, p.ID); err != nil || judged == "" {
		return err
	}
	return p.MarksJudged(ctx, p.ID, "", "")
}

func (f *Factory) marksGate(ctx context.Context, a engine.Action) error {
	if len(f.GatesBeforePush(a)) == 0 {
		return nil
	}
	p, err := f.Place(ctx, a.Item)
	if err != nil {
		return err
	}
	t := p.Repository.Tree()
	if !p.HasCommits() {
		if p, err = f.Made(ctx, a.Item); err != nil {
			return err
		}
		t = p.Tree
	}
	defer f.Steady(p.ID)()
	if _, judged, err := t.Judged(ctx, p.ID); err != nil || judged != "" {
		return err
	}
	return t.MarksJudged(ctx, p.ID, a.Step, t.Ref(ctx, a.Revision.ID+"^{object}"))
}

func (f *Factory) runsGate(ctx context.Context, a engine.Action, limit engine.Duration) engine.Report {
	h := &factory.Hand{F: f.Factory, Action: a, Within: factory.HandOf(ctx)}
	anew := context.WithValue(ctx, askedOthers{}, nil)
	within, cancel := context.WithCancel(context.WithValue(anew, factory.InHand{}, h))
	if limit != 0 {
		within, cancel = context.WithTimeout(within, time.Duration(limit))
	}
	defer cancel()
	r, err := f.RunCommand(within, a)
	switch {
	case ctx.Err() == nil && within.Err() != nil:
		if h.Child != nil && h.Within != nil {
			if err := f.RanOver(ctx, factory.OverAt{Hand: h.Within, Of: WorkAt(a), Limit: limit, At: time.Now()}); err != nil {
				f.Say("whether a limit ran out beside other work is not known: " + err.Error())
			}
		}
		return engine.Report{Verdict: engine.Cannot, Reason: fmt.Sprintf("the limit of %s ran out", limit)}
	case err != nil:
		return engine.Report{Verdict: engine.Cannot, Reason: err.Error(), Lost: f.MarksUnread(err)}
	}
	return r
}

type prejudging struct {
	f       *Factory
	place   factory.Place
	action  engine.Action
	was     engine.Revision
	commit  string
	names   []string
	results []engine.Prejudged
}

func (f *Factory) judge(ctx context.Context, a engine.Action, was engine.Revision, r engine.Report) engine.Report {
	j := prejudging{f: f, action: a, was: was, names: f.GatesBeforePush(a)}
	cannot := func(err error) engine.Report {
		if ctx.Err() == nil {
			return engine.Report{Verdict: engine.Cannot, Reason: "the commit of the step cannot be judged before the push: " + err.Error(), Tags: r.Tags}
		}
		if len(j.names) == 0 {
			return r
		}
		why := "the work was stopped before its commit was judged"
		return engine.Report{Verdict: engine.Cannot, Reason: why, Lost: why}
	}
	var err error
	if j.place, err = f.Place(ctx, a.Item); err != nil {
		return cannot(err)
	}
	p := j.place
	if !p.HasCommits() && len(j.names) == 0 {
		if !p.Ready() {
			return r
		}
		if any, err := p.Held(ctx, "*"); err != nil {
			return cannot(err)
		} else if len(any) == 0 {
			return r
		}
	}
	if j.was.ID == "" {
		j.was.ID = p.Ref(ctx, p.Base())
	}
	free := f.Steady(p.ID)
	j.commit, err = p.Stands(ctx)
	free()
	if err != nil {
		return cannot(err)
	}
	if j.commit == "" {
		return cannot(errors.New("its worktree is at no commit"))
	}
	if j.commit == j.was.ID {
		return r
	}
	known := []string{j.was.ID, p.RemoteTip()}
	held, err := p.Held(ctx, j.commit, known...)
	if err != nil {
		return cannot(err)
	}
	if len(j.names) == 0 && len(held) == 0 {
		return r
	}
	if p.HasCommits() {
		if adds, err := p.Adds(ctx, j.commit, known...); err != nil {
			return cannot(err)
		} else if !adds {
			return r
		}
	}
	now, err := f.look(ctx, a.Item, true)
	if err != nil {
		return cannot(err)
	}
	passed, stop := j.gates(ctx, now)
	for stop != nil && stop.verdict == engine.Cannot && ctx.Err() == nil && f.Lacks(ctx) != nil {
		if why := f.AwaitsApplied(ctx, a, j.commit); why != "" {
			return engine.Report{Verdict: engine.Cannot, Reason: why, Lost: why}
		}
		j.results = nil
		passed, stop = j.gates(ctx, now)
	}
	if ctx.Err() != nil {
		return cannot(ctx.Err())
	}
	if stop != nil {
		return j.takesBack(ctx, r, *stop)
	}
	frees := map[string]bool{}
	for _, gate := range passed {
		frees[StoppedRef(p.ID, a.Step, gate, j.commit)] = true
	}
	var clears strings.Builder
	for _, ref := range held {
		if !frees[ref] && !strings.HasPrefix(ref, UnjudgedRef(p.ID, factory.RefName(a.Step), "")) {
			commit := ref[strings.LastIndex(ref, "/")+1:]
			why := fmt.Sprintf("commit %s in its history was held back before a push", commit)
			if !p.HasCommits() {
				why = fmt.Sprintf("the same files, %s, were held back before a push", commit)
			}
			return j.takesBack(ctx, r, halt{verdict: engine.Failed, reason: why})
		}
		fmt.Fprintf(&clears, "delete %s\n", ref)
	}
	defer f.Steady(p.ID)()
	if _, err := p.Feed(ctx, clears.String(), "update-ref", "--stdin"); err != nil {
		return cannot(err)
	}
	if len(j.names) != 0 {
		if err := p.MarksJudged(ctx, p.ID, a.Step, j.commit); err != nil {
			return cannot(err)
		}
	}
	r.BeforePush, r.Now = j.results, &now
	return r
}

type halt struct {
	verdict     engine.Verdict
	reason, ref string
	waits       bool
	lacks       string
}

func (j *prejudging) gates(ctx context.Context, now engine.Revision) (passed []string, stop *halt) {
	f, id, step := j.f, j.action.Item, j.action.Step
	it, err := f.Item(id)
	if err != nil {
		return nil, &halt{verdict: engine.Cannot, reason: err.Error(), ref: UnjudgedRef(id, factory.RefName(step), j.commit)}
	}
	var due []engine.Action
	limits := map[string]engine.Duration{}
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		due = applied.BeforePush(j.action, now, it.Category, it.Tags, it.Repository)
		for _, name := range j.names {
			limits[name] = applied.Sets[j.action.Version].Gates[name].Limit
		}
	})
	for _, a := range due {
		if a.Kind == engine.KindSkip {
			j.results = append(j.results, engine.Prejudged{Gate: a.Gate, Commit: j.commit, Verdict: engine.Skipped, Rule: a.Rule})
			continue
		}
		r := f.runsGate(ctx, a, limits[a.Gate])
		said := engine.Prejudged{Gate: a.Gate, Commit: j.commit, Verdict: r.Verdict, Reason: factory.Veil(r.Reason)}
		j.results = append(j.results, said)
		switch r.Verdict {
		case engine.Passed:
			passed = append(passed, a.Gate)
		case engine.Failed:
			return nil, &halt{verdict: engine.Failed, reason: said.String(), ref: StoppedRef(id, step, a.Gate, j.commit)}
		default:
			lacks := ""
			if r.Lacks != "" {
				lacks = "gate " + a.Gate + ": " + r.Lacks
			}
			return nil, &halt{engine.Cannot, said.String(), UnjudgedRef(id, factory.RefName(step), j.commit), r.Lost != "", lacks}
		}
	}
	return passed, nil
}

func (j *prejudging) takesBack(ctx context.Context, r engine.Report, stop halt) engine.Report {
	out := engine.Report{Verdict: stop.verdict, Reason: stop.reason, Session: r.Session, Family: r.Family, Model: r.Model, Effort: r.Effort, Ran: r.Ran, BeforePush: j.results, Lacks: stop.lacks, Tags: r.Tags}
	if err := j.resets(ctx, stop.ref); err != nil {
		out.Reason += "; the worktree is not reset: " + err.Error()
		return out
	}
	if stop.waits {
		out.Lost = out.Reason
	}
	if now, err := j.f.Revision(ctx, j.action.Item); err == nil {
		out.Now = &now
	}
	return out
}

func (j *prejudging) resets(ctx context.Context, ref string) error {
	f, p := j.f, j.place
	if ref != "" {
		if _, err := p.Git(ctx, "update-ref", ref, j.commit); err != nil {
			return err
		}
		f.Say(fmt.Sprintf("%s %s of %s is held back before the push, and is kept here as %s", p.Kind(), j.commit, p.ID, ref))
	}
	defer f.filesAlone(j.action)()
	defer f.Steady(p.ID)()
	f.Seen.Delete(p.ID)
	if err := cmp.Or(p.Unlock(ctx), p.Drop(ctx, "refs/satelle/start/"+p.ID+"/")); err != nil {
		return err
	}
	if err := f.resets(ctx, p, j.was.ID); err != nil {
		return err
	}
	if len(j.names) != 0 {
		if err := p.MarksJudged(ctx, p.ID, j.action.Step, j.was.ID); err != nil {
			return err
		}
	}
	return p.Rebase(ctx, j.was.Base)
}

func (f *Factory) mayLeave(ctx context.Context, commit string) error {
	t := f.Tree()
	held, err := t.HeldBack(ctx, commit)
	if err != nil {
		return err
	}
	for _, ref := range held {
		parts := strings.Split(ref, "/")
		if of := parts[len(parts)-1]; !t.Within(ctx, of, factory.Place{ID: parts[3]}.RemoteTip()) {
			return fmt.Errorf("commit %.12s cannot be tried: commit %s in its history was held back before a push", commit, of)
		}
	}
	list, err := t.Git(ctx, "for-each-ref", "--format=%(refname:lstrip=3)", "--contains="+commit, "refs/heads/satelle/")
	if err != nil {
		return err
	}
	for _, id := range strings.Fields(list) {
		_, judged, err := t.Judged(ctx, id)
		if err != nil {
			return err
		}
		if judged == "" {
			continue
		}
		p := factory.Place{ID: id}
		if adds, err := t.Adds(ctx, commit, judged, p.At(), p.RemoteTip()); err != nil {
			return err
		} else if adds {
			return fmt.Errorf("commit %.12s cannot be tried: it is work of %s that no gate has judged before the push", commit, id)
		}
	}
	return nil
}
