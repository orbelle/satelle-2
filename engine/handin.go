package engine

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpHanded   = "engine.handed"
	OpReceived = "engine.received"
)

var NoBranches error = Refusal("this factory takes no commit with a request: its workflows name no requests.branches")

type Code struct {
	Repository string
	Branch     string
	Commit     string
	Fork       string `json:",omitempty"`
}

func (c Code) String() string {
	said := fmt.Sprintf("commit %s of branch %s of repository %s", c.Commit, c.Branch, c.Repository)
	if c.Fork != "" {
		said += ", from the fork " + c.Fork
	}
	return said
}

type Reading struct {
	Author    string   `json:",omitempty"`
	Files     []string `json:",omitempty"`
	Substrate []string `json:",omitempty"`
	Base      string   `json:",omitempty"`
	Unread    string   `json:",omitempty"`
	Late      string   `json:",omitempty"`
}

type Handed struct {
	Code
	By   string
	At   time.Time
	Seq  uint64
	Read bool
	Reading
}

func (h Handed) Usable() bool { return h.Read && h.Unread == "" && h.Late == "" }

type Draft struct {
	Request string
	Handed
	Takes []Take `json:",omitempty"`
}

type Drafted struct {
	Seq     uint64
	Onto    string
	Commit  string
	Kept    []string `json:",omitempty"`
	Changed []string `json:",omitempty"`
	Left    []string `json:",omitempty"`
	Clashed []string `json:",omitempty"`
}

type Take struct {
	Drafted
	Step    string
	Verdict Verdict
	Reason  string
	At      time.Time
}

func (d Draft) Taken() (last Take, ok bool) {
	for _, t := range slices.Backward(d.Takes) {
		if t.Seq == d.Seq {
			return t, true
		}
	}
	return last, false
}

type handedIn struct {
	Code
	For string `json:",omitempty"`
}

type received struct {
	Of   uint64
	From string    `json:",omitempty"`
	Code *Code     `json:",omitempty"`
	By   string    `json:",omitempty"`
	At   time.Time `json:",omitzero"`
	Reading
}

func RaisedBy(it *Item, name string) bool {
	return it != nil && !it.IsTask() && it.Trial == nil && name != "" && (it.Raised.For == name || it.Raised.Kind == ledger.KindPerson && it.Raised.By == name)
}

func (s Step) codes() bool { return s.Agent != "" && len(s.Writes) != 0 }

func (a Action) Codes() bool { return a.Kind == KindAgent && a.Gate == "" && len(a.Writes) != 0 }

var (
	wholeCommit = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	withScheme  = regexp.MustCompile(`^([^:/]+)://([^/]*)`)
)

func addressFault(address string) string {
	at := withScheme.FindStringSubmatch(address)
	switch {
	case address == "" || address[0] == '-' || strings.Contains(address, `\`) || strings.ContainsFunc(address, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }):
		return "it is not an address on one line without white space"
	case strings.ContainsAny(address, "?#"):
		return "it holds a query or a fragment, which can hide a sign-in"
	case slices.ContainsFunc(strings.Split(address, "/"), func(part string) bool { return part == "." || part == ".." }):
		return "it holds a part that leads elsewhere"
	case at != nil:
		if i := strings.LastIndex(at[2], "@"); i >= 0 && (strings.Contains(at[2][:i], ":") || strings.HasPrefix(strings.ToLower(at[1]), "http")) {
			return "it holds a sign-in, and it would be written down"
		}
	}
	return ""
}

func (a Applied) TakesCode(c Code) error { return a.set(a.Current).takes(c) }

func (s *Set) takes(c Code) error {
	if s.Requests == nil {
		return NoRequests
	}
	if len(s.Requests.Branches) == 0 {
		return NoBranches
	}
	patterns, ok := s.Requests.Branches[c.Repository]
	switch {
	case !ok:
		return refuse("no commit is taken for repository %q: commits are taken for %s", c.Repository, strings.Join(slices.Sorted(maps.Keys(s.Requests.Branches)), ", "))
	case !branchName(c.Branch):
		return refuse("%q is no name of a branch that a commit is taken from", c.Branch)
	case !wholeCommit.MatchString(c.Commit):
		return refuse("%q is not the whole ID of a commit", c.Commit)
	case c.Fork == "":
		return nil
	}
	if fault := addressFault(c.Fork); fault != "" {
		return refuse("the address of the fork is refused: %s", fault)
	}
	if !slices.ContainsFunc(patterns, func(pattern string) bool {
		return regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*`, "[^/]*") + "$").MatchString(c.Fork)
	}) {
		return refuse("no commit is taken from the fork %s: requests.branches does not name its address for repository %s", c.Fork, c.Repository)
	}
	return nil
}

