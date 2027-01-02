package host

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	judgedRefs   = "refs/satelle/judged/"
	stoppedRefs  = "refs/satelle/stopped/"
	unjudgedRefs = "refs/satelle/unjudged/"
)

func refName(names ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(names, "\n")))
	return hex.EncodeToString(sum[:6])
}

func stoppedRef(id, step, gate, commit string) string {
	return stoppedRefs + id + "/" + refName(step, gate) + "/" + commit
}

func unjudgedRef(id, step, commit string) string {
	return unjudgedRefs + id + "/" + step + "/" + commit
}

func (t tree) judged(ctx context.Context, id string) (step, commit string, err error) {
	out, err := t.line(ctx, "for-each-ref", "--count=1", "--format=%(refname:lstrip=4) %(objectname)", judgedRefs+id+"/")
	step, commit, _ = strings.Cut(out, " ")
	return step, commit, err
}

func (t tree) marksJudged(ctx context.Context, id, step, commit string) error {
	if err := t.drop(ctx, judgedRefs+id+"/"); err != nil || commit == "" {
		return err
	}
	_, err := t.git(ctx, "update-ref", judgedRefs+id+"/"+refName(step), commit)
	return err
}

func (t tree) there(ctx context.Context, names []string) (commits []string) {
	for _, name := range names {
		if name == "" {
			continue
		}
		if id := t.commit(ctx, name); id != "" {
			commits = append(commits, id)
		}
	}
	return commits
}

func (t tree) adds(ctx context.Context, commit string, known ...string) (bool, error) {
	out, err := t.line(ctx, append([]string{"rev-list", "--max-count=1", commit, "--not"}, t.there(ctx, known)...)...)
	return out != "", err
}

func (t tree) heldBack(ctx context.Context, commit string, known ...string) ([]string, error) {
	find := func(more ...string) ([]string, error) {
		out, err := t.git(ctx, append(append([]string{"for-each-ref", "--format=%(refname)", "--merged=" + commit}, more...), stoppedRefs, unjudgedRefs)...)
		return strings.Fields(out), err
	}
	held, err := find()
	if err != nil || len(held) == 0 {
		return nil, err
	}
	var but []string
	for _, id := range t.there(ctx, known) {
		but = append(but, "--no-merged="+id)
	}
	return find(but...)
}

func (p place) held(ctx context.Context, revision string, known ...string) ([]string, error) {
	if p.hasCommits() {
		return p.heldBack(ctx, revision, known...)
	}
	out, err := p.git(ctx, "for-each-ref", "--format=%(refname)", stoppedRefs+p.id+"/*/"+revision, unjudgedRefs+p.id+"/*/"+revision)
	return strings.Fields(out), err
}

func (p place) stands(ctx context.Context) (string, error) {
	if !p.hasCommits() {
		return p.files(ctx)
	}
	return p.commit(ctx, "HEAD"), ctx.Err()
}

func (p place) kind() string {
	if p.hasCommits() {
		return "commit"
	}
	return "the tree of files"
}

func (f *Factory) keepsUnjudged(ctx context.Context, p place, step, revision string) error {
	ref := unjudgedRef(p.id, step, revision)
	if _, err := p.git(ctx, "update-ref", ref, revision); err != nil {
		return err
	}
	f.tell(fmt.Sprintf("%s %s of %s was not judged before the push, and is kept here as %s", p.kind(), revision, p.id, ref))
	return nil
}

func (p place) staysHere(ctx context.Context, head, to string) (stays bool, step string, err error) {
	if head == "" || head == to {
		return false, "", ctx.Err()
	}
	known := []string{to, p.at(), p.remoteTip()}
	step, judged, err := p.judged(ctx, p.id)
	if err != nil {
		return false, "", err
	}
	if !p.hasCommits() {
		if head == p.ref(ctx, p.at()) {
			return false, "", ctx.Err()
		}
		if judged != "" && judged != head {
			return true, step, nil
		}
	} else if judged != "" && judged != head {
		if adds, err := p.adds(ctx, head, append(known, judged)...); err != nil || adds {
			return adds, step, err
		}
	}
	held, err := p.held(ctx, head, known...)
	return len(held) != 0, "", err
}

func (f *Factory) gatesBeforePush(a engine.Action) (gates []string) {
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		if set := applied.Sets[a.Version]; set != nil {
			gates = set.Workflows[a.Workflow].Steps[a.Step].BeforePush
		}
	})
	return gates
}

