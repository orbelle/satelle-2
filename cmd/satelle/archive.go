package main

import (
	"bytes"
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/kernel"
)

const (
	archiveUsage = "usage: satelle story archive [--dry-run] [ID...] (deletes the files of done and cancelled stories the ledger holds; commit the removal)"
	exportUsage  = "usage: satelle story export ID [--out FILE] (writes the story file from the ledger; stdout without --out)"
)

// archiveLine is what story archive decides for one file: archive it (Keep
// empty) or leave it, and why.
type archiveLine struct {
	Path  string // repository-relative, slash-separated; "" when no file is in the working tree
	ID    string // the item the file is or would be; "" when none
	State string // the item's state
	Keep  string // why the file stays; "" to archive it
	data  []byte // the content the decision was made on
}

func (l archiveLine) String() string {
	if l.Keep == "" {
		return fmt.Sprintf("%s %s %s", l.ID, l.State, l.Path)
	}
	// A named story with no file in the working tree is kept by its ID.
	return fmt.Sprintf("keep %s: %s", cmp.Or(l.Path, l.ID), l.Keep)
}

// planArchive decides, without changing anything, which story files in the
// checkout repo are archived: every file under the project's stories/
// directory, and the file each finished story was raised from when it is in
// the checkout. A file is archived when its story is done or cancelled and
// it still holds that story (its id, or content matching the recorded
// digest); otherwise it stays, with the reason. With named IDs only those
// stories are considered; each must be a finished story, else the command
// is refused naming its state.
func planArchive(s *factory.State, repo, project string, ids []string) ([]archiveLine, error) {
	states := map[string]frame.Story{}
	for _, r := range frame.Build(s, frame.Settings{}).Stories {
		states[r.ID] = r
	}
	bySource := map[string]*factory.Item{}
	for _, it := range s.Stories() {
		if p, ok := checkoutPath(it.Source); ok {
			bySource[p] = it
		}
	}
	named := map[string]bool{}
	for _, id := range ids {
		it := s.Items[id]
		if it == nil || it.Kind != factory.StoryKind {
			return nil, refused(fmt.Errorf("no story %s in the ledger", id))
		}
		if it.Finished() == "" {
			return nil, refused(fmt.Errorf("%s is %s; only done or cancelled stories are archived", id, describeState(states[id])))
		}
		named[id] = true
	}

	paths := map[string]bool{}
	stories := filepath.Join(project, "stories")
	err := filepath.WalkDir(stories, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && p == stories {
			return fs.SkipDir
		}
		if err != nil || d.IsDir() || !d.Type().IsRegular() || !strings.HasSuffix(d.Name(), ".md") || strings.HasPrefix(d.Name(), ".") {
			return err
		}
		if rel, err := filepath.Rel(repo, p); err == nil && filepath.IsLocal(rel) {
			paths[filepath.ToSlash(rel)] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for p, it := range bySource {
		if it.Finished() != "" || named[it.ID] {
			if _, err := os.Lstat(filepath.Join(repo, filepath.FromSlash(p))); err == nil {
				paths[p] = true
			}
		}
	}

	var out []archiveLine
	seen := map[string]bool{}
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		l := decideArchive(s, repo, p, bySource[p], states)
		if len(named) > 0 && !named[l.ID] && (bySource[p] == nil || !named[bySource[p].ID]) {
			continue
		}
		// The file answers for the item raised from it too, even when it no
		// longer parses (l.ID empty), so that item gets no second line.
		seen[l.ID] = true
		if it := bySource[p]; it != nil {
			seen[it.ID] = true
		}
		out = append(out, l)
	}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		it := s.Items[id]
		where := "it was not raised from a file"
		if p, ok := checkoutPath(it.Source); ok {
			where = "its file " + p + " is not in the working tree"
		} else if it.Source != "" && it.Source != "-" {
			where = "it was raised from " + it.Source + ", outside this checkout"
		}
		out = append(out, archiveLine{ID: id, State: it.Finished(), Keep: "nothing to archive: " + where})
	}
	return out, nil
}

