package driver

import (
	"cmp"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
)

func (d *Driver) deliver(it *factory.Item, p factory.Presentation) {
	branch := cmp.Or(it.Git.Branch, gitx.StoryBranch(it.ID))
	r := factory.PushDelivery{Revision: p.Revision}
	checkout, _, err := d.memberPlace(it.Member)
	if err == nil {
		err = gitx.Push(checkout, rebaseRemote, branch, p.Revision)
	}
	if err != nil {
		r.Error = "the driver's push of " + p.Revision + " to " + rebaseRemote + " " + branch + " failed: " + err.Error()
	}
	wrote, rerr := d.Factory.RecordDelivery(it.ID, r)
	switch {
	case rerr != nil:
		d.logf("%s: delivery of %s: %v", it.ID, short(p.Revision), rerr)
	case wrote && r.Error != "":
		d.logf("%s: held at %s: %s", it.ID, it.Station, r.Error)
	case wrote:
		d.logf("%s: pushed %s to %s %s for its gates", it.ID, short(p.Revision), rebaseRemote, branch)
	}
}
