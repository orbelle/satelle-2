package host

import (
	"errors"
	"fmt"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/lead"
)

func GiveUp(handed []*Factory) error {
	var faults []error
	for _, f := range handed {
		faults = append(faults, f.GiveUp())
	}
	return errors.Join(faults...)
}

func GoOn(next lead.Replaced, args, environment []string, handed []*Factory) error {
	var lending factory.Loans
	for _, f := range handed {
		f.Share.Mu.Lock()
		lending = append(lending, f.Share.Lent...)
		f.Share.Mu.Unlock()
	}
	syscall.ForkLock.Lock()
	for _, fd := range lending {
		unix.FcntlInt(uintptr(fd), unix.F_SETFD, 0)
	}
	err := factory.Become(next.Program, args, environment)
	for _, fd := range lending {
		unix.FcntlInt(uintptr(fd), unix.F_SETFD, unix.FD_CLOEXEC)
	}
	syscall.ForkLock.Unlock()
	return errors.Join(fmt.Errorf("%s cannot be started: %w", next.Program, err), GiveUp(handed))
}
