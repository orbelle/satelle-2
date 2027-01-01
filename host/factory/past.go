package factory

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const standsAt = "refs/satelle/stands"

type stood struct {
	changes map[string]string
	merges  map[[2]string]bool
	waits   map[string][]uint64
	tip     string
	head    string
}

type brought struct {
	id, author, subject string
	parents             []string
	at                  int64
}

type history struct {
	commits []brought
	at      map[string]int
}

func (r Repository) stands(ctx context.Context) (string, error) {
	branch := "refs/heads/" + r.Branch
	remote, none := r.Remote(ctx)
	if none != nil {
		if remotes, err := r.Tree().Line(ctx, "remote"); err != nil || remotes != "" {
			return "", errors.Join(err, none)
		}
	} else {
		branch = standsAt
		if err := r.Latest(ctx, remote, branch); err != nil {
			return "", err
		}
	}
	tip := r.Tree().Commit(ctx, branch)
	if tip == "" {
		return "", fmt.Errorf("%s has no branch %s", r.Path, r.Branch)
	}
	return tip, nil
}

func (t Tree) history(ctx context.Context, tip string) (h history, err error) {
	out, err := t.Git(ctx, "log", "--topo-order", "--no-show-signature", "--encoding=UTF-8", "-z", "--format=tformat:%H%x00%P%x00%ct%x00%an%x00%s", tip)
	if err != nil {
		return h, err
	}
	h.at = map[string]int{}
	for of := range slices.Chunk(strings.Split(strings.TrimSuffix(out, "\x00"), "\x00"), 5) {
		if len(of) != 5 {
			return h, fmt.Errorf("git log in %s ended within a commit", t.Dir)
		}
		at, err := strconv.ParseInt(of[2], 10, 64)
		if err != nil {
			return h, err
		}
		h.at[of[0]] = len(h.commits)
		h.commits = append(h.commits, brought{id: of[0], parents: strings.Fields(of[1]), at: at, author: of[3], subject: of[4]})
	}
	return h, nil
}

func (h history) holds(id string) bool {
	_, ok := h.at[id]
	return ok
}

func (h history) since(base, id string) (found []string) {
	const reached, before = 1, 2
	marks := map[int]int{}
	open, first := 0, len(h.commits)
	mark := func(id string, as int) {
		i, ok := h.at[id]
		if !ok {
			return
		}
		was := marks[i]
		marks[i] = was | as
		if was == 0 && as == reached {
			open++
		} else if was == reached && as != reached {
			open--
		}
		first = min(first, i)
	}
	mark(id, reached)
	mark(base, before)
	for i := first; open != 0; i++ {
		as := marks[i]
		if as == 0 {
			continue
		}
		if as == reached {
			open--
			found = append(found, h.commits[i].id)
		}
		for _, parent := range h.commits[i].parents {
			mark(parent, as)
		}
	}
	slices.Reverse(found)
	return found
}

func (h history) counted(l engine.Landings) (ids []string) {
	after := map[string]bool{}
	if h.holds(l.Base) {
		for _, id := range h.since(l.Base, h.commits[0].id) {
			after[id] = true
		}
	}
	for _, c := range slices.Backward(h.commits) {
		if after[c.id] || c.at > l.Since.Unix() {
			ids = append(ids, c.id)
		}
	}
	return ids
}

func (s *stood) change(ctx context.Context, t Tree, c brought) (string, error) {
	if len(c.parents) == 0 {
		return "", nil
	}
	if change, ok := s.changes[c.id]; ok {
		return change, nil
	}
	change, err := t.change(ctx, c.parents[0], c.id)
	if err == nil {
		s.changes[c.id] = change
	}
	return change, err
}

func (s *stood) merged(ctx context.Context, t Tree, c brought, revision string) (bool, error) {
	if change, err := s.change(ctx, t, c); err != nil || change == "" {
		return false, err
	}
	pair := [2]string{c.id, revision}
	if fits, ok := s.merges[pair]; ok {
		return fits, nil
	}
	if t.Commit(ctx, revision) == "" {
		return false, ctx.Err()
	}
	out, err := t.Feed(ctx, c.parents[0]+" "+revision+"\n", "merge-tree", "--stdin", "--name-only", "--no-messages")
	if err != nil {
		return false, err
	}
	of := Names(out)
	s.merges[pair] = len(of) > 1 && of[0] == "1" && of[1] == t.Ref(ctx, c.id+"^{tree}")
	return s.merges[pair], ctx.Err()
}

func (h history) newest(item engine.Brings) (last engine.Revision, ok bool) {
	for _, r := range slices.Backward(item.Revisions) {
		if h.holds(r.ID) && r.ID != r.Base && (r.Base != "" || r.Change != "") {
			return r, true
		}
	}
	return last, false
}

type owners struct {
	history
	owned map[string]bool
	lasts map[string]string
}

func (o owners) takes(item engine.Brings) {
	last, ok := o.newest(item)
	if !ok {
		return
	}
	o.lasts[last.ID] = last.Change
	for _, r := range item.Revisions {
		switch {
		case !o.holds(r.ID) || len(o.since(last.ID, r.ID)) != 0:
		case o.holds(r.Base):
			for _, id := range o.since(r.Base, r.ID) {
				o.owned[id] = true
			}
		case r.Change != "":
			o.owned[r.ID] = true
		}
	}
}

