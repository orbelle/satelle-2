package engine

import (
	"cmp"
	"slices"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpContributorAdded   = "story.contributor-added"
	OpContributorRemoved = "story.contributor-removed"
)

type contributor struct{ Who string }

func (r Raised) person() string {
	if r.For == "" && r.SignedIn == "" && r.Kind == ledger.KindPerson {
		return r.By
	}
	return cmp.Or(r.For, r.SignedIn)
}

func (a Actor) person() string {
	if a.Kind == ledger.KindPerson {
		return a.account()
	}
	return cmp.Or(a.For, a.SignedIn)
}

func (it *Item) Contributors() (names []string) {
	if it.IsTask() {
		return nil
	}
	if name := it.Raised.person(); name != "" {
		names = append(names, name)
	}
	return append(names, it.Added...)
}

func (it *Item) Contributes(name string) bool {
	return name != "" && slices.Contains(it.Contributors(), name)
}

func (b *Book) Contributor(id, name string, out bool, by Actor) error {
	may := func() (string, error) { return b.f.applied.adds(by, b.f.state.Items[id]) }
	return b.judged(by, may, one(func() (entry, error) {
		it := b.f.state.Items[id]
		switch {
		case it == nil:
			return entry{}, refuse("there is no item %s", id)
		case it.IsTask():
			return entry{}, refuse("%s is a task, and only a story has contributors", id)
		case out && name == it.Raised.person() && name != "":
			return entry{}, refuse("%s raised %s, and stays a contributor", name, id)
		case out && !it.Contributes(name):
			return entry{}, refuse("%q does not contribute to %s", name, id)
		case out:
			return entry{OpContributorRemoved, id, it.Step, contributor{name}}, nil
		}
		if _, named := b.f.applied.PersonOf(name, by.Maker); !named {
			return entry{}, refuse("%q is not one of the people of this factory", name)
		}
		if b.f.applied.Service(name) {
			return entry{}, refuse("%s is a service, and only a person contributes to a story", name)
		}
		if it.Contributes(name) {
			return entry{}, refuse("%s contributes to %s already", name, id)
		}
		return entry{OpContributorAdded, id, it.Step, contributor{name}}, nil
	}))
}

func (f *folder) contributor(e ledger.Event) error {
	it := f.item(e.Subject)
	if it == nil {
		return refuse("there is no item %s", e.Subject)
	}
	return with(e, func(v contributor) {
		it.Added = slices.DeleteFunc(slices.Clone(it.Added), func(name string) bool { return name == v.Who })
		if e.Operation == OpContributorAdded {
			it.Added = append(it.Added, v.Who)
		}
	})
}
