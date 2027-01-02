package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	originsFile = "origins.json"
	remoteRefs  = "refs/remotes/"
	rightRefs   = "refs/satelle/right/"
	pushedTo    = "satelle-push"
)

type configText struct {
	Text  string `json:",omitempty"`
	There bool   `json:",omitempty"`
}

type changeNoted struct {
	Text  string
	Alone bool
}

type visitor struct {
	Work   entry
	Was    engine.Revision
	Folder string        `json:",omitempty"`
	Notes  []changeNoted `json:",omitempty"`
}

type origin struct {
	Folder  string
	Path    string
	Bases   []string
	Right   map[string]configText
	Refs    map[string]string
	Good    map[string]bool   `json:",omitempty"`
	Bad     map[string]string `json:",omitempty"`
	Fault   string            `json:",omitempty"`
	Unknown string            `json:",omitempty"`
	Open    bool              `json:",omitempty"`
	Seen    []entry           `json:",omitempty"`

	of    *sharedOrigins
	looks sync.Mutex
	asked time.Time
	told  string
}

type sharedOrigins struct {
	mu       sync.Mutex
	Visitors []*visitor
	Folders  map[string]*origin
}

var originsHere = struct {
	sync.Mutex
	by map[string][]*origin
}{by: map[string][]*origin{}}

func (o *origin) guards(on bool) {
	originsHere.Lock()
	defer originsHere.Unlock()
	rest := slices.DeleteFunc(slices.Clone(originsHere.by[o.Folder]), func(g *origin) bool { return g == o })
	if on {
		rest = append(rest, o)
	}
	if originsHere.by[o.Folder] = rest; len(rest) == 0 {
		delete(originsHere.by, o.Folder)
	}
}

func guardsOf(dir string) []*origin {
	originsHere.Lock()
	defer originsHere.Unlock()
	if len(originsHere.by) == 0 {
		return nil
	}
	return originsHere.by[sharedFolder(dir)]
}

func changedAt(dir string) error {
	for _, o := range guardsOf(dir) {
		if err := o.refuses(); err != nil {
			return err
		}
	}
	return nil
}

func sharedFolder(dir string) string {
	at := filepath.Join(dir, ".git")
	about, err := os.Stat(at)
	switch {
	case err != nil && exists(filepath.Join(dir, "objects")) && exists(filepath.Join(dir, "HEAD")):
		at = dir
	case err != nil:
		return ""
	case !about.IsDir():
		data, _ := os.ReadFile(at)
		to, is := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
		if !is {
			return ""
		}
		at = against(dir, to)
	}
	if data, err := os.ReadFile(filepath.Join(at, "commondir")); err == nil {
		at = against(at, strings.TrimSpace(string(data)))
	}
	real, _ := filepath.EvalSymlinks(at)
	return real
}

func against(dir, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}

func (o *origin) tree() tree {
	return tree{dir: o.Path, ceiling: filepath.Dir(o.Path), own: true}
}

func (o *origin) why() string {
	var all []string
	if o.Fault != "" {
		all = append(all, o.Fault)
	}
	for _, ref := range slices.Sorted(maps.Keys(o.Bad)) {
		all = append(all, o.moved(ref, o.Bad[ref]))
	}
	if o.Unknown != "" {
		all = append(all, o.Unknown)
	}
	return strings.Join(all, "; ")
}

func (o *origin) moved(ref, commit string) string {
	return fmt.Sprintf("%s was at %s and became %s, which its remote does not hold", ref, cmp.Or(o.Refs[ref], "no commit"), commit)
}

func (o *origin) refuses() error {
	o.of.mu.Lock()
	why, right, bases := o.why(), o.Right, o.Bases
	o.of.mu.Unlock()
	if why == "" {
		why = strings.Join(differences(right, readConfig(o.Folder), bases), "; ")
	}
	if why == "" {
		return nil
	}
	return gitFault(fmt.Sprintf("the shared repository %s was changed, and nothing is fetched or pushed there until it is as it was: %s", o.Path, veil(why)))
}

func readConfig(folder string) map[string]configText {
	found := map[string]configText{}
	for next := []string{filepath.Join(folder, "config"), filepath.Join(folder, "config.worktree")}; len(next) != 0; next = next[1:] {
		at := next[0]
		if _, done := found[at]; done {
			continue
		}
		data, err := os.ReadFile(at)
		found[at] = configText{Text: string(data), There: err == nil}
		all, _ := settingsIn(string(data))
		for _, key := range slices.Sorted(maps.Keys(all)) {
			if section, _, name := keyParts(key); strings.HasPrefix(section, "include") && name == "path" {
				for _, value := range all[key] {
					next = append(next, includedBy(at, value))
				}
			}
		}
	}
	return found
}

func includedBy(file, path string) string {
	if rest, home := strings.CutPrefix(path, "~/"); home {
		at, _ := os.UserHomeDir()
		return filepath.Join(at, rest)
	}
	if real, err := filepath.EvalSymlinks(file); err == nil {
		file = real
	}
	return against(filepath.Dir(file), path)
}

