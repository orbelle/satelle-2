package factory

import (
	"context"
	"errors"
)

type GitFault string

func (g GitFault) Error() string { return string(g) }

type Stuck struct {
	Item       string
	Name       string
	Repository Repository
	why        string
	Sends      bool
	Try        func(context.Context) error
}

func newestOf(name string, r Repository) string {
	return "the newest commits of branch " + r.Branch + " of " + RepositoryOf(name)
}

func (f *Factory) Notes(ctx context.Context, need string, s Stuck, err error) {
	if ctx.Err() != nil {
		return
	}
	f.Able.Mu.Lock()
	defer f.Able.Mu.Unlock()
	if !errors.As(err, new(GitFault)) {
		delete(f.Able.Stuck, need)
		return
	}
	if f.Able.Stuck == nil {
		f.Able.Stuck = map[string]Stuck{}
	}
	s.why = Veil(err.Error())
	f.Able.Stuck[need] = s
}

func (f *Factory) NotesNewest(ctx context.Context, item, name string, r Repository, err error) {
	if r.Branch == r.Preferred() {
		item = ""
	}
	f.Notes(ctx, newestOf(name, r), Stuck{Item: item, Name: name, Repository: r, Try: func(ctx context.Context) error {
		remote, err := r.Remote(ctx)
		if err != nil {
			return err
		}
		return r.Latest(ctx, remote, "refs/satelle/asked/"+name)
	}}, err)
}
