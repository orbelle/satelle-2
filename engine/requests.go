package engine

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/ledger"
)

var (
	NoRequests error = Refusal("this factory names no workflow for requests")
	NoProcess  error = Refusal("this factory does not keep requests about the process apart: ask in an ordinary request")

	errThere = errors.New("this request was raised before")
)

const forManage = "waits for somebody with the right " + RightManage + " to take it up or decline it"

type declining struct{ Action }

func (a Applied) TakesRequests() bool { return a.set(a.Current).Requests != nil }

func (a Applied) TakesProcess() bool {
	set := a.set(a.Current)
	return set.Requests != nil && set.Requests.Taken != ""
}

func (a Applied) MayAskProcess(code *Code) error {
	switch {
	case !a.TakesProcess():
		return NoProcess
	case code != nil:
		return refuse("a request about the process takes no commit, because it starts no work: ask for the change in words")
	}
	return nil
}

func (b *Book) Requested(c Created) (id string, sequence uint64, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.sync(); err != nil {
		return "", 0, err
	}
	if id, sequence, err = b.requested(c); err != nil {
		return "", 0, err
	}
	if c.Code != nil {
		err = b.f.mayBring(id, *c.Code)
	}
	return id, sequence, err
}

func (f *folder) mayBring(first string, c Code) error {
	if it := f.state.Items[first]; it != nil && (it.Code == nil || it.Code.Code != c) {
		return refuse("%s was raised from this before, and no second request is raised: hand the commit in for it, with satelle hand-in %s", first, first)
	}
	return f.applied.TakesCode(c)
}

func (b *Book) requested(c Created) (id string, sequence uint64, err error) {
	if !b.f.applied.TakesRequests() {
		return "", 0, NoRequests
	}
	if c.Process {
		if err := b.f.applied.MayAskProcess(c.Code); err != nil {
			return "", 0, err
		}
	}
	workflow := b.f.applied.set(b.f.applied.Current).Requests.Workflow
	for _, id := range b.f.state.Order {
		if it := b.f.state.Items[id]; it.Workflow == workflow && it.Trial == nil && it.Origin.Same(c.Origin) {
			return id, it.Worded, nil
		}
	}
	return "", 0, nil
}

func (b *Book) Request(id string, c Created, by Actor) (raised string, sequence uint64, err error) {
	return b.request(RightAsk, id, c, by)
}

func (b *Book) LetIn(id string, c Created, by Actor) (raised string, sequence uint64, err error) {
	return b.request(RightManage, id, c, by)
}

func (b *Book) request(right, id string, c Created, by Actor) (raised string, sequence uint64, err error) {
	if err := attachable(c.Attachments); err != nil {
		return "", 0, err
	}
	raised = id
	err = b.record(by, right, func() (entry, error) {
		first, at, err := b.requested(c)
		if err != nil {
			return entry{}, err
		}
		if c.Code != nil {
			if err := b.f.mayBring(first, *c.Code); err != nil {
				return entry{}, err
			}
		}
		if first != "" {
			raised, sequence = first, at
			return entry{}, errThere
		}
		c.Workflow = b.f.applied.set(b.f.applied.Current).Requests.Workflow
		return b.raise(id, c, by, by.For, 0)
	})
	if errors.Is(err, errThere) {
		err = nil
	}
	return raised, sequence, err
}

func (b *Book) Take(requests []string, id string, c Created, by Actor) error {
	right := RightManage
	if by.Kind != ledger.KindPerson {
		right = RightChange
	}
	return b.record(by, right, func() (entry, error) {
		set := b.f.applied.set(b.f.applied.Current)
		switch {
		case !b.f.applied.leads(by):
			return entry{}, refuse("a request about the process is taken up by somebody with the right %s, and %s is not one", RightManage, by.Name)
		case set.Applies == nil:
			return entry{}, refuse("%s, so no story takes up a request about the process", NoneApplies)
		case len(requests) == 0:
			return entry{}, refuse("no request is named")
		}
		texts := []string{strings.TrimSpace(c.Text)}
		for i, of := range requests {
			it, err := b.f.asksForProcess(of)
			if err != nil {
				return entry{}, err
			}
			if slices.Contains(requests[:i], of) {
				return entry{}, refuse("%s is named twice", of)
			}
			if c.Title == "" {
				c.Title = it.Title
			}
			texts = append(texts, fmt.Sprintf("%s, asked by %s:\n\n%s", of, it.Asker(), cmp.Or(it.Text, it.Title)))
		}
		c.Text = strings.TrimSpace(strings.Join(texts, "\n\n"))
		c.Workflow, c.Repository = set.Applies.Workflow, set.Applies.Repository
		c.Category, c.Tags = set.bringsTo(c.Workflow, c.Repository)
		c.Takes = &Takes{Requests: requests, Reason: c.Reason}
		return b.raise(id, c, by, by.For, 0)
	})
}

func (b *Book) Decline(id, reason string, by Actor) error {
	return b.record(by, RightManage, func() (entry, error) {
		it, err := b.f.asksForProcess(id)
		if err != nil {
			return entry{}, err
		}
		if strings.TrimSpace(reason) == "" {
			return entry{}, refuse("%s is declined with a reason, which whoever asked reads", id)
		}
		v := deciding(b.f.applied, b.f.state, b.now()).view(it)
		a := v.base("", reason)
		a.To, a.Onto, a.Cause, a.By = v.set.Requests.Declined, it.Version, CauseRequest, by.Name
		return entry{OpMoved, id, it.Step, declining{a}}, nil
	})
}

func (f *folder) asksForProcess(id string) (*Item, error) {
	it := f.state.Items[id]
	switch {
	case it == nil:
		return nil, refuse("there is no item %s", id)
	case !it.Process:
		return nil, refuse("%s is no request about the process", id)
	case it.Ended:
		return nil, refuse("%s ended at %s", id, it.Step)
	}
	return it, nil
}

func TakenBy(e ledger.Event) *Takes {
	var c Created
	if e.Operation != OpCreated || json.Unmarshal([]byte(e.Evidence), &c) != nil {
		return nil
	}
	return c.Takes
}

func (it *Item) Asker() string { return cmp.Or(it.Raised.For, it.Origin.Name, it.Raised.By) }

func AboutProcess(state State) (open []*Item) {
	for _, id := range state.Order {
		if it := state.Items[id]; it.Process && !it.Ended {
			open = append(open, it)
		}
	}
	return open
}

func Became(state State, it *Item) string {
	switch {
	case !it.Process:
		return ""
	case !it.Ended:
		return forManage
	case len(it.Stories) == 0:
		return "was declined: " + it.Last.Reason
	}
	story := state.Items[it.Stories[0]]
	if story.Ended {
		return strings.TrimSuffix(fmt.Sprintf("%s; %s ended at %s: %s", it.Last.Reason, story.ID, story.Step, story.Last.Reason), ": ")
	}
	return fmt.Sprintf("%s; %s is at %s", it.Last.Reason, story.ID, story.Step)
}
