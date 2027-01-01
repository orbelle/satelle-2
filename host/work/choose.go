package work

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) Choose(ctx context.Context, s factory.Running, a engine.Action, r *engine.Report, began time.Time) error {
	b := r.Branch
	r.Branch = nil
	if b == nil || r.Verdict != engine.Passed || !s.Offers(a) {
		return nil
	}
	to, home := s.Repository, s.Repository.Preferred()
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
	if b.Name == s.Repository.Branch {
		r.Branch = b
		return nil
	}
	fresh := "refs/satelle/new/" + s.ID
	tip := ""
	if remote, alone := to.Remote(ctx); alone != nil {
		if tip = to.Tree().Commit(ctx, "refs/heads/"+b.Name); tip == "" {
			return refuse("repository " + s.Name + " has no such branch")
		}
	} else {
		there, err := to.FetchNew(ctx, remote, fresh)
		for ; err != nil; there, err = to.FetchNew(ctx, remote, fresh) {
			if ctx.Err() != nil || time.Since(began) >= factory.Stubborn {
				r.Lost = factory.Veil(fmt.Sprintf("it is not known whether branch %s exists, because the remote %s of repository %s does not answer: %v", b.Name, remote, s.Name, err))
				r.Verdict, r.Reason = engine.Cannot, r.Lost
				return nil
			}
			factory.Wait(ctx, factory.Again)
		}
		if !there {
			return refuse(fmt.Sprintf("the remote %s of repository %s has no such branch", remote, s.Name))
		}
		if tip = to.Tree().Commit(ctx, fresh); tip == "" {
			return cmp.Or(ctx.Err(), fmt.Errorf("branch %s of remote %s of repository %s is at no commit", b.Name, remote, s.Name))
		}
	}
	r.Branch, r.Now = b, &engine.Revision{ID: tip, Base: tip}
	return nil
}
