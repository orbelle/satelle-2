package factory

import (
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type Away struct{ Since time.Time }

func (a Away) Error() string {
	return "the server has not answered since " + a.Since.Local().Format(time.DateTime)
}

func (f *Factory) KeptFile(id string) string { return f.Runtime("kept", filepath.Base(id)+".json") }

func (f *Factory) Locked(dir string, do func() error) error {
	if err := os.MkdirAll(f.Runtime(dir), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(f.Runtime(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return do()
}