func (o owners) free(commits []string) []string {
	return slices.DeleteFunc(slices.Clone(commits), func(id string) bool { return o.owned[id] })
}

func (s *stood) left(ctx context.Context, t Tree, h history, items []engine.Brings, commits []string) ([]string, error) {
	o := owners{h, map[string]bool{}, map[string]string{}}
	var apart []engine.Brings
	for _, item := range items {
		if last := item.Last(); h.holds(last.ID) || last.Change == "" {
			o.takes(item)
		} else {
			apart = append(apart, item)
		}
	}
	after := map[string][]string{}
	for _, item := range apart {
		last := item.Last()
		all := h.since(last.Base, h.commits[0].id)
		found := false
		for _, id := range all {
			change, err := s.change(ctx, t, h.commits[h.at[id]])
			if err != nil {
				return nil, err
			}
			if found = change == last.Change; found {
				o.owned[id] = true
				break
			}
		}
		if !found {
			after[last.ID] = all
		}
	}
	for _, item := range apart {
		last := item.Last()
		all, unlike := after[last.ID]
		if !unlike {
			continue
		}
		found := false
		for _, id := range o.free(commits) {
			if !slices.Contains(all, id) {
				continue
			}
			fits, err := s.merged(ctx, t, h.commits[h.at[id]], last.ID)
			if err != nil {
				return nil, err
			}
			if found = fits; found {
				o.owned[id] = true
				break
			}
		}
		if found {
			delete(after, last.ID)
		} else {
			o.takes(item)
		}
	}
	for _, id := range o.free(commits) {
		c := h.commits[h.at[id]]
		for _, parent := range c.parents[min(1, len(c.parents)):] {
			brings, ok := o.lasts[parent]
			if !ok || brings == "" {
				continue
			}
			change, err := s.change(ctx, t, c)
			fits := change == brings
			if err == nil && !fits {
				fits, err = s.merged(ctx, t, c, parent)
			}
			if err != nil {
				return nil, err
			}
			o.owned[id] = o.owned[id] || fits
		}
	}
	return o.free(commits), nil
}

func (f *Factory) Compare(ctx context.Context, tell func(string)) error {
	c, err := f.Config(ctx)
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		if err := f.compareWith(ctx, name, c.Repositories[name]); err != nil && ctx.Err() == nil {
			tell(fmt.Sprintf("what reached branch %s of repository %s is not known, and it is looked at again: %v", c.Repositories[name].Branch, name, err))
		}
	}
	return ctx.Err()
}

func (f *Factory) compareWith(ctx context.Context, name string, r Repository) error {
	var l engine.Landings
	var strays []engine.Stray
	head := ""
	look := func() error {
		err := f.Book.Follow()
		_, head = f.Book.Head()
		f.Book.View(func(_ engine.Applied, state engine.State) { l, strays = state.Landings(name), state.Strays() })
		return err
	}
	if err := look(); err != nil || l.Since.IsZero() {
		return err
	}
	tip, err := r.stands(ctx)
	f.NotesNewest(ctx, "", name, r, err)
	if err != nil {
		return err
	}
	if err := look(); err != nil {
		return err
	}
	if s := f.stood[name]; s != nil && s.tip == tip && s.head == head {
		return nil
	}
	t := r.Tree()
	h, err := t.history(ctx, tip)
	if err != nil {
		return err
	}
	if f.stood == nil {
		f.stood = map[string]*stood{}
	}
	s := f.stood[name]
	if s == nil {
		s = &stood{changes: map[string]string{}, merges: map[[2]string]bool{}, waits: map[string][]uint64{}}
		f.stood[name] = s
	}
	known := map[string]bool{}
	for _, stray := range strays {
		known[stray.Commit] = known[stray.Commit] || stray.Repository == name
	}
	commits := slices.DeleteFunc(h.counted(l), func(id string) bool { return known[id] })
	if commits, err = s.left(ctx, t, h, l.Landed, commits); err != nil {
		return err
	}
	waits := map[string][]uint64{}
	for _, id := range commits {
		first, ok := s.waits[id]
		if !ok {
			first = l.Commands
		}
		waits[id] = first
	}
	s.waits = waits
	if commits, err = s.left(ctx, t, h, l.Underway, commits); err != nil {
		return err
	}
	var past []engine.Past
	for _, id := range commits {
		if slices.ContainsFunc(s.waits[id], func(event uint64) bool { return slices.Contains(l.Commands, event) }) {
			continue
		}
		c := h.commits[h.at[id]]
		past = append(past, engine.Past{Repository: name, Branch: r.Branch, Commit: id, Author: Short(c.author), At: time.Unix(c.at, 0).UTC(), Subject: Short(c.subject)})
	}
	if _, may := f.Role.May(); !may {
		return nil
	}
	if len(past) == 0 {
		s.tip, s.head = tip, head
		return nil
	}
	return f.Book.Strayed(past, Satelle)
}