var errConfig = errors.New("git cannot read it as its config")

type configReader struct {
	rest string
	over bool
}

func (r *configReader) next() (c byte) {
	if r.over = r.rest == ""; r.over {
		return '\n'
	}
	if strings.HasPrefix(r.rest, "\r\n") {
		r.rest = r.rest[1:]
	}
	c, r.rest = r.rest[0], r.rest[1:]
	return c
}

func isBlank(c byte) bool { return strings.IndexByte(" \t\r\n", c) >= 0 }

func isLetter(c byte) bool { return 'a' <= c|0x20 && c|0x20 <= 'z' }

func isOfKey(c byte) bool { return isLetter(c) || '0' <= c && c <= '9' || c == '-' }

func settingsIn(text string) (map[string][]string, error) {
	if strings.Contains(text, "\x00") {
		return nil, errConfig
	}
	all := map[string][]string{}
	r := &configReader{rest: strings.TrimPrefix(text, "\ufeff")}
	section := ""
	for {
		switch c := r.next(); {
		case r.over:
			return all, nil
		case isBlank(c):
		case c == '#' || c == ';':
			for r.next() != '\n' {
			}
		case c == '[':
			name, ok := r.section()
			if !ok {
				return nil, errConfig
			}
			section = name + "."
		case isLetter(c):
			name, value, ok := r.setting(c)
			if !ok {
				return nil, errConfig
			}
			all[section+name] = append(all[section+name], value)
		default:
			return nil, errConfig
		}
	}
}

func (r *configReader) section() (name string, ok bool) {
	var of []byte
	c := r.next()
	for ; isOfKey(c) || c == '.'; c = r.next() {
		of = append(of, c)
	}
	name = strings.ToLower(string(of))
	if c == ']' {
		return name, name != ""
	}
	for of = nil; isBlank(c) && c != '\n'; {
		c = r.next()
	}
	if c != '"' {
		return "", false
	}
	for c = r.next(); c != '"'; c = r.next() {
		if c == '\\' {
			c = r.next()
		}
		if c == '\n' {
			return "", false
		}
		of = append(of, c)
	}
	return name + "." + string(of), r.next() == ']'
}

func (r *configReader) setting(c byte) (name, value string, ok bool) {
	var of []byte
	for ; isOfKey(c); c = r.next() {
		of = append(of, c)
	}
	for c == ' ' || c == '\t' {
		c = r.next()
	}
	name = strings.ToLower(string(of))
	if c == '\n' {
		return name, "", true
	}
	value, ok = r.value()
	return name, value, ok && c == '='
}

func (r *configReader) value() (string, bool) {
	var of []byte
	quoted, ends := false, 0
	for {
		c := r.next()
		switch {
		case c == '\n':
			return string(of[:ends]), !quoted
		case isBlank(c) && !quoted:
			if len(of) != 0 {
				of = append(of, c)
			}
			continue
		case !quoted && (c == '#' || c == ';'):
			for r.next() != '\n' {
			}
			return string(of[:ends]), true
		case c == '"':
			quoted = !quoted
		case c == '\\':
			c = r.next()
			if c == '\n' {
				break
			}
			i := strings.IndexByte(`tbn\"`, c)
			if i < 0 {
				return "", false
			}
			of = append(of, "\t\b\n\\\""[i])
		default:
			of = append(of, c)
		}
		ends = len(of)
	}
}

func keyParts(key string) (section, of, name string) {
	section, rest, _ := strings.Cut(key, ".")
	i := strings.LastIndex(rest, ".")
	return section, rest[:max(0, i)], rest[i+1:]
}

func isAddress(key string, bases []string) bool {
	switch section, of, name := keyParts(key); section {
	case "remote":
		return of != "" && (name == "url" || name == "pushurl") || of == "" && name == "pushdefault"
	case "url":
		return name == "insteadof" || name == "pushinsteadof"
	case "branch":
		return slices.Contains(bases, of) && (name == "remote" || name == "pushremote")
	}
	return false
}

func addressesIn(text string, bases []string) (map[string][]string, error) {
	all, err := settingsIn(text)
	maps.DeleteFunc(all, func(key string, _ []string) bool { return !isAddress(key, bases) })
	return all, err
}