// decideArchive decides for the file at p (repository-relative), whose path
// the item raised (nil when none was raised from it).
func decideArchive(s *factory.State, repo, p string, raised *factory.Item, states map[string]frame.Story) archiveLine {
	l := archiveLine{Path: p}
	abs := filepath.Join(repo, filepath.FromSlash(p))
	info, err := os.Lstat(abs)
	if err != nil {
		l.Keep = err.Error()
		return l
	}
	if !info.Mode().IsRegular() {
		l.Keep = "not a regular file"
		return l
	}
	if l.data, err = os.ReadFile(abs); err != nil {
		l.Keep = err.Error()
		return l
	}
	cur, err := factory.ParseStory(l.data)
	if err != nil {
		l.Keep = "does not parse as a story: " + err.Error()
		return l
	}
	it := raised
	if it == nil && cur.ID != "" {
		it = s.Items[cur.ID]
		if it == nil || it.Kind != factory.StoryKind {
			l.Keep = "no ledger item " + cur.ID + " (the id the file carries)"
			return l
		}
	}
	if it == nil {
		l.Keep = "no ledger item: no story was raised from this path and the file carries no id"
		return l
	}
	l.ID = it.ID
	if err := cur.Holds(it); err != nil {
		l.Keep = err.Error()
		return l
	}
	if l.State = it.Finished(); l.State == "" {
		l.Keep = it.ID + " is " + describeState(states[it.ID]) + "; only done or cancelled stories are archived"
	}
	return l
}

// describeState is a story's frame state and, when placed, its station.
func describeState(r frame.Story) string {
	state := cmp.Or(r.State, "unknown")
	if r.Station != "" {
		state += " at " + r.Station
	}
	return state
}

// checkoutPath is source as a path inside the checkout, when it is one: a
// relative, local path ("-" for stdin and absolute paths are not).
func checkoutPath(source string) (string, bool) {
	if source == "" || source == "-" || filepath.IsAbs(filepath.FromSlash(source)) || !filepath.IsLocal(filepath.FromSlash(source)) {
		return "", false
	}
	return filepath.ToSlash(filepath.Clean(filepath.FromSlash(source))), true
}

