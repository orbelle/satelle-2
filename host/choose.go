package host

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

func (s setting) offers(a engine.Action) bool {
	return len(a.Branches) != 0 && s.hasCommits() && len(s.item.Revision.Paths) == 0
}

func (s setting) choice(a engine.Action) []fact {
	home := s.repository.preferred()
	return []fact{
		{"default branch", home + ", which is preferred"},
		{"branches that may be chosen instead", strings.Join(a.Branches, ", ")},
		{"present branch", s.repository.Branch},
		{"how to choose the branch", "name it in the answer as branch, or leave that empty to keep the present one; another than " + home + " needs its reason in branch_reason"},
	}
}

func (r Repository) fetchNew(ctx context.Context, remote, to string) (there bool, err error) {
	asked, cancel := context.WithTimeout(ctx, trying)
	defer cancel()
	ref := "refs/heads/" + r.Branch
	list, err := r.tree().git(asked, "ls-remote", remote, ref)
	if err != nil || !strings.Contains(list, "\t"+ref+"\n") {
		return false, err
	}
	return true, r.latest(ctx, remote, to)
}

func (f *Factory) choose(ctx context.Context, s setting, a engine.Action, r *engine.Report, began time.Time) error {
	b := r.Branch
	r.Branch = nil
	if b == nil || r.Verdict != engine.Passed || !s.offers(a) {
		return nil
	}
	to, home := s.repository, s.repository.preferred()
	to.Branch, b.Default = b.Name, b.Name == home
	refuse := func(why string) error {
		b.Refused = true
		r.Verdict, r.Branch = engine.Failed, b
		r.Reason = fmt.Sprintf("branch %q is refused: %s; the default is %s, which is preferred, and with a reason these may be chosen: %s",
			b.Name, why, home, strings.Join(a.Branches, ", "))
		return nil
	}
	switch {
	case !b.Default && !a.Allows(b.Name):
		return refuse("the workflow does not allow it")
	case !b.Default && b.Reason == "":
		return refuse("no reason is given for it")
	}
	if b.Name == s.repository.Branch {
		r.Branch = b
		return nil
	}
	fresh := "refs/satelle/new/" + s.id
	tip, set := "", ""
	if remote, alone := to.remote(ctx); alone != nil {
		if tip = to.tree().commit(ctx, "refs/heads/"+b.Name); tip == "" {
			return refuse("repository " + s.name + " has no such branch")
		}
	} else {
		there, err := to.fetchNew(ctx, remote, fresh)
		for ; err != nil; there, err = to.fetchNew(ctx, remote, fresh) {
			if ctx.Err() != nil || time.Since(began) >= stubborn {
				r.Lost = veil(fmt.Sprintf("it is not known whether branch %s exists, because the remote %s of repository %s does not answer: %v", b.Name, remote, s.name, err))
				r.Verdict, r.Reason = engine.Cannot, r.Lost
				return nil
			}
			wait(ctx, again)
		}
		if !there {
			return refuse(fmt.Sprintf("the remote %s of repository %s has no such branch", remote, s.name))
		}
		tip, set = to.tree().commit(ctx, fresh), "delete "+fresh+"\n"
	}
	it, err := f.item(a.Item)
	if err != nil {
		return err
	}
	defer f.steady(s.id)()
	r.Branch = b
	return f.startsAt(ctx, s.place, tip, it.Revision.ID, fmt.Sprintf("update %s %s\n%s", s.remoteTip(), tip, set))
}