func differences(right, now map[string]configText, bases []string) (said []string) {
	files := maps.Clone(right)
	maps.Copy(files, now)
	for _, file := range slices.Sorted(maps.Keys(files)) {
		if right[file] == now[file] {
			continue
		}
		was, unread := addressesIn(right[file].Text, bases)
		if unread != nil {
			continue
		}
		became, err := addressesIn(now[file].Text, bases)
		if err != nil {
			said = append(said, fmt.Sprintf("%s cannot be read: %s", file, shown(err.Error())))
			continue
		}
		keys := maps.Clone(was)
		if keys == nil {
			keys = map[string][]string{}
		}
		maps.Copy(keys, became)
		for _, key := range slices.Sorted(maps.Keys(keys)) {
			if slices.Equal(was[key], became[key]) {
				continue
			}
			before, after := valuesShown(was[key]), valuesShown(became[key])
			hides := ""
			if before == after {
				hides = ", which differs in a part that is not shown"
			}
			said = append(said, fmt.Sprintf("%s in %s was %s and became %s%s", keyShown(key), file, before, after, hides))
		}
	}
	return said
}

var (
	signsIn = regexp.MustCompile(`(://)[^/?#\s]*@`)
	queryIn = regexp.MustCompile(`\?[^\s'"]*`)
)

func shown(address string) string {
	return queryIn.ReplaceAllString(signsIn.ReplaceAllString(address, "$1"), "")
}

func valuesShown(values []string) string {
	if len(values) == 0 {
		return "not set"
	}
	return shown(strings.Join(values, " and "))
}

func keyShown(key string) string {
	section, of, name := keyParts(key)
	name = cmp.Or(map[string]string{"insteadof": "insteadOf", "pushinsteadof": "pushInsteadOf", "pushdefault": "pushDefault", "pushremote": "pushRemote"}[name], name)
	if of == "" {
		return section + "." + name
	}
	return section + "." + shown(of) + "." + name
}

var (
	sectionStart = regexp.MustCompile(`^\s*\[\s*([^\s"\]]+)(?:\s+"((?:[^"\\]|\\.)*)")?\s*\]`)
	escaped      = regexp.MustCompile(`\\(.)`)
)

func lineContinues(line string, quoted bool) (continues, within bool) {
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '\\':
			if i++; i >= len(line) || line[i] == '\n' {
				return true, quoted
			}
		case c == '"':
			quoted = !quoted
		case !quoted && (c == '#' || c == ';'):
			return false, false
		}
	}
	return false, false
}

func (o *origin) parts(text string) (addresses, others string) {
	counts, continues, quoted := false, false, false
	for line := range strings.Lines(text) {
		if found := sectionStart.FindStringSubmatch(line); found != nil && !continues {
			name, of, _ := strings.Cut(found[1], ".")
			if found[2] != "" {
				of = escaped.ReplaceAllString(found[2], "$1")
			}
			name = strings.ToLower(name)
			counts = slices.Contains([]string{"remote", "url", "include", "includeif"}, name) || name == "branch" && slices.Contains(o.Bases, of)
		}
		continues, quoted = lineContinues(line, quoted)
		if counts {
			addresses += line
		} else {
			others += line
		}
	}
	return addresses, others
}

func (o *origin) composed(right, now configText) string {
	if !now.There {
		return right.Text
	}
	addresses, _ := o.parts(right.Text)
	_, others := o.parts(now.Text)
	if others != "" && !strings.HasSuffix(others, "\n") {
		others += "\n"
	}
	text := others + addresses
	want, err := settingsIn(right.Text)
	kept, fault := settingsIn(now.Text)
	got, broken := settingsIn(text)
	if err != nil || fault != nil || broken != nil {
		return right.Text
	}
	of := func(all map[string][]string, address bool) map[string][]string {
		return maps.Collect(func(yield func(string, []string) bool) {
			for key, values := range all {
				section, sub, _ := keyParts(key)
				counts := slices.Contains([]string{"remote", "url", "include", "includeif"}, section) || section == "branch" && slices.Contains(o.Bases, sub)
				if counts == address && !yield(key, values) {
					return
				}
			}
		})
	}
	if !maps.EqualFunc(of(got, true), of(want, true), slices.Equal) || !maps.EqualFunc(of(got, false), of(kept, false), slices.Equal) {
		return right.Text
	}
	return text
}

func (o *origin) mendsConfig() (err error) {
	for _, file := range slices.Sorted(maps.Keys(o.Right)) {
		right := o.Right[file]
		data, fault := os.ReadFile(file)
		now := configText{Text: string(data), There: fault == nil}
		if right == now || !right.There && !now.There {
			continue
		}
		err = errors.Join(err, writesLocked(file, o.composed(right, now)))
	}
	return err
}

