package factory

import (
	"cmp"
	"context"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
)

func (s Running) Offers(a engine.Action) bool {
	return len(a.Branches) != 0 && s.HasCommits() && len(s.Item.Revision.Paths) == 0
}

func (s Running) Choice(a engine.Action) []Fact {
	home := s.Repository.Preferred()
	return []Fact{
		{"default branch", home + ", which is preferred"},
		{"branches that may be chosen instead", strings.Join(a.Branches, ", ")},
		{"present branch", s.Repository.Branch},
		{"how to choose the branch", "name it in the answer as branch, or leave that empty to keep the present one; another than " + home + " needs its reason in branch_reason"},
	}
}

func (r Repository) FetchNew(ctx context.Context, remote, to string) (there bool, err error) {
	asked, cancel := context.WithTimeout(ctx, GitLimit())
	defer cancel()
	ref := "refs/heads/" + r.Branch
	list, err := r.Tree().Git(asked, "ls-remote", remote, ref)
	if err != nil || !strings.Contains(list, "\t"+ref+"\n") {
		return false, err
	}
	return true, r.Latest(ctx, remote, to)
}

func (p Place) On() string { return "refs/satelle/on/" + p.ID }

func (p Place) Follows(ctx context.Context) bool {
	ref, _ := p.Repository.Tree().Line(ctx, "symbolic-ref", "--quiet", p.On())
	return cmp.Or(strings.TrimPrefix(ref, "refs/heads/"), p.Repository.Preferred()) == p.Repository.Branch
}

func (p Place) Follow(ctx context.Context) error {
	args := []string{"symbolic-ref", p.On(), "refs/heads/" + p.Repository.Branch}
	if p.Repository.Branch == p.Repository.Preferred() {
		args = []string{"symbolic-ref", "--delete", p.On()}
	}
	_, err := p.Repository.Tree().Git(ctx, args...)
	return err
}

func (p Place) Crosses(ctx context.Context) error {
	if _, err := p.Git(ctx, "update-ref", p.RemoteTip(), p.Base()); err != nil {
		return err
	}
	return p.Follow(ctx)
}