func (f *Factory) marksStart(ctx context.Context, a engine.Action) error {
	p, err := f.place(ctx, a.Item)
	named := len(f.gatesBeforePush(a)) != 0
	if err != nil && !named {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	defer f.steady(p.id)()
	if named {
		stands, err := p.stands(ctx)
		if err != nil {
			return err
		}
		return p.marksJudged(ctx, p.id, a.Step, stands)
	}
	if _, judged, err := p.judged(ctx, p.id); err != nil || judged == "" {
		return err
	}
	return p.marksJudged(ctx, p.id, "", "")
}

func (f *Factory) marksGate(ctx context.Context, a engine.Action) error {
	if len(f.gatesBeforePush(a)) == 0 {
		return nil
	}
	p, err := f.place(ctx, a.Item)
	if err != nil {
		return err
	}
	t := p.repository.tree()
	if !p.hasCommits() {
		if p, err = f.made(ctx, a.Item); err != nil {
			return err
		}
		t = p.tree
	}
	defer f.steady(p.id)()
	if _, judged, err := t.judged(ctx, p.id); err != nil || judged != "" {
		return err
	}
	return t.marksJudged(ctx, p.id, a.Step, t.ref(ctx, a.Revision.ID+"^{object}"))
}

func (f *Factory) runsGate(ctx context.Context, a engine.Action, limit engine.Duration) engine.Report {
	h := &hand{f: f, action: a, within: handOf(ctx)}
	anew := context.WithValue(ctx, askedOthers{}, nil)
	within, cancel := context.WithCancel(context.WithValue(anew, inHand{}, h))
	if limit != 0 {
		within, cancel = context.WithTimeout(within, time.Duration(limit))
	}
	defer cancel()
	r, err := f.command(within, a)
	switch {
	case ctx.Err() == nil && within.Err() != nil:
		if h.child != nil && h.within != nil {
			if err := f.ranOver(ctx, overAt{h.within, workAt(a), limit, time.Now()}); err != nil {
				f.tell("whether a limit ran out beside other work is not known: " + err.Error())
			}
		}
		return engine.Report{Verdict: engine.Cannot, Reason: fmt.Sprintf("the limit of %s ran out", limit)}
	case err != nil:
		return engine.Report{Verdict: engine.Cannot, Reason: err.Error(), Lost: f.marksUnread(err)}
	}
	return r
}

type prejudging struct {
	f       *Factory
	place   place
	action  engine.Action
	was     engine.Revision
	commit  string
	names   []string
	results []engine.Prejudged
}

func (f *Factory) judge(ctx context.Context, a engine.Action, was engine.Revision, r engine.Report) engine.Report {
	j := prejudging{f: f, action: a, was: was, names: f.gatesBeforePush(a)}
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
	if j.place, err = f.place(ctx, a.Item); err != nil {
		return cannot(err)
	}
	p := j.place
	if !p.hasCommits() && len(j.names) == 0 {
		if !p.ready() {
			return r
		}
		if any, err := p.held(ctx, "*"); err != nil {
			return cannot(err)
		} else if len(any) == 0 {
			return r
		}
	}
	if j.was.ID == "" {
		j.was.ID = p.ref(ctx, p.base())
	}
	free := f.steady(p.id)
	j.commit, err = p.stands(ctx)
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
	known := []string{j.was.ID, p.remoteTip()}
	held, err := p.held(ctx, j.commit, known...)
	if err != nil {
		return cannot(err)
	}
	if len(j.names) == 0 && len(held) == 0 {
		return r
	}
	if p.hasCommits() {
		if adds, err := p.adds(ctx, j.commit, known...); err != nil {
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
	for stop != nil && stop.verdict == engine.Cannot && ctx.Err() == nil && f.lacks(ctx) != nil {
		if why := f.awaitsApplied(ctx, a, j.commit); why != "" {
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
		frees[stoppedRef(p.id, a.Step, gate, j.commit)] = true
	}
	var clears strings.Builder
	for _, ref := range held {
		if !frees[ref] && !strings.HasPrefix(ref, unjudgedRef(p.id, refName(a.Step), "")) {
			commit := ref[strings.LastIndex(ref, "/")+1:]
			why := fmt.Sprintf("commit %s in its history was held back before a push", commit)
			if !p.hasCommits() {
				why = fmt.Sprintf("the same files, %s, were held back before a push", commit)
			}
			return j.takesBack(ctx, r, halt{verdict: engine.Failed, reason: why})
		}
		fmt.Fprintf(&clears, "delete %s\n", ref)
	}
	defer f.steady(p.id)()
	if _, err := p.feed(ctx, clears.String(), "update-ref", "--stdin"); err != nil {
		return cannot(err)
	}
	if len(j.names) != 0 {
		if err := p.marksJudged(ctx, p.id, a.Step, j.commit); err != nil {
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
	it, err := f.item(id)
	if err != nil {
		return nil, &halt{verdict: engine.Cannot, reason: err.Error(), ref: unjudgedRef(id, refName(step), j.commit)}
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
		said := engine.Prejudged{Gate: a.Gate, Commit: j.commit, Verdict: r.Verdict, Reason: veil(r.Reason)}
		j.results = append(j.results, said)
		switch r.Verdict {
		case engine.Passed:
			passed = append(passed, a.Gate)
		case engine.Failed:
			return nil, &halt{verdict: engine.Failed, reason: said.String(), ref: stoppedRef(id, step, a.Gate, j.commit)}
		default:
			lacks := ""
			if r.Lacks != "" {
				lacks = "gate " + a.Gate + ": " + r.Lacks
			}
			return nil, &halt{engine.Cannot, said.String(), unjudgedRef(id, refName(step), j.commit), r.Lost != "", lacks}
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
		if _, err := p.git(ctx, "update-ref", ref, j.commit); err != nil {
			return err
		}
		f.tell(fmt.Sprintf("%s %s of %s is held back before the push, and is kept here as %s", p.kind(), j.commit, p.id, ref))
	}
	defer f.filesAlone(j.action)()
	defer f.steady(p.id)()
	f.seen.Delete(p.id)
	if err := cmp.Or(p.unlock(ctx), p.drop(ctx, "refs/satelle/start/"+p.id+"/")); err != nil {
		return err
	}
	if err := f.resets(ctx, p, j.was.ID); err != nil {
		return err
	}
	if len(j.names) != 0 {
		if err := p.marksJudged(ctx, p.id, j.action.Step, j.was.ID); err != nil {
			return err
		}
	}
	return p.rebase(ctx, j.was.Base)
}

func (p place) keptHere(ctx context.Context) (facts []fact, err error) {
	for _, kind := range []struct{ name, refs string }{
		{"commits that a gate stopped before the push, kept only on this machine", stoppedRefs},
		{"commits that no gate has judged before the push, kept only on this machine", unjudgedRefs},
	} {
		out, err := p.git(ctx, "for-each-ref", "--format=%(refname)", kind.refs+p.id+"/")
		if err != nil {
			return nil, err
		}
		facts = append(facts, fact{kind.name, strings.Join(strings.Fields(out), ", ")})
	}
	return facts, nil
}

func (f *Factory) mayLeave(ctx context.Context, commit string) error {
	t := f.tree()
	held, err := t.heldBack(ctx, commit)
	if err != nil {
		return err
	}
	for _, ref := range held {
		parts := strings.Split(ref, "/")
		if of := parts[len(parts)-1]; !t.within(ctx, of, place{id: parts[3]}.remoteTip()) {
			return fmt.Errorf("commit %.12s cannot be tried: commit %s in its history was held back before a push", commit, of)
		}
	}
	list, err := t.git(ctx, "for-each-ref", "--format=%(refname:lstrip=3)", "--contains="+commit, "refs/heads/satelle/")
	if err != nil {
		return err
	}
	for _, id := range strings.Fields(list) {
		_, judged, err := t.judged(ctx, id)
		if err != nil {
			return err
		}
		if judged == "" {
			continue
		}
		p := place{id: id}
		if adds, err := t.adds(ctx, commit, judged, p.at(), p.remoteTip()); err != nil {
			return err
		} else if adds {
			return fmt.Errorf("commit %.12s cannot be tried: it is work of %s that no gate has judged before the push", commit, id)
		}
	}
	return nil
}

func (f *Factory) secretsBeforePush(a engine.Action) (secrets []string) {
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		set := applied.Sets[a.Version]
		if a.Gate != "" || set == nil {
			return
		}
		for _, name := range set.Workflows[a.Workflow].Steps[a.Step].BeforePush {
			for _, secret := range set.Gates[name].Secrets {
				if !slices.Contains(secrets, secret) {
					secrets = append(secrets, secret)
				}
			}
		}
	})
	return secrets
}

func (p place) before(ctx context.Context) (engine.Revision, error) {
	stays, _, err := p.staysHere(ctx, p.commit(ctx, "HEAD"), "")
	if err != nil || !stays {
		return engine.Revision{}, err
	}
	_, judged, err := p.judged(ctx, p.id)
	base := p.ref(ctx, p.base())
	return engine.Revision{ID: cmp.Or(judged, base), Base: base}, err
}
