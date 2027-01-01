package factory

import (
	"os"

	"golang.org/x/sys/unix"
)

type listener struct {
	rings chan struct{}
	file  *os.File
}

func listen(bells ...string) (*listener, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	l := &listener{make(chan struct{}, 1), os.NewFile(uintptr(fd), "bells")}
	watch := func() error {
		for _, bell := range bells {
			file, err := os.OpenFile(bell, os.O_WRONLY|os.O_CREATE, 0o600)
			if err != nil {
				return err
			}
			file.Close()
			if _, err := unix.InotifyAddWatch(fd, bell, unix.IN_MODIFY|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF); err != nil {
				return err
			}
		}
		return nil
	}
	if err := watch(); err != nil {
		l.file.Close()
		return nil, err
	}
	go func() {
		defer close(l.rings)
		for heard := make([]byte, 4096); ; {
			if _, err := l.file.Read(heard); err != nil || watch() != nil {
				return
			}
			rung(l.rings)
		}
	}()
	return l, nil
}

func (l *listener) Close() error { return l.file.Close() }