func (s State) Drafting(request *Item) (stories []*Item) {
	for _, id := range request.Stories {
		if it := s.Items[id]; it != nil && it.Draft != nil && it.Draft.Request == request.ID {
			stories = append(stories, it)
		}
	}
	return stories
}

func (b *Book) HandIn(id string, c Code, by Actor) error {
	who := cmp.Or(by.For, by.Name)
	right := func() string {
		if RaisedBy(b.f.state.Items[id], who) {
			return RightAsk
		}
		return RightChange
	}
	return b.judged(by, right, one(func() (entry, error) {
		it, set := b.f.state.Items[id], b.f.applied.set(b.f.applied.Current)
		if it == nil {
			return entry{}, refuse("there is no item %s", id)
		}
		if err := set.takes(c); err != nil {
			return entry{}, err
		}
		if it.Workflow != set.Requests.Workflow || it.IsTask() || it.Trial != nil {
			return entry{}, refuse("%s is no request, and a commit is handed in for one", id)
		}
		to, late := b.f.taker(it, c.Repository)
		switch {
		case late != "":
			return entry{}, refuse("it is too late to hand in a commit for %s: %s", id, late)
		case to == nil && it.Ended:
			return entry{}, refuse("%s ended at %s", id, it.Step)
		case it.Code != nil && it.Code.Code == c && it.Code.Unread == "":
			return entry{}, refuse("%s holds this commit already", id)
		}
		return entry{OpHanded, id, it.Step, handedIn{c, by.For}}, nil
	}))
}

func (b *Book) Received(id string, seq uint64, r Reading, by Actor) error {
	return b.recordAll(by, RightChange, func() ([]entry, error) {
		it := b.f.state.Items[id]
		if it == nil || it.Code == nil || it.Code.Seq != seq || it.Code.Read {
			return nil, refuse("%s does not wait for this commit to be read", id)
		}
		r.Late = ""
		var to *Item
		if r.Unread == "" {
			to, r.Late = b.f.taker(it, it.Code.Repository)
		}
		all := []entry{{OpReceived, id, it.Step, received{Of: seq, Reading: r}}}
		if to != nil {
			code := it.Code.Code
			all = append(all, entry{OpReceived, to.ID, to.Step, received{Of: seq, From: id, Code: &code, By: it.Code.By, At: it.Code.At, Reading: r}})
		}
		return all, nil
	})
}

func (f *folder) mayTake(it *Item, from *Item, repository string) bool {
	if it == nil || it.Raised.Item != from.ID || it.Repository != repository || it.IsTask() || it.Trial != nil {
		return false
	}
	set := f.applied.set(it.Version)
	return (set.Applies == nil || set.Applies.Workflow != it.Workflow) &&
		slices.ContainsFunc(slices.Collect(maps.Values(set.Workflows[it.Workflow].Steps)), Step.codes)
}

func (f *folder) taker(from *Item, repository string) (to *Item, late string) {
	var over *Item
	for _, id := range from.Stories {
		it := f.state.Items[id]
		if !f.mayTake(it, from, repository) {
			continue
		}
		has := it.Draft != nil
		switch {
		case has && (it.Ended || it.Coded):
			to, over = nil, it
		case has:
			return it, ""
		case it.Coded:
			over = cmp.Or(over, it)
		case it.Ended:
		case to == nil && (over == nil || over.Draft == nil):
			to = it
		}
	}
	switch {
	case to != nil || over == nil:
		return to, ""
	case over.Coded:
		return nil, over.ID + " has passed the step that its agent writes in"
	}
	return nil, fmt.Sprintf("%s ended at %s", over.ID, over.Step)
}

