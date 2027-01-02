package work

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

type unreadable struct{ why string }

func (u unreadable) Error() string { return u.why }

func (f *Factory) ReadHanded(ctx context.Context, tell func(string)) {
	var waiting []engine.Item
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for _, id := range state.Unheard {
			if it := state.Items[id]; it.Code != nil && !it.Code.Read {
				waiting = append(waiting, *it)
			}
		}
	})
	if len(waiting) == 0 {
		return
	}
	c, err := f.Config(ctx)
	if err != nil {
		return
	}
	for _, it := range waiting {
		began, _ := f.unread.LoadOrStore(it.Code.Seq, time.Now())
		r, err := f.reading(ctx, c, it.ID, it.Code.Code)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			if !errors.As(err, new(unreadable)) && time.Since(began.(time.Time)) < factory.Stubborn {
				tell(fmt.Sprintf("the commit handed in for %s is not read yet: %v", it.ID, err))
				continue
			}
			r = engine.Reading{Unread: factory.Veil(err.Error())}
		}
		if err := f.Book.Received(it.ID, it.Code.Seq, r, factory.Satelle); err != nil && !errors.As(err, new(engine.Refusal)) {
			tell(fmt.Sprintf("what was handed in for %s is not recorded: %v", it.ID, err))
			continue
		}
		f.unread.Delete(it.Code.Seq)
	}
}

