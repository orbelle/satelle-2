package pages

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const atIssues = "issues"

var (
	anIssue = regexp.MustCompile(`^iss_[0-9a-f]{8}$`)

	kinds = map[string]string{"away": "a machine takes no work", "lacks": "a machine lacks something", "limit": "an agent is at its limit", "fails": "an agent cannot be reached",
		"room": "work waits for a place", "full": "the backlog is full", "nowhere": "no machine can do a step", "message": "a message is not sent", "still": "a queue stands still", "parked": "a parked step stands still"}
	costs = []string{"costs nothing now", "slows the work", "stops the work"}
)

type looked struct {
	at    string
	lates []int64
}

type overs struct {
	issues []cloud.Issue
	part
}

func (p page) issueAt(id string) string { return p.Base + viewAt(atIssues, id) }

func (i issue) kind() string {
	switch {
	case strings.HasPrefix(i.Key, "issue-step-"):
		return "nowhere"
	case strings.HasPrefix(i.Key, "issue-queue-"):
		return "still"
	}
	kind, _, _ := strings.Cut(strings.TrimPrefix(i.Key, "issue-"), "-")
	return kind
}

func (i issue) now() cloud.Issue {
	var says []string
	for _, text := range []string{i.Trouble, i.Follows, i.Reason} {
		if text != "" {
			says = append(says, text)
		}
	}
	now := i.record
	now.Key, now.Kind, now.Level = i.Key, i.kind(), i.Level
	now.Place, now.Words = strings.ReplaceAll(i.where(), "\x00", ""), strings.ReplaceAll(strings.Join(says, ": "), "\x00", "")
	return now
}