func (f *folder) drafts(it, from *Item) {
	if from.Code == nil || !from.Code.Usable() || !f.mayTake(it, from, from.Code.Repository) {
		return
	}
	for _, id := range from.Stories {
		if other := f.state.Items[id]; other != nil && other.Draft != nil && (!other.Ended || other.Coded) {
			return
		}
	}
	it.Draft = &Draft{Request: from.ID, Handed: *from.Code}
}

func (it *Item) handed(c Code, by string, at time.Time, seq uint64) {
	it.Code = &Handed{Code: c, By: by, At: at, Seq: seq}
}

func (f *folder) received(it *Item, seq uint64, at time.Time, v received) {
	if v.From == "" {
		if it.Code != nil {
			code := *it.Code
			code.Read, code.Reading = true, v.Reading
			it.Code = &code
		}
		return
	}
	d := Draft{Request: v.From, Handed: Handed{Code: *v.Code, By: v.By, At: v.At, Seq: v.Of, Read: true, Reading: v.Reading}}
	if it.Draft != nil {
		d.Takes = it.Draft.Takes
	}
	it.Draft = &d
	if !f.step(it).codes() {
		return
	}
	f.leave(it, at)
	it.settlesAnswer("another commit was handed in for "+it.ID, at)
	for _, open := range it.Open {
		f.state.ends(seq, open)
	}
	request, asked := it.Request, it.Requested
	it.enter(it.Step, seq, at)
	it.Request, it.Requested = request, asked
}

func (it *Item) takes(v Result, at time.Time) {
	if v.Draft == nil || it.Draft == nil {
		return
	}
	d := *it.Draft
	reason := v.Reason
	if v.Call != nil {
		reason = cmp.Or(reason, v.Call.Title)
	}
	d.Takes = append(slices.Clone(d.Takes), Take{Drafted: *v.Draft, Step: it.Step, Verdict: v.Verdict, Reason: reason, At: at})
	it.Draft = &d
}

func (c *checker) handedIn(r *Requests) {
	for _, name := range slices.Sorted(maps.Keys(r.Branches)) {
		if known := c.set.Repositories; name == "" || len(known) != 0 && !slices.Contains(known, name) {
			c.faults.add("requests.branches: repository is %q, which is not one of this factory", name)
		}
		for _, pattern := range r.Branches[name] {
			if fault := addressFault(pattern); fault != "" {
				c.faults.add("requests.branches: %s holds the address %q, and %s", name, pattern, fault)
			}
		}
	}
	if len(r.Branches) == 0 {
		return
	}
	named := map[string]bool{}
	for _, s := range c.set.Workflows[r.Workflow].Steps {
		if s.Raises != nil {
			for _, name := range s.Raises.Workflows {
				named[name] = true
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(named)) {
		if a := c.set.Applies; a != nil && a.Workflow == name {
			continue
		}
		if step := c.unapproved(c.set.Workflows[name]); step != "" {
			c.faults.add("requests.branches: a story of workflow %s can reach step %s, where an agent writes, before a gate or a person has judged it, and what somebody else wrote could run there", name, step)
		}
	}
}

func (c *checker) unapproved(w Workflow) string {
	seen := map[string]bool{}
	judged := func(names []string) bool {
		return slices.ContainsFunc(names, func(name string) bool { return c.set.Gates[name].When.empty() })
	}
	var reach func(names ...string) string
	reach = func(names ...string) string {
		for _, name := range names {
			s, ok := w.Steps[name]
			if !ok || s.End || s.Park || seen[name] {
				continue
			}
			seen[name] = true
			approved := judged(s.Needs)
			if s.codes() && !approved {
				return name
			}
			next := []string{s.Fail, cmp.Or(s.Stuck, w.Stuck)}
			if s.Hold != nil {
				next = append(next, s.Hold.To)
			}
			if !s.When.empty() || s.Person == "" && !approved && !judged(slices.Concat(s.Gates...)) {
				next = append(next, s.Pass)
			}
			if s.Stories != nil {
				next = append(next, s.Stories.Cancelled)
			}
			if found := reach(next...); found != "" {
				return found
			}
		}
		return ""
	}
	return reach(w.Start, w.Message)
}

func (w When) empty() bool {
	return w.Category == "" && w.Tag == "" && w.Repository == "" && len(w.Paths) == 0
}
