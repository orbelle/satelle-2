package main

import (
	"os"

	"golang.org/x/sys/unix"
)

func isTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), getTerm)
	return err == nil
}

func raw(f *os.File) (restore func(), err error) {
	fd := int(f.Fd())
	was, err := unix.IoctlGetTermios(fd, getTerm)
	if err != nil {
		return nil, err
	}
	now := *was
	now.Iflag &^= unix.IXON
	now.Lflag &^= unix.ECHO | unix.ICANON | unix.ISIG | unix.IEXTEN
	now.Cc[unix.VMIN], now.Cc[unix.VTIME] = 1, 0
	if err := unix.IoctlSetTermios(fd, setTerm, &now); err != nil {
		return nil, err
	}
	return func() { unix.IoctlSetTermios(fd, setTerm, was) }, nil
}

func size(f *os.File) (width, height int) {
	at, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	if err != nil || at.Col == 0 || at.Row == 0 {
		return 80, 24
	}
	return int(at.Col), int(at.Row)
}
