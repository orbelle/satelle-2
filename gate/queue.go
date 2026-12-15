package gate

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// Acquire takes one slot across factories and processes running as the serve user on this
// machine. Closing the handle (including on crash) releases it. Never lock
// the ledger while queued or while running a check.
func Acquire(ctx context.Context) (*os.File, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(cache, "satelle")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, "gate.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	for ctx.Err() == nil {
		ok, err := tryLock(file)
		if err != nil {
			file.Close()
			return nil, err
		}
		if ok {
			return file, nil
		}
		select {
		case <-ctx.Done():
		case <-time.After(25 * time.Millisecond):
		}
	}
	file.Close()
	return nil, ctx.Err()
}
