package share

import (
	"fmt"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

func (f *Factory) Barred(h cloud.Host, a engine.Action) string {
	if h.TakesNone() {
		return "it takes no work: it does " + h.DoesNow()
	}
	own, judged := false, ""
	f.Book.View(func(_ engine.Applied, state engine.State) {
		contributes := func(id string) bool {
			it := state.Items[id]
			return it != nil && it.Contributes(h.Principal)
		}
		if own = contributes(a.Item); own {
			judged = "this story"
		}
		for _, c := range a.Carries {
			if judged == "" && contributes(c.Item) {
				judged = c.Item
			}
		}
	})
	judges := a.Gate != "" || len(a.Criteria) != 0
	switch {
	case h.Does == staff.Own && !own:
		return fmt.Sprintf("it takes only steps of stories that %s contributes to", h.Whose())
	case judges && judged != "" && !h.OfManager():
		return fmt.Sprintf("%s contributes to %s and may not judge it", h.Whose(), judged)
	case len(a.Secrets) != 0 && !h.TakesAny():
		return "it does " + h.DoesNow() + ", and is given no secret of the factory"
	}
	return ""
}