func (h *Pages) clear(w http.ResponseWriter, r *http.Request) {
	f, err := h.find(r.Context(), r.PathValue("factory"), engine.RightSee)
	id, stays := r.PathValue("issue"), false
	if err == nil {
		level, unread := strconv.Atoi(r.PostFormValue("level"))
		if err = errNotWhole; unread == nil && level >= 0 && level <= slows {
			err = h.source.Clear(r.Context(), f.ID, id, level)
		}
		if err == nil {
			stays, err = h.stays(r, id, level)
		}
	}
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	to := Address(f.ID) + atNow
	if stays {
		at, _ := url.Parse(sameView(r, Address(f.ID)+viewAt(atIssues, id)))
		q := at.Query()
		q.Set("stays", "1")
		at.RawQuery = q.Encode()
		to = at.String()
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (h *Pages) stays(r *http.Request, id string, level int) (stays bool, err error) {
	record, err := h.recorded(r, id)
	if err != nil || !record.Ended.IsZero() {
		return false, err
	}
	record.Cleared = record.Level <= level
	_, err = h.read(r.Context(), r.PathValue("factory"), engine.RightSee, func(_ Factory, k *kept) (Answer, error) {
		if err := h.meets(r.Context(), k); err != nil {
			return Answer{}, err
		}
		seen, _ := parted(k.found(time.Now()), []cloud.Issue{record})
		stays = len(seen) != 0
		return Answer{}, nil
	})
	return stays, err
}

func (h *Pages) recorded(r *http.Request, id string) (i cloud.Issue, err error) {
	factory := r.PathValue("factory")
	if !anIssue.MatchString(id) || !h.source.Access(r.Context(), factory).May(engine.RightSee) {
		return i, ErrNotFound
	}
	if i, err = h.source.Issue(r.Context(), factory, id); errors.Is(err, cloud.ErrNotFound) {
		err = ErrNotFound
	}
	return i, err
}

func (h *Pages) issue(w http.ResponseWriter, r *http.Request) {
	c, err := h.trouble(r)
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	h.page("issue", func(*kept, *http.Request) (string, any, bool) { return c.ID, c, true })(w, r)
}

func (h *Pages) trouble(r *http.Request) (c trouble, err error) {
	factory, id := r.PathValue("factory"), r.PathValue("issue")
	if h.source.Access(r.Context(), factory).May(engine.RightSee) {
		open := h.source.Issues(r.Context(), factory)
		if n := slices.IndexFunc(open, func(i cloud.Issue) bool { return i.ID == id }); n >= 0 {
			return trouble{Issue: open[n], open: true}, nil
		}
	}
	if c.Issue, err = h.recorded(r, id); err != nil {
		return c, err
	}
	in := address{path: atIssues, query: url.Values{}}
	if a, ok := (&kept{}).listIn(r.URL.Query().Get(inList)); ok {
		in = a
	}
	if in.path != atIssues {
		return c, nil
	}
	first := max(0, (pageOf(in.query)-1)*rows-1)
	all, err := h.source.Ended(r.Context(), factory, first, rows+2)
	n := slices.IndexFunc(all, func(i cloud.Issue) bool { return i.ID == id })
	c.before, c.after = around(n, len(all), func(i int) string {
		return listedIn(viewAt(atIssues, all[i].ID), address{atIssues, url.Values{"page": {strconv.Itoa((first+i)/rows + 1)}}}.String())
	})
	return c, err
}

func pageOf(q url.Values) int {
	at, _ := strconv.Atoi(q.Get("page"))
	return min(max(at, 1), 1<<20)
}

func (h *Pages) ended(w http.ResponseWriter, r *http.Request) {
	factory, query := r.PathValue("factory"), r.URL.Query()
	if !h.source.Access(r.Context(), factory).May(engine.RightSee) {
		h.site.Fault(w, r, ErrNotFound)
		return
	}
	at := pageOf(query)
	all, err := h.source.Ended(r.Context(), factory, (at-1)*rows, rows+1)
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	p := overs{all, part{Number: at, Newer: at - 1, name: "page", query: query}}
	if len(all) > rows {
		p.issues, p.Older = all[:rows], at+1
	}
	h.page("issues", func(*kept, *http.Request) (string, any, bool) { return "Ended issues", p, true })(w, r)
}

func (h *Pages) search(stories http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
		if anIssue.MatchString(id) {
			switch _, err := h.recorded(r, id); {
			case err == nil:
				http.Redirect(w, r, Address(r.PathValue("factory"))+atIssues+"/"+id, http.StatusFound)
				return
			case !errors.Is(err, ErrNotFound):
				h.site.Fault(w, r, err)
				return
			}
		}
		stories(w, r)
	}
}

func (page) recorded(i cloud.Issue) []field {
	fields := []field{{Label: "Kind", Text: cmp.Or(kinds[i.Kind], i.Kind)}, {Label: "Where", Text: i.Place}, {Label: "Says", Text: i.Words}, {Label: "Costs", Text: costs[i.Level]}, {Label: "Began", At: i.Began}}
	if len(i.Entries) != 0 {
		since := field{Label: "Since then"}
		for _, e := range i.Entries {
			says := "got " + e.What + ": it " + costs[e.Level]
			if e.What == cloud.IssueCleared {
				says = "cleared by " + e.Who
			}
			since.List = append(since.List, point{Text: says, Note: e.At.UTC().Format("2006-01-02 15:04") + " UTC"})
		}
		fields = append(fields, since)
	}
	if !i.Ended.IsZero() {
		fields = append(fields, field{Label: "Ended", At: i.Ended})
	}
	return fields
}

func (p page) Past() table {
	t, all := p.table("ended", fmt.Sprintf("No issue has ended in the last %d days.", cloud.IssueLife/day)), p.Content.(overs)
	t.lists()
	t.part = all.part
	for _, i := range all.issues {
		t.Rows = append(t.Rows, row{Key: i.ID, Value: i.ID, path: viewAt(atIssues, i.ID), Cells: inPlaces(cell{ID: i.ID}, plain(chip{Text: issueEnded}), cell{Names: [][]chip{named(mendNobody)}},
			cell{Href: p.link(viewAt(atIssues, i.ID)), Title: i.Place + ": " + i.Words}, p.age(i.Began))})
	}
	return t
}

func (h *Pages) Run(ctx context.Context, log *log.Logger) {
	seen, failed := map[watched]looked{}, false
	for {
		err := h.settles(ctx, seen)
		if ctx.Err() != nil {
			return
		}
		if err != nil && !failed {
			log.Printf("the issues of a factory cannot be recorded now, and it is tried again every %s: %v", pause, err)
		}
		failed = err != nil
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

func (h *Pages) settles(ctx context.Context, seen map[watched]looked) (err error) {
	open := map[watched]bool{}
	listed := h.source.Watched(ctx, func(ctx context.Context, factory string) {
		key := watched{h.source.Account(ctx), factory}
		open[key] = true
		last, fault := h.settle(ctx, factory, seen[key])
		if seen[key] = last; !errors.Is(fault, cloud.ErrNotFound) && !errors.Is(fault, ErrNotFound) {
			err = cmp.Or(err, fault)
		}
	})
	if listed != nil {
		return listed
	}
	maps.DeleteFunc(seen, func(key watched, _ looked) bool { return !open[key] })
	return err
}

func (h *Pages) settle(ctx context.Context, factory string, last looked) (looked, error) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	seen, err := h.source.Look(ctx, factory)(ctx)
	if err != nil {
		return looked{}, err
	}
	now := time.Now()
	at := func(lates []int64) string { return now.Format("15:04 ") + mark(seen, false, true, lates, now) }
	if last.at == at(last.lates) {
		return last, nil
	}
	open, turn, err := h.source.Noting(ctx, factory)
	if err != nil {
		return looked{}, err
	}
	noted, lates := true, []int64(nil)
	_, err = h.read(ctx, factory, engine.RightSee, func(_ Factory, k *kept) (Answer, error) {
		if err := h.meets(ctx, k); err != nil {
			return Answer{}, err
		}
		lates = k.status.lates()
		begun, changed, ended := compared(open, k.found(now), k.led)
		if len(begun)+len(changed)+len(ended) == 0 {
			return Answer{}, nil
		}
		noted, err = h.source.Note(ctx, factory, turn, begun, changed, ended)
		return Answer{}, err
	})
	if err != nil || !noted {
		return looked{}, err
	}
	return looked{at(lates), lates}, nil
}

func compared(open []cloud.Issue, found []issue, led bool) (begun, changed, ended []cloud.Issue) {
	for _, i := range found {
		n := slices.IndexFunc(open, func(o cloud.Issue) bool { return o.Key == i.Key })
		if n < 0 {
			begun = append(begun, i.now())
			continue
		}
		i.record = open[n]
		now, was := i.now(), open[n]
		switch {
		case now.Level > was.Level:
			now.Entries = []cloud.IssueEntry{{What: cloud.IssueWorse, Level: now.Level}}
		case now.Level < was.Level:
			now.Entries = []cloud.IssueEntry{{What: cloud.IssueBetter, Level: now.Level}}
		case now.Place == was.Place && now.Words == was.Words:
			continue
		}
		changed = append(changed, now)
	}
	for _, o := range open {
		if led && !slices.ContainsFunc(found, func(i issue) bool { return i.Key == o.Key }) {
			ended = append(ended, o)
		}
	}
	return begun, changed, ended
}
