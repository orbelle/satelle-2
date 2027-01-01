package factory

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	JudgedRefs   = "refs/satelle/judged/"
	StoppedRefs  = "refs/satelle/stopped/"
	UnjudgedRefs = "refs/satelle/unjudged/"
)

func RefName(names ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(names, "\n")))
	return hex.EncodeToString(sum[:6])
}

func (t Tree) Judged(ctx context.Context, id string) (step, commit string, err error) {
	out, err := t.Line(ctx, "for-each-ref", "--count=1", "--format=%(refname:lstrip=4) %(objectname)", JudgedRefs+id+"/")
	step, commit, _ = strings.Cut(out, " ")
	return step, commit, err
}

func (t Tree) MarksJudged(ctx context.Context, id, step, commit string) error {
	if err := t.Drop(ctx, JudgedRefs+id+"/"); err != nil || commit == "" {
		return err
	}
	_, err := t.Git(ctx, "update-ref", JudgedRefs+id+"/"+RefName(step), commit)
	return err
}

func (t Tree) there(ctx context.Context, names []string) (commits []string) {
	for _, name := range names {
		if name == "" {
			continue
		}
		if id := t.Commit(ctx, name); id != "" {
			commits = append(commits, id)
		}
	}
	return commits
}

func (t Tree) Adds(ctx context.Context, commit string, known ...string) (bool, error) {
	out, err := t.Line(ctx, append([]string{"rev-list", "--max-count=1", commit, "--not"}, t.there(ctx, known)...)...)
	return out != "", err
}

func (t Tree) HeldBack(ctx context.Context, commit string, known ...string) ([]string, error) {
	find := func(more ...string) ([]string, error) {
		out, err := t.Git(ctx, append(append([]string{"for-each-ref", "--format=%(refname)", "--merged=" + commit}, more...), StoppedRefs, UnjudgedRefs)...)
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

func (p Place) Held(ctx context.Context, revision string, known ...string) ([]string, error) {
	if p.HasCommits() {
		return p.HeldBack(ctx, revision, known...)
	}
	out, err := p.Git(ctx, "for-each-ref", "--format=%(refname)", StoppedRefs+p.ID+"/*/"+revision, UnjudgedRefs+p.ID+"/*/"+revision)
	return strings.Fields(out), err
}

func (p Place) Stands(ctx context.Context) (string, error) {
	if !p.HasCommits() {
		return p.Files(ctx)
	}
	return p.Commit(ctx, "HEAD"), ctx.Err()
}

func (p Place) Kind() string {
	if p.HasCommits() {
		return "commit"
	}
	return "the tree of files"
}

func (p Place) StaysHere(ctx context.Context, head, to string) (stays bool, step string, err error) {
	if head == "" || head == to {
		return false, "", ctx.Err()
	}
	known := []string{to, p.At(), p.RemoteTip()}
	step, judged, err := p.Judged(ctx, p.ID)
	if err != nil {
		return false, "", err
	}
	if !p.HasCommits() {
		if head == p.Ref(ctx, p.At()) {
			return false, "", ctx.Err()
		}
		if judged != "" && judged != head {
			return true, step, nil
		}
	} else if judged != "" && judged != head {
		if adds, err := p.Adds(ctx, head, append(known, judged)...); err != nil || adds {
			return adds, step, err
		}
	}
	held, err := p.Held(ctx, head, known...)
	return len(held) != 0, "", err
}

func (f *Factory) GatesBeforePush(a engine.Action) (gates []string) {
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		if set := applied.Sets[a.Version]; set != nil {
			gates = set.Workflows[a.Workflow].Steps[a.Step].BeforePush
		}
	})
	return gates
}

func (p Place) KeptHere(ctx context.Context) (facts []Fact, err error) {
	for _, kind := range []struct{ name, refs string }{
		{"commits that a gate stopped before the push, kept only on this machine", StoppedRefs},
		{"commits that no gate has judged before the push, kept only on this machine", UnjudgedRefs},
	} {
		out, err := p.Git(ctx, "for-each-ref", "--format=%(refname)", kind.refs+p.ID+"/")
		if err != nil {
			return nil, err
		}
		facts = append(facts, Fact{kind.name, strings.Join(strings.Fields(out), ", ")})
	}
	return facts, nil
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

func (p Place) Before(ctx context.Context) (engine.Revision, error) {
	stays, _, err := p.StaysHere(ctx, p.Commit(ctx, "HEAD"), "")
	if err != nil || !stays {
		return engine.Revision{}, err
	}
	_, judged, err := p.Judged(ctx, p.ID)
	base := p.Ref(ctx, p.Base())
	return engine.Revision{ID: cmp.Or(judged, base), Base: base}, err
}
