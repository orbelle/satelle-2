package host

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/orbelle/satelle/v2/cloud/client"
)

const ownerReads = 0o400

var keepsApart = func() error {
	program, err := os.Executable()
	if err == nil {
		err = hides(program)
	}
	apart := make(chan error)
	go func() {
		runtime.LockOSThread()
		apart <- Apart()
	}()
	return errors.Join(Closes(), err, <-apart)
}

func Closes() error {
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		return fmt.Errorf("prctl(PR_SET_DUMPABLE): %w", err)
	}
	return nil
}

func holdsMode() (*os.File, error) {
	folder, err := client.Folder("program")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(folder, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		lock.Close()
		return nil, fmt.Errorf("%s cannot be locked: %w", lock.Name(), err)
	}
	return lock, nil
}

func Readable() {
	if program, err := os.Executable(); err == nil {
		hides(program)
	}
}

func allows(program string, reads os.FileMode) error {
	about, err := os.Stat(program)
	if err != nil {
		return err
	}
	return os.Chmod(program, about.Mode()&^ownerReads|reads)
}

func hides(program string) error {
	lock, err := holdsMode()
	if err != nil {
		return err
	}
	defer lock.Close()
	return allows(program, ownerReads)
}

func takesReading(program string) (shows func() error) {
	lock, err := holdsMode()
	if err != nil {
		return func() error { return nil }
	}
	if allows(program, ownerReads) != nil || !isBinary(program) || allows(program, 0) != nil {
		return lock.Close
	}
	return func() error { return errors.Join(allows(program, ownerReads), lock.Close()) }
}

func Become(program string, args, environment []string) error {
	shows := takesReading(program)
	err := syscall.Exec(program, args, environment)
	return errors.Join(err, shows())
}

func isBinary(program string) bool {
	file, err := os.Open(program)
	if err != nil {
		return false
	}
	defer file.Close()
	begins := make([]byte, 4)
	_, err = io.ReadFull(file, begins)
	return err == nil && string(begins) == "\x7fELF"
}

func Apart() error {
	rules := unix.LandlockRulesetAttr{Access_fs: unix.LANDLOCK_ACCESS_FS_REFER}
	set, _, refused := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&rules)), unsafe.Sizeof(rules), 0)
	if refused != 0 {
		return fmt.Errorf("landlock_create_ruleset: %w", refused)
	}
	defer unix.Close(int(set))
	root, err := unix.Open("/", unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("/ cannot be opened: %w", err)
	}
	defer unix.Close(root)
	below := unix.LandlockPathBeneathAttr{Allowed_access: unix.LANDLOCK_ACCESS_FS_REFER, Parent_fd: int32(root)}
	if _, _, refused = unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, set, unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&below)), 0, 0, 0); refused != 0 {
		return fmt.Errorf("landlock_add_rule: %w", refused)
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("prctl(PR_SET_NO_NEW_PRIVS): %w", err)
	}
	if _, _, refused = unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, set, 0, 0); refused != 0 {
		return fmt.Errorf("landlock_restrict_self: %w", refused)
	}
	return nil
}
