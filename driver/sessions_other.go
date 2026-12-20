//go:build !unix

package driver

import "os"

func singleLink(os.FileInfo) bool { return true }
