package factory

import (
	"context"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func (r Repository) ExportNewest(ctx context.Context, id, to string) error {
	remote, _ := r.Remote(ctx)
	commit, err := r.newestCommit(ctx, remote, "refs/satelle/talk/"+id)
	if err != nil {
		return err
	}
	return r.Tree().Export(ctx, commit, to)
}

func (r Repository) newestCommit(ctx context.Context, remote, ref string) (string, error) {
	at := "refs/heads/" + r.Branch
	if remote != "" {
		at = ref
		defer r.Tree().Git(context.WithoutCancel(ctx), "update-ref", "-d", at)
		if err := r.Latest(ctx, remote, at); err != nil {
			return "", err
		}
	}
	return r.Tree().Line(ctx, "rev-parse", "--verify", at+"^{commit}")
}

func (f *Factory) talkOnThePage(a cloud.Act, by engine.Actor) error {
	if by.Kind != ledger.KindPerson {
		return engine.Refusal("a talk about a request goes on only on its page")
	}
	switch a.What {
	case cloud.ActTalk:
		return f.Book.Say(a.About, Veil(a.Reason), by)
	case cloud.ActRaise:
		return f.Book.RaiseDraft(a.About, a.To, a.For, by)
	}
	if a.Story == nil {
		return engine.Refusal("this act holds no words for a story in the drafts")
	}
	return f.Book.WordDraft(a.About, a.To, a.For, Veil(a.Story.Title), Veil(a.Story.Text), by)
}
