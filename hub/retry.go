package hub

import (
	"fmt"

	"github.com/orbelle/satelle/v2/factory"
)

var _ = RegisterOp(Op{Name: factory.OpRetry, Apply: func(c Command, f factory.Factory, actor string) (Result, error) {
	if c.Item == "" {
		return Result{}, fmt.Errorf("%w: %s names the item", ErrMalformed, factory.OpRetry)
	}
	out, err := f.Retry(actor, c.Item, c.Evidence)
	if err != nil {
		return Result{}, err
	}
	return ResultData(out)
}})
