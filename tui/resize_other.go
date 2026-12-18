//go:build !unix

package tui

import "os"

func resizes() (<-chan os.Signal, func()) { return nil, func() {} }