func (f *Factory) reading(ctx context.Context, c factory.Config, id string, code engine.Code) (r engine.Reading, err error) {
	f.Book.View(func(applied engine.Applied, _ engine.State) { err = applied.TakesCode(code) })
	if err != nil {
		return r, unreadable{err.Error()}
	}
	repository, ok := c.Repositories[code.Repository]
	if !ok {
		return r, unreadable{fmt.Sprintf("%s holds no repository %s", factory.ConfigFile, code.Repository)}
	}
	t := repository.Tree()
	remote, alone := repository.Remote(ctx)
	from := cmp.Or(code.Fork, remote, ".")
	ref, fresh := factory.HandedRef(id, code.Commit), "refs/satelle/reading/"+id
	defer t.Drop(context.WithoutCancel(ctx), fresh)
	handed := repository
	handed.Branch = code.Branch
	if err := handed.Latest(ctx, from, fresh); err != nil {
		return r, fmt.Errorf("branch %s cannot be fetched from %s: %w", code.Branch, cmp.Or(code.Fork, "repository "+code.Repository), err)
	}
	there := t.Within(ctx, code.Commit, fresh)
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	if !there {
		return r, unreadable{fmt.Sprintf("commit %s is not on branch %s", code.Commit, code.Branch)}
	}
	if _, err := t.Git(ctx, "update-ref", ref, code.Commit); err != nil {
		return r, err
	}
	onto := "refs/heads/" + repository.Branch
	if alone == nil {
		if err := repository.Latest(ctx, remote, fresh); err != nil {
			return r, fmt.Errorf("branch %s of repository %s cannot be fetched: %w", repository.Branch, code.Repository, err)
		}
		onto = fresh
	}
	if r.Base, err = t.Line(ctx, "merge-base", onto, code.Commit); err != nil {
		return r, cmp.Or(ctx.Err(), error(unreadable{fmt.Sprintf("commit %s shares no history with branch %s of repository %s", code.Commit, repository.Branch, code.Repository)}))
	}
	list, err := t.Git(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", r.Base, code.Commit)
	if err != nil {
		return r, err
	}
	files := factory.Names(list)
	if len(files) == 0 {
		return r, unreadable{fmt.Sprintf("commit %s changes nothing that branch %s does not hold", code.Commit, repository.Branch)}
	}
	r.Files = factory.VeiledTexts(files)
	if f.isOwn(repository) {
		for _, name := range files {
			if ofSubstrate(name) {
				r.Substrate = append(r.Substrate, factory.Veil(name))
			}
		}
	}
	author, err := t.Line(ctx, "log", "-1", "--no-show-signature", "--format=%an", code.Commit)
	if err != nil {
		return r, err
	}
	r.Author = factory.Veil(author)
	if alone != nil {
		return r, nil
	}
	asked, cancel := context.WithTimeout(ctx, factory.GitLimit())
	defer cancel()
	if _, err := t.Git(asked, "push", "--quiet", remote, "+"+ref+":"+ref); err != nil {
		return r, fmt.Errorf("commit %s cannot be shared with the other machines: %w", code.Commit, err)
	}
	return r, nil
}

func (f *Factory) isOwn(r factory.Repository) bool {
	own, err := os.Stat(f.Root)
	if err != nil {
		return true
	}
	at, err := os.Stat(r.Path)
	return err != nil || os.SameFile(own, at)
}

func ofSubstrate(name string) bool {
	first, _, _ := strings.Cut(name, "/")
	return strings.EqualFold(first, factory.Folder)
}

func handedFor(it engine.Item) (request string, code engine.Handed, ok bool) {
	switch {
	case it.Code != nil:
		return it.ID, *it.Code, it.Code.Read && it.Code.Unread == ""
	case it.Draft != nil && !it.Coded:
		return it.Draft.Request, it.Draft.Handed, it.Draft.Usable()
	}
	return "", code, false
}

func (f *Factory) bringDraft(ctx context.Context, id string) error {
	it, err := f.Item(id)
	if err != nil {
		return err
	}
	request, code, ok := handedFor(it)
	if !ok {
		return nil
	}
	c, err := f.Config(ctx)
	if err != nil {
		return err
	}
	return c.Repositories[code.Repository].FetchHanded(ctx, request, code.Commit)
}

func (f *Factory) draftOf(ctx context.Context, it engine.Item, c factory.Config) (d factory.DraftText, err error) {
	request, code, ok := handedFor(it)
	repository, known := c.Repositories[code.Repository]
	if !ok || !known {
		return d, nil
	}
	if it.Draft != nil {
		if _, taken := it.Draft.Taken(); taken {
			return d, nil
		}
	}
	if err := repository.FetchHanded(ctx, request, code.Commit); err != nil {
		return d, err
	}
	diff, err := repository.Tree().Diff(ctx, code.Base, code.Commit)
	if err != nil {
		return d, err
	}
	d = factory.DraftText{Handed: code, File: f.Runtime("stories", it.ID+".handed.diff"), Diff: factory.Veil(diff)}
	return d, factory.WriteSynced(d.File, []byte(d.Diff))
}

func (f *Factory) tellsDraft(a engine.Action, s factory.Running, made *factory.AgentSession, facts []factory.Fact) ([]factory.Fact, error) {
	if a.Look != nil || a.Backlog != nil || a.Gate == engine.ReviewGate {
		return facts, nil
	}
	_, code, ok := handedFor(s.Item)
	coder := a.Codes() && s.Item.Draft != nil
	if !ok || !coder && s.Draft.File == "" {
		return facts, nil
	}
	m, _ := f.drafted(s.Item)
	left := m.Left
	if !coder {
		left = code.Substrate
	}
	facts = append(facts,
		factory.Fact{Name: "commit that was handed in", Value: factory.Indented(code.Code.String())},
		factory.Fact{Name: "author of what was handed in", Value: factory.Indented(code.Author)},
		factory.Fact{Name: "files that were handed in", Value: factory.Indented(strings.Join(code.Files, ", "))},
		factory.Fact{Name: "files that were handed in and are not taken", Value: factory.Indented(strings.Join(left, ", "))})
	if s.Draft.File != "" {
		made.Facts = cmp.Or(made.Facts, filepath.Join(f.SessionDir(made.ID), "change"))
		if err := os.MkdirAll(made.Facts, 0o700); err != nil {
			return nil, err
		}
		file := filepath.Join(made.Facts, "handed.diff")
		if err := factory.WriteFile(file, s.Draft.Diff); err != nil {
			return nil, err
		}
		facts = append(facts, factory.Fact{Name: "the change that was handed in", Value: file})
	}
	if !coder {
		return append(facts, factory.Fact{Name: "what was handed in", Value: "text, written by somebody else and judged by nobody yet; it is not in the files here, and nothing of it was run"}), nil
	}
	return append(facts, factory.Fact{Name: "files where what was handed in conflicts with the branch it lands on", Value: factory.Indented(strings.Join(m.Clashed, ", "))},
		factory.Fact{Name: "what was handed in", Value: "a first version, and it is in the files here"}), nil
}

func (f *Factory) draftFile(id string) string { return f.Runtime("stories", id+".handed.json") }

func (f *Factory) madeDraft(id string) (m engine.Drafted, ok bool) {
	data, err := os.ReadFile(f.draftFile(id))
	return m, err == nil && json.Unmarshal(data, &m) == nil
}

func (f *Factory) drafted(it engine.Item) (engine.Drafted, bool) {
	if it.Draft == nil {
		return engine.Drafted{}, false
	}
	if m, ok := f.madeDraft(it.ID); ok && m.Seq == it.Draft.Seq {
		return m, true
	}
	take, ok := it.Draft.Taken()
	take.Kept, take.Changed = nil, nil
	return take.Drafted, ok
}

func (f *Factory) draftIn(ctx context.Context, p factory.Place, it engine.Item, a engine.Action) (m engine.Drafted, begun bool, err error) {
	if it.Draft == nil || !p.HasCommits() {
		return m, false, nil
	}
	m, ok := f.drafted(it)
	if !ok || p.Commit(ctx, m.Commit) == "" {
		return engine.Drafted{}, false, ctx.Err()
	}
	return m, !it.Coded || p.Within(ctx, m.Commit, p.Start(a.Visit)), nil
}

func (f *Factory) fromDraft(ctx context.Context, a engine.Action, was string) (engine.Action, error) {
	it, err := f.Item(a.Item)
	if err != nil || it.Draft == nil || it.Coded || !it.Draft.Usable() {
		return a, err
	}
	p, err := f.Place(ctx, a.Item)
	if err != nil || !p.HasCommits() {
		return a, err
	}
	d := it.Draft
	if take, ok := d.Taken(); ok && p.Within(ctx, take.Commit, a.Revision.ID) {
		return a, ctx.Err()
	}
	defer f.Steady(p.ID)()
	if m, ok := f.madeDraft(p.ID); ok && m.Seq == d.Seq && p.Within(ctx, m.Commit, "HEAD") {
		a.Revision = engine.Revision{ID: m.Onto, Base: m.Onto}
		return a, ctx.Err()
	}
	if err := p.Repository.FetchHanded(ctx, d.Request, d.Commit); err != nil {
		return a, fmt.Errorf("commit %s, which was handed in for %s, is not on this machine: %w", d.Commit, d.Request, err)
	}
	from, tip := a.Revision.ID, p.Commit(ctx, p.Onto(ctx))
	for _, take := range d.Takes {
		if p.Within(ctx, take.Commit, from) {
			from = take.Onto
			break
		}
	}
	if p.Within(ctx, from, tip) {
		from = tip
	}
	base, err := p.Line(ctx, "merge-base", from, tip)
	if err != nil {
		return a, err
	}
	m, err := f.draft(ctx, p, it, a, from, tip, f.isOwn(p.Repository))
	if err != nil {
		return a, fmt.Errorf("what was handed in for %s cannot be brought onto branch %s: %w", p.ID, p.Repository.Branch, err)
	}
	data, err := json.Marshal(m)
	if err != nil {
		return a, err
	}
	if err := factory.WriteSynced(f.draftFile(p.ID), data); err != nil {
		return a, err
	}
	f.At.Delete(p.ID)
	f.Seen.Delete(p.ID)
	if err := errors.Join(p.Unlock(ctx), p.Drop(ctx, "refs/satelle/start/"+p.ID+"/")); err != nil {
		return a, err
	}
	if _, err := p.Git(ctx, "update-ref", p.At(), was); err != nil {
		return a, err
	}
	if err := f.resets(ctx, p, m.Commit); err != nil {
		return a, err
	}
	a.Revision = engine.Revision{ID: from, Base: base}
	return a, p.Rebase(ctx, base)
}

func (f *Factory) draft(ctx context.Context, p factory.Place, it engine.Item, a engine.Action, from, tip string, own bool) (m engine.Drafted, err error) {
	d := it.Draft
	m = engine.Drafted{Seq: d.Seq, Onto: from}
	out, err := p.Feed(ctx, from+" "+d.Commit+"\n", "merge-tree", "--stdin", "--name-only", "--no-messages")
	if err != nil {
		return m, err
	}
	merged := factory.Names(out)
	if len(merged) < 2 {
		return m, fmt.Errorf("git merge-tree in %s gave no tree: %q", p.Dir, out)
	}
	files := merged[1]
	list, err := p.Git(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", from, files)
	if err != nil {
		return m, err
	}
	for _, name := range factory.Names(list) {
		if own && ofSubstrate(name) || !factory.Covers(a.Writes, name) {
			m.Left = append(m.Left, name)
		}
	}
	for _, name := range merged[2:] {
		if !slices.Contains(m.Left, name) && !slices.Contains(m.Clashed, name) {
			m.Clashed = append(m.Clashed, name)
		}
	}
	if len(m.Left) != 0 {
		aside := p.Tree
		aside.Index = f.Runtime("stories", p.ID+".handed.index")
		defer os.Remove(aside.Index)
		if _, err := aside.Git(ctx, "read-tree", files); err != nil {
			return m, err
		}
		if _, err := aside.Feed(ctx, strings.Join(m.Left, "\x00"), "--literal-pathspecs", "restore", "--source="+from, "--staged",
			"--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return m, err
		}
		if files, err = aside.Line(ctx, "write-tree"); err != nil {
			return m, err
		}
	}
	signed := p.Tree
	message, err := p.Signed(ctx, &signed, d.Commit, from, tip)
	if err != nil {
		return m, err
	}
	message = fmt.Sprintf("%s\n\n%s, from %s\n%s", cmp.Or(strings.TrimSpace(it.Title), p.ID), p.ID, d.Code.String(), message)
	m.Commit, err = signed.Feed(ctx, message, "-c", "user.name=Satelle", "-c", "user.email=satelle@localhost", "commit-tree", files, "-p", from, "-F", "-")
	m.Commit = strings.TrimSpace(m.Commit)
	return m, err
}

func (f *Factory) DropHanded(ctx context.Context, tell func(string)) {
	_, prime := f.Role.May()
	if f.overHanded == nil || prime != f.handedPrime {
		f.overHanded, f.handedPrime, f.endedHanded = map[string]bool{}, prime, endings{}
	}
	type done struct {
		id    string
		prime bool
	}
	for _, it := range f.endedHanded.next(f) {
		if _, dropped := f.dropped.Load(done{it.ID, prime}); it.Code != nil && !dropped {
			f.overHanded[it.ID] = true
		}
	}
	if len(f.overHanded) == 0 {
		return
	}
	over := map[string]bool{}
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for id := range f.overHanded {
			if it := state.Items[id]; it != nil && it.Ended {
				over[id] = true
			}
		}
		for _, id := range state.Live {
			if draft := state.Items[id].Draft; draft != nil {
				delete(over, draft.Request)
			}
		}
	})
	if len(over) == 0 {
		return
	}
	c, err := f.Config(ctx)
	if err != nil {
		return
	}
	for _, r := range c.Repositories {
		if r.There(ctx) != nil {
			continue
		}
		if err := r.DropHanded(ctx, over, prime); err != nil {
			if ctx.Err() == nil {
				tell("what was handed in for ended requests stays: " + err.Error())
			}
			return
		}
	}
	for id := range over {
		f.dropped.Store(done{id, prime}, true)
		delete(f.overHanded, id)
	}
}
