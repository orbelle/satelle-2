package factory

import (
	"context"
	"errors"
)

func confine(context.Context, int64) (*confined, error) {
	return nil, errors.New("a limit of memory for one run is held on Linux only")
}
