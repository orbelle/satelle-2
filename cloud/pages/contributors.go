package pages

import (
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

type contributor struct {
	Name string
	Out  []form
}

type contributors struct {
	Names []contributor
	Add   []form
}

func (p page) Contributors(id string) (c contributors) {
	it := p.state.Items[id]
	adds := !it.IsTask() && p.kept.contributing() && p.Account != nil && p.named && p.applied.MayAdd(p.who, it) == nil
	for _, name := range it.Contributors() {
		one := contributor{Name: name}
		if adds && slices.Contains(it.Added, name) {
			one.Out = []form{p.form(cloud.Act{What: cloud.ActContributor, About: id, To: cloud.ContributorOut, At: name})}
		}
		c.Names = append(c.Names, one)
	}
	if adds {
		c.Add = []form{p.form(cloud.Act{What: cloud.ActContributor, About: id, To: cloud.ContributorAdd})}
	}
	return c
}

func (k *kept) contributing() bool {
	set := k.applied.Sets[k.applied.Current]
	for _, rights := range set.Roles {
		if slices.Contains(rights, engine.RightContribute) {
			return true
		}
	}
	return false
}
