package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

// storyStates are the states a frame gives a story (SPEC 16).
var storyStates = []string{"queued", "running", "gates", "waiting", "approval", "held", "escaped", "done", "cancelled", inboxState}

const inboxState = "inbox"

// readLedger opens the ledger for a read: no principal is needed.
func readLedger(dir string) (*factory.State, string, error) {
	dir, project, err := ledgerPaths(dir)
	if err != nil {
		return nil, "", err
	}
	f, err := openReader(dir)
	if err != nil {
		return nil, "", err
	}
	age, _ := f.Age()
	s, err := f.Snapshot()
	if err == nil && f.Local == nil && !f.stale.Load() && age < 2*time.Second {
		fmt.Fprintf(os.Stderr, "satelle: cached replica (age %s); satelle sync for the latest head\n", age.Round(time.Millisecond))
	}
	return s, project, err
}

// storyTemplate prints a fill-in file for KIND (default story) from the
// applied policy's kinds/ declaration, or the minimal story file before any
// policy declares one.
func storyTemplate(args []string, g globals) error {
	const use = "usage: satelle story template [KIND] (default kind story)"
	if len(args) > 1 || len(args) == 1 && strings.HasPrefix(args[0], "-") {
		return errors.New(use)
	}
	kind := factory.StoryKind
	if len(args) == 1 {
		kind = args[0]
	}
	s, _, err := readLedger(g.dir)
	if err != nil {
		return err
	}
	shape, policy := s.Policy.Shape(kind)
	if shape == nil && kind != factory.StoryKind {
		return refused(fmt.Errorf("no applied policy declares kind %q in .satelle/kinds/ (declared: %s)", kind, strings.Join(s.Policy.ShapeKinds(), ", ")))
	}
	_, err = os.Stdout.Write(factory.StoryTemplate(kind, shape, policy))
	return err
}

// tagFlags collects a repeated --tag.
type tagFlags []string

func (t *tagFlags) String() string     { return strings.Join(*t, ",") }
func (t *tagFlags) Set(v string) error { *t = append(*t, v); return nil }

// storyList prints the stories the frame shows, filtered by every --tag
// given, --category and --state, reading only the ledger.
func storyList(args []string, g globals) error {
	flags := flag.NewFlagSet("story list", flag.ContinueOnError)
	var tags tagFlags
	flags.Var(&tags, "tag", "only stories carrying this tag (repeat: all of them)")
	category := flags.String("category", "", "only stories of this category")
	state := flags.String("state", "", "only stories in this state ("+strings.Join(storyStates, ", ")+")")
	asJSON := flags.Bool("json", false, "print the frame rows as JSON")
	all := flags.Bool("all", false, "on a replica, list from the hub's full fold, finished stories included")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return errors.New("usage: satelle story list [--tag T]... [--category C] [--state S] [--all] [--json]")
	}
	if *state != "" && !slices.Contains(storyStates, *state) {
		return fmt.Errorf("unknown state %q; states: %s", *state, strings.Join(storyStates, ", "))
	}
	s, project, replica, err := listLedger(g.dir, *all)
	if err != nil {
		return err
	}
	set := frame.Settings{}
	if project != "" && s.Policy == nil {
		if cfg, err := readSettings(project); err == nil && cfg != nil {
			set.Factory, set.Mode = cfg.Name, cfg.Mode
		}
	}
	rows := frame.Build(s, set).Stories
	if replica && !*all && (len(tags) > 0 || *category != "") {
		rows = slices.DeleteFunc(rows, func(r frame.Story) bool { return r.State == "done" || r.State == "cancelled" })
		fmt.Fprintln(os.Stderr, "satelle: --tag and --category match active stories here; finished stories are filtered with --all")
	}
	rows = filterStories(rows, tags, *category, *state)
	if *asJSON {
		return printJSON(rows)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	if *state == inboxState {
		fmt.Fprintln(w, "ID\tINBOX\tREVISION\tCATEGORY\tTAGS\tTITLE")
		for _, r := range rows {
			fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\t%s\n", r.ID, r.Inbox, r.Revision, dash(r.Category), dash(strings.Join(r.Tags, ",")), r.Title)
		}
		return w.Flush()
	}
	fmt.Fprintln(w, "ID\tSTATE\tSTATION\tCATEGORY\tTAGS\tACS\tTITLE")
	for _, r := range rows {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n", r.ID, r.State, dash(r.Station), dash(r.Category), dash(strings.Join(r.Tags, ",")), r.Criteria, r.Title)
	}
	return w.Flush()
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// filterStories keeps the rows carrying every tag, the category and the
// state given ("" matches any).
func filterStories(rows []frame.Story, tags []string, category, state string) []frame.Story {
	out := []frame.Story{}
	for _, r := range rows {
		if category != "" && r.Category != category || state == inboxState && r.Inbox == "" || state != "" && state != inboxState && r.State != state {
			continue
		}
		if slices.ContainsFunc(tags, func(t string) bool { return !slices.Contains(r.Tags, t) }) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func listLedger(dir string, all bool) (*factory.State, string, bool, error) {
	paths, project, err := ledgerPaths(dir)
	if err != nil {
		return nil, "", false, err
	}
	r, err := openReader(paths)
	if err != nil {
		return nil, "", false, err
	}
	if !all {
		s, project, err := readLedger(dir)
		return s, project, r.Local == nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s, err := r.HubSnapshot(ctx)
	return s, project, r.Local == nil, err
}