// storyArchive is satelle story archive [--dry-run] [ID...]: it deletes the
// files of finished stories from the working tree, one line per file, and
// writes nothing to the ledger. Committing the removal is the caller's.
func storyArchive(args []string, g globals) error {
	flags := flag.NewFlagSet("story archive", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dryRun := flags.Bool("dry-run", false, "print what would be archived and delete nothing")
	var ids []string
	for len(args) > 0 {
		if err := flags.Parse(args); err != nil {
			return errors.New(archiveUsage)
		}
		args = flags.Args()
		if len(args) > 0 {
			ids, args = append(ids, args[0]), args[1:]
		}
	}
	dir, project, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	if project == "" {
		return errors.New("story archive needs the control checkout: run it inside the repository whose .satelle/ holds satelle.toml")
	}
	repo, err := filepath.Abs(filepath.Dir(project))
	if err != nil {
		return err
	}
	s, _, err := readLedger(dir)
	if err != nil {
		return err
	}
	lines, err := planArchive(s, repo, filepath.Join(repo, filepath.Base(project)), ids)
	if err != nil {
		return err
	}
	archived := 0
	for _, l := range lines {
		if l.Keep == "" && !*dryRun {
			if err := removeIfUnchanged(filepath.Join(repo, filepath.FromSlash(l.Path)), l.data); err != nil {
				l.Keep = err.Error()
			}
		}
		if l.Keep == "" {
			archived++
		}
		fmt.Println(l)
	}
	switch {
	case *dryRun:
		fmt.Printf("dry run: %d story files would be archived; nothing was deleted\n", archived)
	case archived > 0:
		fmt.Printf("archived %d story files; the ledger holds them (satelle story export ID writes one out again); commit the removal\n", archived)
	default:
		fmt.Println("archived 0 story files")
	}
	return nil
}

// removeIfUnchanged deletes path if it still holds data.
func removeIfUnchanged(path string, data []byte) error {
	now, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(now, data) {
		return errors.New("the file changed while it was archived; it is kept")
	}
	return os.Remove(path)
}

// finishedStoryFiles counts the files story archive would delete, for
// doctor's advisory.
func finishedStoryFiles(s *factory.State, project string) int {
	repo, err := filepath.Abs(filepath.Dir(project))
	if err != nil {
		return 0
	}
	lines, err := planArchive(s, repo, filepath.Join(repo, filepath.Base(project)), nil)
	if err != nil {
		return 0
	}
	n := 0
	for _, l := range lines {
		if l.Keep == "" {
			n++
		}
	}
	return n
}

// archiveAdvisory is doctor's line for finished stories' files, "" when none.
func archiveAdvisory(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("advisory: %d done or cancelled stories' files are still in the working tree; the ledger holds them: satelle story archive removes them (--dry-run lists them first), so the tracked directory holds active and backlog stories", n)
}

// storyExport is satelle story export ID [--out FILE]: the story file
// rendered from the ledger, to stdout or a new FILE (never overwritten).
func storyExport(args []string, g globals) error {
	flags := flag.NewFlagSet("story export", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	out := flags.String("out", "", "write the story file here (a new file) instead of stdout")
	if len(args) == 0 || strings.HasPrefix(args[0], "-") || flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		return errors.New(exportUsage)
	}
	id := args[0]
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	s, _, err := readLedger(dir)
	if err != nil {
		return err
	}
	data, err := exportStory(s, id)
	if err != nil {
		return err
	}
	if *out == "" {
		_, err = os.Stdout.Write(data)
		return err
	}
	f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return refused(fmt.Errorf("%s exists; export writes a new file only", *out))
		}
		return err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "wrote %s to %s\n", id, *out)
	return nil
}

// exportStory renders story id from the ledger and checks that the file
// parses back to the item's fields and criteria.
func exportStory(s *factory.State, id string) ([]byte, error) {
	it := s.Items[id]
	if it == nil || it.Kind != factory.StoryKind {
		return nil, refused(fmt.Errorf("no story %s in the ledger", id))
	}
	var shape kernel.Shape
	if k, _ := s.Policy.Shape(it.Kind); k != nil {
		shape = *k
	}
	data := factory.StoryFromItem(it, shape).Render()
	if err := sameStory(it, shape, data); err != nil {
		return nil, fmt.Errorf("cannot export %s: %w", id, err)
	}
	return data, nil
}

// sameStory checks that a story file parses back to the item's fields and
// criteria. Only the criteria section of an item raised without a body may
// differ in text: it is written numbered from the item's criteria. An item
// that holds no criteria (one never placed under the shape: a bootstrap story
// recorded as done, one raised before the shape was applied, one cancelled
// in backlog) is checked by its fields alone, which keep its criteria text.
func sameStory(it *factory.Item, shape kernel.Shape, data []byte) error {
	back, err := factory.ParseStory(data)
	if err != nil {
		return fmt.Errorf("the story file does not parse: %w", err)
	}
	fields := back.Fields()
	hasCriteria := shape.Criteria != "" && len(it.Criteria) > 0
	criteria := ""
	if _, raw := it.Fields["body"]; !raw && hasCriteria {
		criteria = kernel.SectionField(shape.Criteria)
	}
	for k, v := range it.Fields {
		if k != criteria && fields[k] != v {
			return fmt.Errorf("the story file does not keep field %q", k)
		}
	}
	if back.ID != it.ID || back.Member != cmp.Or(it.Member, "self") || back.Workflow != it.Workflow ||
		back.Category != it.Category || !slices.Equal(back.Tags, it.Tags) {
		return errors.New("the story file does not keep the front matter")
	}
	if hasCriteria && !slices.Equal(factory.Criteria(shape, fields), it.Criteria) {
		return errors.New("the story file does not keep the criteria")
	}
	return nil
}
