package hub

import (
	"fmt"

	"github.com/orbelle/satelle/v2/factory"
)

var _ = RegisterOp(Op{Name: factory.OpCannot, Apply: func(c Command, f factory.Factory, actor string) (Result, error) {
	if c.Item == "" || c.Epoch == 0 {
		return Result{}, fmt.Errorf("%w: %s names the item and the lease epoch", ErrMalformed, factory.OpCannot)
	}
	out, err := f.Cannot(actor, c.Item, c.Epoch, c.Evidence)
	if err != nil {
		return Result{}, err
	}
	return ResultData(out)
}})
