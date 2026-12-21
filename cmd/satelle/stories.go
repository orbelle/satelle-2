package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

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
	const use = "usage: satelle story template [KIND] [--member M] (default kind story, member self)"
	kind, member := factory.StoryKind, ""
	kindGiven := false
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--member" && i+1 < len(args) && member == "":
			member = args[i+1]
			i++
		case strings.HasPrefix(a, "--member=") && member == "":
			member = strings.TrimPrefix(a, "--member=")
		case strings.HasPrefix(a, "-") || kindGiven:
			return errors.New(use)
		default:
			kind, kindGiven = a, true
		}
	}
	s, _, err := readLedger(g.dir)
	if err != nil {
		return err
	}
	shape, policy := s.Policy.Shape(kind)
	if shape == nil && kind != factory.StoryKind {
		return refused(fmt.Errorf("no applied policy declares kind %q in .satelle/kinds/ (declared: %s)", kind, strings.Join(s.Policy.ShapeKinds(), ", ")))
	}
	if member != "" && s.Policy != nil {
		if _, ok := s.Policy.Members[member]; !ok {
			return refused(fmt.Errorf("member %q is not declared in the applied policy (members: %s)", member, strings.Join(slices.Sorted(maps.Keys(s.Policy.Members)), ", ")))
		}
	}
	_, err = os.Stdout.Write(factory.MemberStoryTemplate(kind, shape, policy, cmp.Or(member, "self"), s.Policy.MemberServices(cmp.Or(member, "self"))))
	return err
}

// tagFlags collects a repeated --tag.
type tagFlags []string

func (t *tagFlags) String() string     { return strings.Join(*t, ",") }
func (t *tagFlags) Set(v string) error { *t = append(*t, v); return nil }

const storyListUsage = "usage: satelle story list [--state S] [--station S] [--member M] [--kind K] [--tag T]... [--category C] " +
	"[--raised-by P] [--mine] [--q TEXT] [--id PREFIX] [--sort activity|id|raised] [--limit N] [--cursor C] [--all] [--json]"

func storyList(args []string, g globals) error {
	flags := flag.NewFlagSet("story list", flag.ContinueOnError)
	var q frame.Query
	var tags tagFlags
	flags.Var(&tags, "tag", "only stories carrying this tag (repeat: all of them)")
	flags.StringVar(&q.Category, "category", "", "only stories of this category")
	flags.StringVar(&q.State, "state", "", "only stories in this state ("+strings.Join(frame.States, ", ")+"), or inbox")
	flags.StringVar(&q.Station, "station", "", "only stories at this station")
	flags.StringVar(&q.Member, "member", "", "only stories of this member")
	flags.StringVar(&q.Kind, "kind", "", "only items of this kind")
	flags.StringVar(&q.RaisedBy, "raised-by", "", "only stories this principal raised")
	mine := flags.Bool("mine", false, "only stories I raised or hold")
	flags.StringVar(&q.Q, "q", "", "only stories whose title contains this text")
	flags.StringVar(&q.ID, "id", "", "only stories whose id starts with this prefix")
	flags.StringVar(&q.Sort, "sort", frame.SortActivity, "order: "+strings.Join(frame.Sorts, ", "))
	flags.IntVar(&q.Limit, "limit", 0, fmt.Sprintf("rows per page, at most %d (0: every row)", frame.MaxLimit))
	flags.StringVar(&q.Cursor, "cursor", "", "the next page's cursor a paged list printed")
	asJSON := flags.Bool("json", false, "print the rows as JSON")
	all := flags.Bool("all", false, "on a replica, list from the hub's full fold, finished stories included")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return errors.New(storyListUsage)
	}
	q.Tags = tags
	inbox := q.State == inboxState
	if inbox {
		q.State = ""
	} else if q.State != "" {
		if err := frame.CheckState(q.State); err != nil {
			return fmt.Errorf("%w, or inbox", err)
		}
	}
	s, _, replica, err := listLedger(g.dir, *all)
	if err != nil {
		return err
	}
	if *mine {
		if q.Mine, err = mePrincipal(s, g.actor); err != nil {
			return err
		}
	}
	page, err := frame.List(s, q, time.Now())
	if err != nil {
		return err
	}
	rows := page.Rows
	if replica && !*all && (len(tags) > 0 || q.Category != "") {
		rows = slices.DeleteFunc(rows, func(r frame.Row) bool { return r.State == frame.Done || r.State == frame.Cancelled })
		fmt.Fprintln(os.Stderr, "satelle: --tag and --category match active stories here; finished stories are filtered with --all")
	}
	if inbox {
		rows = slices.DeleteFunc(rows, func(r frame.Row) bool { return r.Inbox == "" })
	}
	if page.Next != "" {
		fmt.Fprintf(os.Stderr, "satelle: more stories: --cursor %s\n", page.Next)
	}
	if *asJSON {
		return printJSON(rows)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	if inbox {
		fmt.Fprintln(w, "ID\tINBOX\tREVISION\tCATEGORY\tTAGS\tTITLE")
		for _, r := range rows {
			fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\t%s\n", r.ID, r.Inbox, r.Revision, dash(r.Category), dash(strings.Join(r.Tags, ",")), r.Title)
		}
		return w.Flush()
	}
	if q.State == frame.Unconfirmed {
		fmt.Fprintln(w, "ID\tRAISED BY\tRAISED\tFOLLOW-UP OF\tCATEGORY\tTAGS\tTITLE")
		for _, r := range rows {
			parent := "-"
			if f := r.FollowUpOf; f != nil {
				parent = f.ID + " (" + f.State + ")"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, dash(r.RaisedBy), dash(r.Raised), parent, dash(r.Category), dash(strings.Join(r.Tags, ",")), r.Title)
		}
		return w.Flush()
	}
	fmt.Fprintln(w, "ID\tSTATE\tSTATION\tCATEGORY\tTAGS\tACS\tTITLE")
	for _, r := range rows {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n", r.ID, r.State, dash(r.Station), dash(r.Category), dash(strings.Join(r.Tags, ",")), r.Criteria, r.Title)
	}
	return w.Flush()
}

func mePrincipal(s *factory.State, actor string) (string, error) {
	if actor != "" {
		return actor, nil
	}
	owner, err := localOwner()
	if err != nil {
		return "", err
	}
	principal := ""
	for name, p := range s.Authority {
		if p.OSUser == owner.OSUser {
			if principal != "" {
				return "", errors.New("multiple principals for this user; specify --actor")
			}
			principal = name
		}
	}
	if principal == "" {
		return "", errors.New("no principal for this user; specify --actor")
	}
	return principal, nil
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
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
