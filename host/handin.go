package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const handedRefs = "refs/satelle/handed/"

func handedRef(request, commit string) string { return handedRefs + request + "/" + commit }

type unreadable struct{ why string }

func (u unreadable) Error() string { return u.why }

func (f *Factory) readHanded(ctx context.Context, tell func(string)) {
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
			if !errors.As(err, new(unreadable)) && time.Since(began.(time.Time)) < stubborn {
				tell(fmt.Sprintf("the commit handed in for %s is not read yet: %v", it.ID, err))
				continue
			}
			r = engine.Reading{Unread: veil(err.Error())}
		}
		if err := f.Book.Received(it.ID, it.Code.Seq, r, satelle); err != nil && !errors.As(err, new(engine.Refusal)) {
			tell(fmt.Sprintf("what was handed in for %s is not recorded: %v", it.ID, err))
			continue
		}
		f.unread.Delete(it.Code.Seq)
	}
}

func (f *Factory) reading(ctx context.Context, c Config, id string, code engine.Code) (r engine.Reading, err error) {
	f.Book.View(func(applied engine.Applied, _ engine.State) { err = applied.TakesCode(code) })
	if err != nil {
		return r, unreadable{err.Error()}
	}
	repository, ok := c.Repositories[code.Repository]
	if !ok {
		return r, unreadable{fmt.Sprintf("%s holds no repository %s", configFile, code.Repository)}
	}
	t := repository.tree()
	remote, alone := repository.remote(ctx)
	from := cmp.Or(code.Fork, remote, ".")
	ref, fresh := handedRef(id, code.Commit), "refs/satelle/reading/"+id
	defer t.drop(context.WithoutCancel(ctx), fresh)
	handed := repository
	handed.Branch = code.Branch
	if err := handed.latest(ctx, from, fresh); err != nil {
		return r, fmt.Errorf("branch %s cannot be fetched from %s: %w", code.Branch, cmp.Or(code.Fork, "repository "+code.Repository), err)
	}
	there := t.within(ctx, code.Commit, fresh)
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	if !there {
		return r, unreadable{fmt.Sprintf("commit %s is not on branch %s", code.Commit, code.Branch)}
	}
	if _, err := t.git(ctx, "update-ref", ref, code.Commit); err != nil {
		return r, err
	}
	onto := "refs/heads/" + repository.Branch
	if alone == nil {
		if err := repository.latest(ctx, remote, fresh); err != nil {
			return r, fmt.Errorf("branch %s of repository %s cannot be fetched: %w", repository.Branch, code.Repository, err)
		}
		onto = fresh
	}
	if r.Base, err = t.line(ctx, "merge-base", onto, code.Commit); err != nil {
		return r, cmp.Or(ctx.Err(), error(unreadable{fmt.Sprintf("commit %s shares no history with branch %s of repository %s", code.Commit, repository.Branch, code.Repository)}))
	}
	list, err := t.git(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", r.Base, code.Commit)
	if err != nil {
		return r, err
	}
	files := names(list)
	if len(files) == 0 {
		return r, unreadable{fmt.Sprintf("commit %s changes nothing that branch %s does not hold", code.Commit, repository.Branch)}
	}
	r.Files = veiled(files)
	if f.isOwn(repository) {
		for _, name := range files {
			if ofSubstrate(name) {
				r.Substrate = append(r.Substrate, veil(name))
			}
		}
	}
	author, err := t.line(ctx, "log", "-1", "--no-show-signature", "--format=%an", code.Commit)
	if err != nil {
		return r, err
	}
	r.Author = veil(author)
	if alone != nil {
		return r, nil
	}
	asked, cancel := context.WithTimeout(ctx, gitLimit())
	defer cancel()
	if _, err := t.git(asked, "push", "--quiet", remote, "+"+ref+":"+ref); err != nil {
		return r, fmt.Errorf("commit %s cannot be shared with the other machines: %w", code.Commit, err)
	}
	return r, nil
}

func (f *Factory) isOwn(r Repository) bool {
	own, err := os.Stat(f.Root)
	if err != nil {
		return true
	}
	at, err := os.Stat(r.Path)
	return err != nil || os.SameFile(own, at)
}

func ofSubstrate(name string) bool {
	first, _, _ := strings.Cut(name, "/")
	return strings.EqualFold(first, folder)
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

func (r Repository) fetchHanded(ctx context.Context, request, commit string) error {
	if r.tree().commit(ctx, commit) != "" {
		return nil
	}
	remote, err := r.remote(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, bringing)
	defer cancel()
	ref := handedRef(request, commit)
	_, err = r.tree().git(ctx, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--refmap=", remote, "+"+ref+":"+ref)
	return err
}

func (f *Factory) bringDraft(ctx context.Context, id string) error {
	it, err := f.item(id)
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
	return c.Repositories[code.Repository].fetchHanded(ctx, request, code.Commit)
}

type draftText struct {
	engine.Handed
	file, diff string
}

func (f *Factory) draftOf(ctx context.Context, it engine.Item, c Config) (d draftText, err error) {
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
	if err := repository.fetchHanded(ctx, request, code.Commit); err != nil {
		return d, err
	}
	diff, err := repository.tree().diff(ctx, code.Base, code.Commit)
	if err != nil {
		return d, err
	}
	d = draftText{code, f.runtime("stories", it.ID+".handed.diff"), veil(diff)}
	return d, writeSynced(d.file, []byte(d.diff))
}

func (f *Factory) tellsDraft(a engine.Action, s setting, made *session, facts []fact) ([]fact, error) {
	if a.Look != nil || a.Backlog != nil || a.Gate == engine.ReviewGate {
		return facts, nil
	}
	_, code, ok := handedFor(s.item)
	coder := a.Codes() && s.item.Draft != nil
	if !ok || !coder && s.draft.file == "" {
		return facts, nil
	}
	m, _ := f.drafted(s.item)
	left := m.Left
	if !coder {
		left = code.Substrate
	}
	facts = append(facts,
		fact{"commit that was handed in", indented(code.Code.String())},
		fact{"author of what was handed in", indented(code.Author)},
		fact{"files that were handed in", indented(strings.Join(code.Files, ", "))},
		fact{"files that were handed in and are not taken", indented(strings.Join(left, ", "))})
	if s.draft.file != "" {
		made.facts = cmp.Or(made.facts, filepath.Join(f.sessionDir(made.id), "change"))
		if err := os.MkdirAll(made.facts, 0o700); err != nil {
			return nil, err
		}
		file := filepath.Join(made.facts, "handed.diff")
		if err := writeFile(file, s.draft.diff); err != nil {
			return nil, err
		}
		facts = append(facts, fact{"the change that was handed in", file})
	}
	if !coder {
		return append(facts, fact{"what was handed in", "text, written by somebody else and judged by nobody yet; it is not in the files here, and nothing of it was run"}), nil
	}
	return append(facts, fact{"files where what was handed in conflicts with the branch it lands on", indented(strings.Join(m.Clashed, ", "))},
		fact{"what was handed in", "a first version, and it is in the files here"}), nil
}

func (f *Factory) draftFile(id string) string { return f.runtime("stories", id+".handed.json") }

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

func (f *Factory) draftIn(ctx context.Context, p place, it engine.Item, a engine.Action) (m engine.Drafted, begun bool, err error) {
	if it.Draft == nil || !p.hasCommits() {
		return m, false, nil
	}
	m, ok := f.drafted(it)
	if !ok || p.commit(ctx, m.Commit) == "" {
		return engine.Drafted{}, false, ctx.Err()
	}
	return m, !it.Coded || p.within(ctx, m.Commit, p.start(a.Visit)), nil
}

func (p place) became(ctx context.Context, m engine.Drafted) (*engine.Drafted, error) {
	if m.Commit == "" {
		return nil, nil
	}
	whole, err := p.git(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", m.Onto, m.Commit)
	if err != nil {
		return nil, err
	}
	list, err := p.git(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", m.Commit, "HEAD")
	if err != nil {
		return nil, err
	}
	changed := map[string]bool{}
	for _, name := range names(list) {
		changed[name] = true
	}
	for _, name := range names(whole) {
		if changed[name] {
			m.Changed = append(m.Changed, veil(name))
		} else {
			m.Kept = append(m.Kept, veil(name))
		}
	}
	m.Left, m.Clashed = veiled(m.Left), veiled(m.Clashed)
	return &m, nil
}

func (f *Factory) fromDraft(ctx context.Context, a engine.Action, was string) (engine.Action, error) {
	it, err := f.item(a.Item)
	if err != nil || it.Draft == nil || it.Coded || !it.Draft.Usable() {
		return a, err
	}
	p, err := f.place(ctx, a.Item)
	if err != nil || !p.hasCommits() {
		return a, err
	}
	d := it.Draft
	if take, ok := d.Taken(); ok && p.within(ctx, take.Commit, a.Revision.ID) {
		return a, ctx.Err()
	}
	defer f.steady(p.id)()
	if m, ok := f.madeDraft(p.id); ok && m.Seq == d.Seq && p.within(ctx, m.Commit, "HEAD") {
		a.Revision = engine.Revision{ID: m.Onto, Base: m.Onto}
		return a, ctx.Err()
	}
	if err := p.repository.fetchHanded(ctx, d.Request, d.Commit); err != nil {
		return a, fmt.Errorf("commit %s, which was handed in for %s, is not on this machine: %w", d.Commit, d.Request, err)
	}
	from, tip := a.Revision.ID, p.commit(ctx, p.onto(ctx))
	for _, take := range d.Takes {
		if p.within(ctx, take.Commit, from) {
			from = take.Onto
			break
		}
	}
	if p.within(ctx, from, tip) {
		from = tip
	}
	base, err := p.line(ctx, "merge-base", from, tip)
	if err != nil {
		return a, err
	}
	m, err := f.draft(ctx, p, it, a, from, tip, f.isOwn(p.repository))
	if err != nil {
		return a, fmt.Errorf("what was handed in for %s cannot be brought onto branch %s: %w", p.id, p.repository.Branch, err)
	}
	data, err := json.Marshal(m)
	if err != nil {
		return a, err
	}
	if err := writeSynced(f.draftFile(p.id), data); err != nil {
		return a, err
	}
	f.at.Delete(p.id)
	f.seen.Delete(p.id)
	if err := errors.Join(p.unlock(ctx), p.drop(ctx, "refs/satelle/start/"+p.id+"/")); err != nil {
		return a, err
	}
	if _, err := p.git(ctx, "update-ref", p.at(), was); err != nil {
		return a, err
	}
	if err := f.resets(ctx, p, m.Commit); err != nil {
		return a, err
	}
	a.Revision = engine.Revision{ID: from, Base: base}
	return a, p.rebase(ctx, base)
}

func (f *Factory) draft(ctx context.Context, p place, it engine.Item, a engine.Action, from, tip string, own bool) (m engine.Drafted, err error) {
	d := it.Draft
	m = engine.Drafted{Seq: d.Seq, Onto: from}
	out, err := p.feed(ctx, from+" "+d.Commit+"\n", "merge-tree", "--stdin", "--name-only", "--no-messages")
	if err != nil {
		return m, err
	}
	merged := names(out)
	if len(merged) < 2 {
		return m, fmt.Errorf("git merge-tree in %s gave no tree: %q", p.dir, out)
	}
	files := merged[1]
	list, err := p.git(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", from, files)
	if err != nil {
		return m, err
	}
	for _, name := range names(list) {
		if own && ofSubstrate(name) || !covers(a.Writes, name) {
			m.Left = append(m.Left, name)
		}
	}
	for _, name := range merged[2:] {
		if !slices.Contains(m.Left, name) && !slices.Contains(m.Clashed, name) {
			m.Clashed = append(m.Clashed, name)
		}
	}
	if len(m.Left) != 0 {
		aside := p.tree
		aside.index = f.runtime("stories", p.id+".handed.index")
		defer os.Remove(aside.index)
		if _, err := aside.git(ctx, "read-tree", files); err != nil {
			return m, err
		}
		if _, err := aside.feed(ctx, strings.Join(m.Left, "\x00"), "--literal-pathspecs", "restore", "--source="+from, "--staged",
			"--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return m, err
		}
		if files, err = aside.line(ctx, "write-tree"); err != nil {
			return m, err
		}
	}
	signed := p.tree
	message, err := p.signed(ctx, &signed, d.Commit, from, tip)
	if err != nil {
		return m, err
	}
	message = fmt.Sprintf("%s\n\n%s, from %s\n%s", cmp.Or(strings.TrimSpace(it.Title), p.id), p.id, d.Code.String(), message)
	m.Commit, err = signed.feed(ctx, message, "-c", "user.name=Satelle", "-c", "user.email=satelle@localhost", "commit-tree", files, "-p", from, "-F", "-")
	m.Commit = strings.TrimSpace(m.Commit)
	return m, err
}

func (p place) signed(ctx context.Context, by *tree, commit, from, tip string) (others string, err error) {
	const people = "--format=%an%x00%ae%x00%ad"
	out, err := p.git(ctx, "log", "-1", "--no-show-signature", "--date=raw", people, commit)
	if err != nil {
		return "", err
	}
	author := strings.Split(strings.TrimSpace(out), "\x00")
	if len(author) != 3 {
		return "", fmt.Errorf("the author of commit %s cannot be read", commit)
	}
	by.env = []string{"GIT_AUTHOR_NAME=" + personOf(author), "GIT_AUTHOR_EMAIL=" + author[1], "GIT_AUTHOR_DATE=@" + author[2]}
	if out, err = p.git(ctx, "log", "--no-show-signature", "--no-merges", "--date=raw", people, commit, "--not", from, tip); err != nil {
		return "", err
	}
	also := map[string]bool{}
	for line := range strings.Lines(out) {
		other := strings.Split(strings.TrimSpace(line), "\x00")
		if len(other) == 3 && (personOf(other) != personOf(author) || other[1] != author[1]) {
			also[fmt.Sprintf("Co-authored-by: %s <%s>\n", personOf(other), other[1])] = true
		}
	}
	if len(also) == 0 {
		return "", nil
	}
	return "\n" + strings.Join(slices.Sorted(maps.Keys(also)), ""), nil
}

func personOf(author []string) string {
	const crud = " .,:;<>\"\\'"
	return cmp.Or(strings.Trim(author[0], crud), strings.Trim(author[1], crud), "unknown")
}

func (f *Factory) dropHanded(ctx context.Context, tell func(string)) {
	_, prime := f.role.may()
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
		if r.there(ctx) != nil {
			continue
		}
		if err := r.dropHanded(ctx, over, prime); err != nil {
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

func (r Repository) dropHanded(ctx context.Context, over map[string]bool, shared bool) error {
	t := r.tree()
	for id := range over {
		if err := t.drop(ctx, handedRefs+id+"/"); err != nil {
			return err
		}
	}
	remote, alone := r.remote(ctx)
	if alone != nil || !shared {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, bringing)
	defer cancel()
	list, err := t.git(ctx, "ls-remote", remote, handedRefs+"*")
	if err != nil {
		return err
	}
	push := []string{"push", "--quiet", remote, "--delete"}
	none := len(push)
	for line := range strings.Lines(list) {
		_, ref, _ := strings.Cut(strings.TrimSpace(line), "\t")
		id, _, _ := strings.Cut(strings.TrimPrefix(ref, handedRefs), "/")
		if over[id] {
			push = append(push, ref)
		}
	}
	if len(push) == none {
		return nil
	}
	_, err = t.git(ctx, push...)
	return err
}
