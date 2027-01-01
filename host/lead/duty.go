package lead

import (
	"cmp"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const storyRevise = "story revise"

type loan struct {
	event   uint64
	checked bool
	host    int64
}

func loanOf(l cloud.Lease) loan { return loan{l.Event, l.Turn == factory.Checked, l.Host} }

func (f *Factory) barring(hosts []cloud.Host, who func(int64) string) func(cloud.Lease) string {
	why := map[loan]string{}
	for _, a := range f.Book.Begun(func(engine.Action) bool { return true }) {
		for _, h := range hosts {
			l := loan{a.Event(), a.Kind == engine.KindCheck, h.ID}
			if said := f.Barred(h, a); said != "" {
				why[l] = who(h.ID) + " may not go on with it: " + said
			} else if ended := cutOn(h, a); ended != "" {
				why[l] = ended
			}
		}
	}
	return func(l cloud.Lease) string { return why[loanOf(l)] }
}

func (f *Factory) mayLead(hosts []cloud.Host, o cloud.Order) (err error) {
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.ID == o.Host })
	if i < 0 || hosts[i].OfManager() || o.What == cloud.ActRequest || o.Story == nil {
		return nil
	}
	by := engine.Client(hosts[i].Whose(), hosts[i].Whose())
	f.Book.View(func(applied engine.Applied, state engine.State) {
		if it := state.Items[o.About]; it != nil {
			err = applied.MayLead(by, it)
		}
		err = cmp.Or(err, applied.MayRaise(by, factory.Story(*o.Story).Created()))
	})
	return err
}
