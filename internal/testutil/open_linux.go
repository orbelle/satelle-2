package testutil

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

func LeftOpen(starts func()) error { return refusing(starts, true) }

func WithoutLandlock(starts func()) error { return refusing(starts, false) }

func refusing(starts func(), prctl bool) error {
	refused := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer close(refused)
		if err := refuses(prctl); err != nil {
			refused <- err
			return
		}
		starts()
	}()
	return <-refused
}

func refuses(prctl bool) error {
	const refused = unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)
	load := func(at uint32) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: at}
	}
	is := func(value uint32, yes, no uint8) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: value, Jt: yes, Jf: no}
	}
	filter := []unix.SockFilter{
		load(0),
		is(unix.SYS_LANDLOCK_CREATE_RULESET, 3, 0),
		is(unix.SYS_PRCTL, 0, 3),
		load(16),
		is(unix.PR_SET_DUMPABLE, 0, 1),
		{Code: unix.BPF_RET | unix.BPF_K, K: refused},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	if !prctl {
		filter = []unix.SockFilter{filter[0], is(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 1), filter[5], filter[6]}
	}
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	return errors.Join(unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0),
		unix.Prctl(unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&program)), 0, 0))
}

func LandlockLacks() error {
	version, _, refused := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if refused != 0 {
		return fmt.Errorf("landlock_create_ruleset: %w", refused)
	}
	if version < 2 {
		return fmt.Errorf("landlock_create_ruleset: version %d cannot be used", version)
	}
	return nil
}
