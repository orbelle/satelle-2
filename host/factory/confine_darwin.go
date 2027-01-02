package factory

import (
	"context"
	"errors"
)

var errLinuxOnly = errors.New("a limit of memory for one run is held on Linux only")

func confine(context.Context, int64) (*confined, error) { return nil, errLinuxOnly }

func counting(int64) (*confined, error) { return nil, errLinuxOnly }
