package factory

import (
	"os"

	"golang.org/x/sys/unix"
)

type listener struct {
	rings chan struct{}
	end   *os.File
}

func listen(bells ...string) (*listener, error) {
	queue, err := unix.Kqueue()
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(queue)
	ended, end, err := os.Pipe()
	if err != nil {
		unix.Close(queue)
		return nil, err
	}
	files := make([]*os.File, len(bells))
	shut := func() {
		for _, file := range files {
			file.Close()
		}
		ended.Close()
		unix.Close(queue)
	}
	add := func(file *os.File, filter int, notes uint32) error {
		change := unix.Kevent_t{Fflags: notes}
		unix.SetKevent(&change, int(file.Fd()), filter, unix.EV_ADD|unix.EV_CLEAR)
		_, err := unix.Kevent(queue, []unix.Kevent_t{change}, nil, nil)
		return err
	}
	watch := func() error {
		for i, bell := range bells {
			file, err := os.OpenFile(bell, os.O_RDWR|os.O_CREATE, 0o600)
			if err != nil {
				return err
			}
			files[i].Close()
			files[i] = file
			if err := add(file, unix.EVFILT_VNODE, unix.NOTE_WRITE|unix.NOTE_DELETE|unix.NOTE_RENAME); err != nil {
				return err
			}
		}
		return nil
	}
	if err := add(ended, unix.EVFILT_READ, 0); err != nil {
		shut()
		end.Close()
		return nil, err
	}
	if err := watch(); err != nil {
		shut()
		end.Close()
		return nil, err
	}
	l := &listener{make(chan struct{}, 1), end}
	go func() {
		defer close(l.rings)
		defer shut()
		for heard := make([]unix.Kevent_t, 1); ; {
			_, err := unix.Kevent(queue, nil, heard, nil)
			if err == unix.EINTR {
				continue
			}
			if err != nil || heard[0].Filter == unix.EVFILT_READ || watch() != nil {
				return
			}
			rung(l.rings)
		}
	}()
	return l, nil
}

func (l *listener) Close() error { return l.end.Close() }
