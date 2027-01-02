package pages

import (
	"cmp"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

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
	i, err := h.recorded(r, r.PathValue("issue"))
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	h.page("issue", func(*kept, *http.Request) (string, any, bool) { return i.Place + ": " + i.Words, i, true })(w, r)
}

func (h *Pages) toActions(w http.ResponseWriter, r *http.Request) {
	f, err := h.find(r.Context(), r.PathValue("factory"), engine.RightSee)
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	http.Redirect(w, r, Address(f.ID)+atActions, http.StatusFound)
}

func sought(path, words string) string {
	if words == "" {
		return path
	}
	return queried(path, "q", words)
}

func (p page) Sought() string {
	if p.head != nil {
		return p.head.words
	}
	if l, ok := p.Content.(*list); ok {
		return l.Words
	}
	words := p.query.Get("q")
	if words == "" && p.within != nil {
		words = p.within.query.Get("q")
	}
	return strings.TrimSpace(within(words, longest))
}

func (h *Pages) search(stories http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		words := strings.TrimSpace(r.URL.Query().Get("q"))
		id := strings.ToLower(words)
		if anIssue.MatchString(id) {
			switch _, err := h.recorded(r, id); {
			case err == nil:
				http.Redirect(w, r, sought(Address(r.PathValue("factory"))+atIssues+"/"+id, words), http.StatusFound)
				return
			case !errors.Is(err, ErrNotFound):
				h.site.Fault(w, r, err)
				return
			}
		}
		if number, err := strconv.ParseUint(id, 10, 64); err == nil {
			found := false
			_, err := h.read(r.Context(), r.PathValue("factory"), engine.RightSee, func(_ Factory, k *kept) (Answer, error) {
				found = k.troubleOf(number) != nil
				return Answer{}, nil
			})
			if err != nil {
				h.unread(w, r, "stories", err)
				return
			}
			if found {
				http.Redirect(w, r, sought(Address(r.PathValue("factory"))+demandAt(number), words), http.StatusFound)
				return
			}
		}
		stories(w, r)
	}
}

func (page) Recorded(i cloud.Issue) []field {
	fields := []field{{Label: "ID", Copy: i.ID}, {Label: "Kind", Text: cmp.Or(kinds[i.Kind], i.Kind)}, {Label: "Where", Text: i.Place}, {Label: "Says", Text: i.Words}, {Label: "Costs", Text: costs[i.Level]}, {Label: "Began", At: i.Began}}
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
