package hub

import (
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

type BreakGlassArgs struct {
	Why string        `json:"why"`
	For time.Duration `json:"for"`
}

var _ = RegisterOp(Op{Name: factory.OpBreakGlassOpen, Apply: func(c Command, f factory.Factory, actor string) (Result, error) {
	var in BreakGlassArgs
	if err := c.DecodeArgs(&in); err != nil {
		return Result{}, err
	}
	out, err := f.OpenBreakGlass(actor, in.Why, in.For)
	if err != nil {
		return Result{}, err
	}
	return ResultData(out)
}})

var _ = RegisterOp(Op{Name: factory.OpBreakGlassClose, Apply: func(c Command, f factory.Factory, actor string) (Result, error) {
	out, err := f.CloseBreakGlass(actor)
	if err != nil {
		return Result{}, err
	}
	return ResultData(out)
}})
