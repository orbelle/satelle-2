package engine

import "errors"

var (
	NoRequests error = Refusal("this factory names no workflow for requests")

	errThere = errors.New("this request was raised before")
)

func (a Applied) TakesRequests() bool { return a.set(a.Current).Requests != nil }

func (b *Book) Requested(c Created) (id string, sequence uint64, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.sync(); err != nil {
		return "", 0, err
	}
	return b.requested(c)
}

func (b *Book) requested(c Created) (id string, sequence uint64, err error) {
	if !b.f.applied.TakesRequests() {
		return "", 0, NoRequests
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
	raised = id
	err = b.record(by, right, func() (entry, error) {
		first, at, err := b.requested(c)
		if err != nil {
			return entry{}, err
		}
		if first != "" {
			raised, sequence = first, at
			return entry{}, errThere
		}
		c.Workflow = b.f.applied.set(b.f.applied.Current).Requests.Workflow
		return b.raise(id, c, by.For, 0)
	})
	if errors.Is(err, errThere) {
		err = nil
	}
	return raised, sequence, err
}
