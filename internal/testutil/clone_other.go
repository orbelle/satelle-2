//go:build !linux

package testutil

import (
	"errors"
	"os"
)

func reflink(dst, src *os.File) error {
	return errors.ErrUnsupported
}
