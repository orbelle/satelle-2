package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// storyDoneWriteBack writes state = "done" and revision into the story file
// the item was raised from, so file and ledger agree (appendix A.2).
func storyDoneWriteBack(f interface {
	Snapshot() (*factory.State, error)
}, project, id, revision string) error {
	s, err := f.Snapshot()
	if err != nil {
		return err
	}
	it := s.Items[id]
	if it == nil || it.Source == "" || it.Source == "-" {
		return errors.New("the story was not raised from a file")
	}
	path := it.Source
	if !filepath.IsAbs(path) {
		if project == "" {
			return fmt.Errorf("cannot place %s without a .satelle project", path)
		}
		path = filepath.Join(filepath.Dir(project), filepath.FromSlash(path))
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// The path may now hold another story (reused after this one moved):
	// only the file that is this story is written.
	cur, err := factory.ParseStory(data)
	if err != nil {
		return fmt.Errorf("%s no longer parses as a story: %w", path, err)
	}
	switch {
	case cur.ID != "" && cur.ID != id:
		return fmt.Errorf("%s now holds story %s, not %s", path, cur.ID, id)
	case cur.ID == "" && it.SourceDigest != "" && !cur.HasDigest(it.SourceDigest):
		return fmt.Errorf("%s no longer holds the story raised from it (its content changed)", path)
	}
	return writeBackDone(path, info, data, revision)
}

// advisoryCommand is satelle advisory accept KEY --why TEXT.
func advisoryCommand(args []string, g globals) error {
	const use = "usage: satelle advisory accept KEY --why REASON (KEY is the CODE@FILE:LOCATION validate prints; the owner, a person, accepts)"
	if len(args) < 2 || args[0] != "accept" {
		return errors.New(use)
	}
	flags := flag.NewFlagSet("advisory accept", flag.ContinueOnError)
	why := flags.String("why", "", "why the advisory is acceptable")
	if err := flags.Parse(args[2:]); err != nil || flags.NArg() != 0 {
		return errors.New(use)
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := openLedger(dir, g.actor)
	if err != nil {
		return err
	}
	if err := f.AcceptAdvisory(actor, args[1], *why); err != nil {
		return refused(err)
	}
	fmt.Printf("advisory %s accepted by %s: %s\n", args[1], actor, *why)
	return nil
}

func acceptedNote(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" (%d more accepted by the owner)", n)
}

// printAdvisories prints the advisories not yet accepted, each with the key
// that accepts it, and returns the count shown and the count accepted.
func printAdvisories(ds kernel.Diagnostics, s *factory.State) (shown, accepted int) {
	var isAccepted func(string) bool
	if s != nil {
		isAccepted = s.IsAccepted
	}
	rest, accepted := ds.Unaccepted(isAccepted)
	for _, d := range rest {
		if d.Severity == kernel.SeverityWarning {
			fmt.Printf("%s\n  accept: satelle advisory accept '%s' --why REASON\n", d, d.Key())
			shown++
		} else {
			fmt.Println(d)
		}
	}
	return shown, accepted
}
