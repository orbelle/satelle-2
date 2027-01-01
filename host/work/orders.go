package work

import (
	"cmp"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const OrderOf = "run_"

func (f *Factory) Ordered(o cloud.Order) (id string, sequence uint64, done bool, err error) {
	if _, _, late, err := f.Book.Made(tooLate + o.ID); late || err != nil {
		return "", 0, false, cmp.Or(err, error(engine.Refusal(o.About+" was changed since this was asked")))
	}
	return f.Book.Made(o.ID)
}