func writesLocked(file, text string) error {
	if real, err := filepath.EvalSymlinks(file); err == nil {
		file = real
	}
	mode := fs.FileMode(0o644)
	if about, err := os.Stat(file); err == nil {
		mode = about.Mode().Perm()
	}
	part, err := os.OpenFile(file+".lock", os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = part.WriteString(text)
	if err = errors.Join(err, part.Chmod(mode), part.Close()); err == nil {
		err = os.Rename(part.Name(), file)
	}
	if err != nil {
		os.Remove(part.Name())
	}
	return err
}

func (o *origin) listsRefs() bool { return exists(filepath.Join(o.Folder, "reftable")) }

func (o *origin) refs(ctx context.Context) (map[string]string, error) {
	found := map[string]string{}
	if o.listsRefs() {
		out, err := o.tree().git(ctx, "for-each-ref", "--format=%(refname) %(objectname) %(symref)", remoteRefs)
		for line := range strings.Lines(out) {
			if of := strings.Fields(line); len(of) == 2 {
				found[of[0]] = of[1]
			}
		}
		return found, err
	}
	loose := map[string]string{}
	err := filepath.WalkDir(filepath.Join(o.Folder, remoteRefs), func(path string, about fs.DirEntry, err error) error {
		if err != nil || about.IsDir() || strings.HasSuffix(path, ".lock") {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		name, _ := filepath.Rel(o.Folder, path)
		loose[filepath.ToSlash(name)] = strings.TrimSpace(string(data))
		return err
	})
	packed, unread := os.ReadFile(filepath.Join(o.Folder, "packed-refs"))
	if err != nil || unread != nil && !errors.Is(unread, fs.ErrNotExist) {
		return nil, cmp.Or(err, unread)
	}
	for line := range strings.Lines(string(packed)) {
		if commit, name, is := strings.Cut(strings.TrimSpace(line), " "); is && strings.HasPrefix(name, remoteRefs) {
			found[name] = commit
		}
	}
	maps.Copy(found, loose)
	maps.DeleteFunc(found, func(_, commit string) bool { return commit == "" || strings.HasPrefix(commit, "ref:") })
	return found, nil
}

func (t tree) sends(ctx context.Context, remote, commit, ref string) error {
	_, err := t.git(ctx, "push", "--quiet", remote, commit+":"+ref)
	if err != nil {
		return err
	}
	for _, o := range guardsOf(t.dir) {
		o.of.mu.Lock()
		o.holds(strings.TrimPrefix(commit, "+"))
		o.of.mu.Unlock()
	}
	return nil
}

func (o *origin) holds(commits ...string) {
	if o.Good == nil {
		o.Good = map[string]bool{}
	}
	for _, commit := range commits {
		o.Good[commit] = true
	}
}

func (f *Factory) hasRecorded(ref, commit string) bool {
	_, name, _ := strings.Cut(ref, "/satelle/")
	id := name[:max(0, strings.LastIndex(name, "."))]
	if id == "" {
		return false
	}
	events, err := f.store.about(id)
	return err == nil && slices.ContainsFunc(events, func(e ledger.Event) bool {
		var said struct {
			ID    string
			After *engine.Revision
		}
		switch e.Operation {
		case engine.OpRevised, engine.OpFinished:
			err := json.Unmarshal([]byte(e.Evidence), &said)
			return err == nil && (e.Operation == engine.OpRevised && said.ID == commit || said.After != nil && said.After.ID == commit)
		}
		return false
	})
}

type rightSource struct {
	tree
	name string
}

func (o *origin) sources(ctx context.Context, remote string) ([]rightSource, error) {
	t := o.tree()
	from, err := t.git(ctx, "remote", "get-url", "--all", remote)
	if err != nil {
		return nil, err
	}
	to, err := t.git(ctx, "remote", "get-url", "--push", "--all", remote)
	if err != nil {
		return nil, err
	}
	all := []rightSource{{t, remote}}
	for address := range strings.Lines(to) {
		if address = strings.TrimSpace(address); slices.Contains(strings.Split(from, "\n"), address) {
			continue
		}
		n, _ := gitSettings(os.Environ())
		at := o.tree()
		at.env = []string{fmt.Sprintf("%s=%d", gitCount, n+1), fmt.Sprintf("%s%d=remote.%s.url", gitKey, n, pushedTo), fmt.Sprintf("%s%d=%s", gitValue, n, address)}
		all = append(all, rightSource{at, pushedTo})
	}
	return all, nil
}

func (o *origin) judges(ctx context.Context, moved map[string]string) (bad map[string]string, unknown error) {
	ctx, cancel := context.WithTimeout(ctx, gitLimit())
	defer cancel()
	list, err := o.tree().git(ctx, "remote")
	if err != nil {
		return nil, err
	}
	of := map[string][]string{}
	for ref := range moved {
		at := ""
		for _, remote := range strings.Fields(list) {
			if strings.HasPrefix(ref, remoteRefs+remote+"/") && len(remote) > len(at) {
				at = remote
			}
		}
		if at != "" {
			of[at] = append(of[at], ref)
		}
	}
	bad = map[string]string{}
	for _, remote := range slices.Sorted(maps.Keys(of)) {
		strange, err := o.strange(ctx, remote, of[remote], moved)
		if err != nil {
			unknown = errors.Join(unknown, fmt.Errorf("whether %s are at commits of the remote %s is not known, and it is asked again: %w", strings.Join(slices.Sorted(slices.Values(strange)), ", "), remote, err))
			continue
		}
		for _, ref := range strange {
			bad[ref] = moved[ref]
		}
	}
	return bad, unknown
}

func (o *origin) strange(ctx context.Context, remote string, refs []string, moved map[string]string) ([]string, error) {
	sources, err := o.sources(ctx, remote)
	if err != nil {
		return refs, err
	}
	var faults error
	tips := map[string]bool{}
	for _, s := range sources {
		out, err := s.git(ctx, "ls-remote", s.name)
		faults = errors.Join(faults, err)
		for line := range strings.Lines(out) {
			commit, _, _ := strings.Cut(line, "\t")
			tips[commit] = true
		}
	}
	refs = slices.DeleteFunc(refs, func(ref string) bool { return tips[moved[ref]] })
	if len(refs) == 0 || faults != nil {
		return refs, onlyIf(len(refs) != 0, faults)
	}
	into := rightRefs + newUUID() + "/"
	defer o.tree().drop(context.WithoutCancel(ctx), into)
	for i, s := range sources {
		if _, err := s.git(ctx, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--no-auto-gc", "--refmap=", s.name, fmt.Sprintf("+refs/heads/*:%s%d/*", into, i)); err != nil {
			return refs, err
		}
	}
	var left []string
	for _, ref := range refs {
		alone, err := o.tree().line(ctx, "rev-list", "--max-count=1", moved[ref], "--not", "--glob="+into+"*")
		if ctx.Err() != nil {
			return refs, ctx.Err()
		}
		if err != nil || alone != "" {
			left = append(left, ref)
		}
	}
	return left, nil
}

func onlyIf(is bool, err error) error {
	if is {
		return err
	}
	return nil
}

func (f *Factory) savesOrigins() {
	s := &f.origins
	if f.share.over() {
		return
	}
	kept := struct {
		Visitors []*visitor
		Folders  map[string]*origin
	}{s.Visitors, map[string]*origin{}}
	for folder, o := range s.Folders {
		if s.active(o) {
			kept.Folders[folder] = o
		}
	}
	text, err := json.Marshal(kept)
	if err == nil {
		err = replaceFile(f.runtime(originsFile), string(text))
	}
	if err != nil {
		f.tell("what the shared repositories are compared with cannot be written: " + err.Error())
	}
}

func (f *Factory) keptOrigins() (*sharedOrigins, error) {
	data, err := os.ReadFile(f.runtime(originsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return &sharedOrigins{}, nil
	}
	s := &sharedOrigins{}
	if err == nil {
		err = json.Unmarshal(data, s)
	}
	for _, o := range s.Folders {
		o.of = s
	}
	return s, err
}

func (s *sharedOrigins) active(o *origin) bool {
	return o.Open || o.why() != "" || slices.ContainsFunc(s.Visitors, func(v *visitor) bool { return v.Folder == o.Folder })
}

func (s *sharedOrigins) at(folder string) *origin {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Folders[folder]
}

func (s *sharedOrigins) find(a engine.Action) *visitor {
	i := slices.IndexFunc(s.Visitors, func(v *visitor) bool { return sameWork(v.Work.work(), a) })
	if i < 0 {
		return nil
	}
	return s.Visitors[i]
}

func (o *origin) meets(e entry) {
	if !slices.ContainsFunc(o.Seen, func(s entry) bool { return sameWork(s.work(), e.work()) }) {
		o.Seen = append(o.Seen, e)
	}
}

func (o *origin) notes(said ...string) {
	for _, v := range o.of.Visitors {
		if v.Folder != o.Folder {
			continue
		}
		for _, text := range said {
			if !slices.ContainsFunc(v.Notes, func(n changeNoted) bool { return n.Text == text }) {
				v.Notes = append(v.Notes, changeNoted{text, len(o.Seen) == 1})
			}
		}
	}
}

func (f *Factory) enters(ctx context.Context, a engine.Action) error {
	s := &f.origins
	s.mu.Lock()
	known := s.find(a) != nil
	s.mu.Unlock()
	if known {
		return nil
	}
	v := &visitor{Work: entry{Item: a.Item, Visit: a.Visit, Step: a.Step, Gate: a.Gate, Part: a.Part, Attempt: a.Attempt, Kind: a.Kind}, Was: a.Revision}
	p, err := f.placeHere(ctx, a)
	if err == nil && p.hasCommits() {
		v.Folder = sharedFolder(p.repository.Path)
	}
	joins := func() {
		s.Visitors = append(s.Visitors, v)
		for _, o := range s.Folders {
			o.meets(v.Work)
		}
		f.savesOrigins()
	}
	if v.Folder == "" {
		s.mu.Lock()
		defer s.mu.Unlock()
		joins()
		return nil
	}
	s.mu.Lock()
	o := s.Folders[v.Folder]
	if o == nil {
		o = &origin{Folder: v.Folder, Path: p.repository.Path, of: s}
		if s.Folders == nil {
			s.Folders = map[string]*origin{}
		}
		s.Folders[v.Folder] = o
	}
	s.mu.Unlock()
	o.looks.Lock()
	defer o.looks.Unlock()
	s.mu.Lock()
	for _, base := range []string{p.repository.preferred(), p.repository.Branch} {
		if !slices.Contains(o.Bases, base) {
			o.Bases = append(slices.Clone(o.Bases), base)
		}
	}
	active := s.active(o)
	s.mu.Unlock()
	if active {
		f.compares(ctx, o, true, true)
	} else {
		now := readConfig(o.Folder)
		refs, err := o.refs(ctx)
		if err != nil {
			return fmt.Errorf("the refs of %s cannot be read: %w", o.Path, err)
		}
		s.mu.Lock()
		o.Right, o.Refs, o.Good, o.Bad, o.Seen = now, refs, nil, nil, nil
		for _, other := range s.Visitors {
			o.meets(other.Work)
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if why := o.why(); why != "" {
		return fmt.Errorf("the shared repository %s was changed, and nothing begins there until it is as it was: %s", o.Path, why)
	}
	joins()
	o.guards(true)
	return ctx.Err()
}

func (f *Factory) compares(ctx context.Context, o *origin, refs, asks bool) {
	for range 3 {
		if !f.comparesOnce(ctx, o, refs, asks) {
			break
		}
	}
	s := &f.origins
	s.mu.Lock()
	if active := s.active(o); !active {
		o.guards(false)
	}
	f.savesOrigins()
	why := o.why()
	s.mu.Unlock()
	f.saysOrigin(ctx, o, why)
}

func (f *Factory) comparesOnce(ctx context.Context, o *origin, refs, asks bool) (anew bool) {
	s := &f.origins
	if !f.compareAddress(o) || !refs {
		return false
	}
	now, err := o.refs(ctx)
	s.mu.Lock()
	if err != nil {
		o.Unknown, o.Open = fmt.Sprintf("the refs of %s cannot be read: %s", o.Path, err), true
		s.mu.Unlock()
		return false
	}
	maps.DeleteFunc(o.Refs, func(ref, _ string) bool { return now[ref] == "" })
	maps.DeleteFunc(o.Bad, func(ref, commit string) bool { return now[ref] != commit })
	moved := map[string]string{}
	for ref, commit := range now {
		switch {
		case o.Refs[ref] == commit, o.Bad[ref] == commit:
		case o.Good[commit]:
			o.Refs[ref] = commit
		default:
			moved[ref] = commit
		}
	}
	s.mu.Unlock()
	recorded := maps.Clone(moved)
	maps.DeleteFunc(recorded, func(ref, commit string) bool { return !f.hasRecorded(ref, commit) })
	maps.DeleteFunc(moved, func(ref, _ string) bool { return recorded[ref] != "" })
	s.mu.Lock()
	maps.Copy(o.Refs, recorded)
	if len(moved) == 0 {
		o.Unknown = ""
	}
	o.Open = len(moved) != 0
	waits := o.Unknown != "" && time.Since(o.asked) < again
	s.mu.Unlock()
	if len(moved) != 0 && asks && !waits {
		bad, unknown := o.judges(ctx, moved)
		s.mu.Lock()
		right := o.Right
		s.mu.Unlock()
		if len(differences(right, readConfig(o.Folder), o.Bases)) != 0 {
			return true
		}
		s.mu.Lock()
		o.asked, o.Unknown, o.Open = time.Now(), "", unknown != nil
		if unknown != nil {
			o.Unknown = veil(shown(unknown.Error()))
		}
		for ref, commit := range moved {
			if unknown == nil && bad[ref] == "" {
				o.Refs[ref] = commit
			}
		}
		if o.Bad == nil {
			o.Bad = map[string]string{}
		}
		maps.Copy(o.Bad, bad)
		for _, ref := range slices.Sorted(maps.Keys(bad)) {
			o.notes(o.moved(ref, bad[ref]))
			f.tell(fmt.Sprintf("in the shared repository %s %s", o.Path, o.moved(ref, bad[ref])))
		}
		s.mu.Unlock()
	}
	f.mendsRefs(ctx, o)
	s.mu.Lock()
	defer s.mu.Unlock()
	if o.why() == "" && !o.Open {
		o.Seen = nil
		for _, v := range s.Visitors {
			o.meets(v.Work)
		}
	}
	return false
}

func (f *Factory) compareAddress(o *origin) (right bool) {
	s := &f.origins
	s.mu.Lock()
	was, bases, fault := o.Right, o.Bases, o.Fault
	s.mu.Unlock()
	now := readConfig(o.Folder)
	said := differences(was, now, bases)
	if len(said) == 0 {
		s.mu.Lock()
		defer s.mu.Unlock()
		o.Right, o.Fault = now, ""
		return true
	}
	for i := range said {
		said[i] = veil(said[i])
	}
	why := strings.Join(said, "; ")
	s.mu.Lock()
	o.notes(said...)
	if fault == "" {
		o.Fault = why
	}
	s.mu.Unlock()
	err := o.mendsConfig()
	now = readConfig(o.Folder)
	left := differences(was, now, bases)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(left) == 0 {
		o.Right, o.Fault = now, ""
		f.tell(fmt.Sprintf("the address of the shared repository %s was changed, and it is put back: %s", o.Path, why))
		return true
	}
	o.Fault = why
	if err != nil {
		o.Fault += "; Satelle cannot put it back: " + veil(err.Error())
	}
	if o.Fault != fault {
		f.tell(fmt.Sprintf("the address of the shared repository %s was changed: %s", o.Path, o.Fault))
	}
	return false
}

func (f *Factory) mendsRefs(ctx context.Context, o *origin) {
	s := &f.origins
	s.mu.Lock()
	bad, right := maps.Clone(o.Bad), maps.Clone(o.Refs)
	s.mu.Unlock()
	for _, ref := range slices.Sorted(maps.Keys(bad)) {
		set := fmt.Sprintf("delete %s %s\n", ref, bad[ref])
		if right[ref] != "" {
			set = fmt.Sprintf("update %s %s %s\n", ref, right[ref], bad[ref])
		}
		if _, err := o.tree().feed(ctx, set, "update-ref", "--no-deref", "--stdin"); err != nil {
			continue
		}
		s.mu.Lock()
		delete(o.Bad, ref)
		s.mu.Unlock()
		f.tell(fmt.Sprintf("%s in the shared repository %s is put back to %s", ref, o.Path, cmp.Or(right[ref], "no commit")))
	}
}

func (f *Factory) saysOrigin(ctx context.Context, o *origin, why string) {
	s := &f.origins
	s.mu.Lock()
	told := o.told
	o.told = why
	s.mu.Unlock()
	if told == why {
		return
	}
	c, err := f.Config(ctx)
	if err != nil {
		return
	}
	for name, r := range c.Repositories {
		if sharedFolder(r.Path) != o.Folder {
			continue
		}
		if why != "" {
			f.able.fails(repositoryOf(name), o.waiting(why))
			continue
		}
		f.able.forget(repositoryOf(name))
		f.able.forget(remoteOf(name))
	}
	if err := errors.Join(f.noteLacks(), f.noteCheck()); err != nil {
		f.tell("what this machine lacks cannot be written: " + err.Error())
	}
}

func (o *origin) waiting(why string) error {
	return fmt.Errorf("the shared repository %s was changed: %s; work there goes on by itself once this is as it was, and Satelle tries to put it back at each look", o.Path, why)
}

func (f *Factory) originFault(r Repository) error {
	o := f.origins.at(sharedFolder(r.Path))
	if o == nil {
		return nil
	}
	f.origins.mu.Lock()
	defer f.origins.mu.Unlock()
	if why := o.why(); why != "" {
		return o.waiting(why)
	}
	return nil
}

func (f *Factory) unchanged(r Repository) error {
	folder := sharedFolder(r.Path)
	if len(guardsOf(r.Path)) != 0 {
		return changedAt(r.Path)
	}
	kept, err := f.keptOrigins()
	if err != nil {
		return err
	}
	if o := kept.Folders[folder]; o != nil {
		return o.refuses()
	}
	return nil
}

func (f *Factory) fetchedRight(r Repository, commits []string) {
	s := &f.origins
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.Folders[sharedFolder(r.Path)]
	if o == nil {
		return
	}
	o.holds(commits...)
	f.savesOrigins()
}

func (f *Factory) looksAtOrigins(ctx context.Context, beside func(func())) {
	s := &f.origins
	s.mu.Lock()
	all := slices.DeleteFunc(slices.Collect(maps.Values(s.Folders)), func(o *origin) bool { return !s.active(o) || !o.looks.TryLock() })
	s.mu.Unlock()
	for _, o := range all {
		beside(func() {
			defer o.looks.Unlock()
			s.mu.Lock()
			refs := !o.listsRefs() || o.Open || len(o.Bad) != 0
			s.mu.Unlock()
			f.compares(ctx, o, refs, true)
		})
	}
}

func (f *Factory) takesOrigins(ctx context.Context) {
	kept, err := f.keptOrigins()
	if err != nil {
		f.tell("what the shared repositories were compared with cannot be read, so they are taken as they are: " + err.Error())
		return
	}
	s := &f.origins
	s.mu.Lock()
	s.Visitors, s.Folders = kept.Visitors, kept.Folders
	for _, o := range s.Folders {
		o.of = s
		o.guards(true)
	}
	s.mu.Unlock()
	for _, o := range s.Folders {
		o.looks.Lock()
		f.compares(ctx, o, true, false)
		o.looks.Unlock()
	}
	for _, v := range slices.Clone(s.Visitors) {
		if a := v.Work.work(); !f.share.inHand(a, false) {
			free := f.occupy(a)
			f.departs(ctx, a, v.Was, engine.Report{Verdict: engine.Cannot}, false)
			free()
		}
	}
}

func (f *Factory) leavesOrigins() {
	s := &f.origins
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.Folders {
		o.guards(false)
	}
}

func (f *Factory) departs(ctx context.Context, a engine.Action, was engine.Revision, r engine.Report, asks bool) engine.Report {
	s := &f.origins
	s.mu.Lock()
	v := s.find(a)
	s.mu.Unlock()
	if v == nil || f.share.over() {
		return r
	}
	whole := context.WithoutCancel(ctx)
	o, unknown := s.at(v.Folder), ""
	if o != nil {
		unknown = f.settles(ctx, a, o, asks)
	}
	s.mu.Lock()
	notes := v.Notes
	s.Visitors = slices.DeleteFunc(s.Visitors, func(other *visitor) bool { return other == v })
	if o != nil && !s.active(o) {
		o.guards(false)
	}
	f.savesOrigins()
	s.mu.Unlock()
	if len(notes) == 0 && unknown == "" {
		return r
	}
	alone := len(notes) != 0 && r.Lost == ""
	var said []string
	for _, n := range notes {
		said, alone = append(said, n.Text), alone && n.Alone
	}
	why := ""
	switch {
	case alone:
		why = fmt.Sprintf("the shared repository %s was changed while only %s ran on this machine: %s", o.Path, a.Item, strings.Join(said, "; "))
	case len(notes) != 0:
		why = fmt.Sprintf("the shared repository %s was changed while this ran, and it is not known which run did it: %s", o.Path, strings.Join(said, "; "))
	default:
		why = fmt.Sprintf("it is not known whether what was fetched into the shared repository %s came from its remote: %s", o.Path, unknown)
	}
	out := engine.Report{Verdict: engine.Cannot, Reason: why, Session: r.Session, Family: r.Family, Model: r.Model, Effort: r.Effort, Ran: r.Ran}
	if r.Verdict != engine.Passed && r.Reason != "" {
		out.Reason = r.Reason + "; " + why
	}
	if a.Gate == "" {
		kept, err := f.stopsCommit(whole, a, was)
		if err != nil {
			out.Reason += "; the worktree is not reset: " + err.Error()
		} else if kept != "" {
			out.Reason += "; what it committed is kept here as " + kept
			wait(ctx, time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
		}
		if now, err := f.Revision(whole, a.Item); err == nil {
			out.Now = &now
		}
	}
	out.Reason = veil(out.Reason)
	switch {
	case alone && a.Gate == "":
		out.Verdict = engine.Failed
	case !alone && a.Kind != engine.KindCheck:
		out.Lost, out.Barred = out.Reason, true
	}
	return out
}

func (f *Factory) settles(ctx context.Context, a engine.Action, o *origin, asks bool) (unknown string) {
	s, whole := &f.origins, context.WithoutCancel(ctx)
	var until time.Time
	commit := a.Revision.ID
	for {
		asks = asks && ctx.Err() == nil
		o.looks.Lock()
		within := ctx
		if !asks {
			within = whole
		}
		f.compares(within, o, true, asks)
		o.looks.Unlock()
		s.mu.Lock()
		open, unknown := o.Open, o.Unknown
		if v := s.find(a); v != nil && len(v.Notes) != 0 {
			open = false
		}
		s.mu.Unlock()
		if !open {
			return ""
		}
		unknown = cmp.Or(unknown, "the work was stopped before its remote was asked")
		if !asks {
			return unknown
		}
		if until.IsZero() {
			until = handOf(ctx).waitsLong().Add(f.pushWaitOf(ctx, a))
			defer f.share.dropsUnbrought(a.Event())
			if p, err := f.placeHere(ctx, a); err == nil {
				commit = cmp.Or(p.commit(ctx, "HEAD"), commit)
			}
		}
		left := time.Until(until)
		if left <= 0 {
			return unknown
		}
		f.share.keepsUnbrought(Unbrought{Event: a.Event(), Item: a.Item, Step: a.Step, Commit: commit, For: unknown, Until: until})
		wait(ctx, min(again, left))
	}
}

func (f *Factory) stopsCommit(ctx context.Context, a engine.Action, was engine.Revision) (ref string, err error) {
	p, err := f.placeHere(ctx, a)
	if err != nil || !p.ready() {
		return "", err
	}
	was.ID = cmp.Or(was.ID, p.ref(ctx, p.base()))
	commit := p.commit(ctx, "HEAD")
	if commit == "" || commit == was.ID {
		return "", nil
	}
	if adds, err := p.adds(ctx, commit, was.ID, p.remoteTip()); err != nil || !adds {
		return "", err
	}
	j := prejudging{f: f, place: p, action: a, was: was, commit: commit, names: f.gatesBeforePush(a)}
	ref = stoppedRef(p.id, a.Step, "", commit)
	return ref, j.resets(ctx, ref)
}
