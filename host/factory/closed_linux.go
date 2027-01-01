package factory

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/orbelle/satelle/v2/cloud/client"
)

const ownerReads = 0o400

var KeepsApart = func() error {
	program, err := os.Executable()
	if err == nil {
		err = Hides(program)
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
		Hides(program)
	}
}

func allows(program string, reads os.FileMode) error {
	about, err := os.Stat(program)
	if err != nil {
		return err
	}
	return os.Chmod(program, about.Mode()&^ownerReads|reads)
}

func Hides(program string) error {
	lock, err := holdsMode()
	if err != nil {
		return err
	}
	defer lock.Close()
	return allows(program, ownerReads)
}

func TakesReading(program string) (shows func() error) {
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
	shows := TakesReading(program)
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

type ruleset int

const (
	readsFile  = unix.LANDLOCK_ACCESS_FS_READ_FILE
	writesFile = unix.LANDLOCK_ACCESS_FS_WRITE_FILE | unix.LANDLOCK_ACCESS_FS_TRUNCATE
	changes    = unix.LANDLOCK_ACCESS_FS_REFER | unix.LANDLOCK_ACCESS_FS_REMOVE_DIR | unix.LANDLOCK_ACCESS_FS_REMOVE_FILE |
		unix.LANDLOCK_ACCESS_FS_MAKE_CHAR | unix.LANDLOCK_ACCESS_FS_MAKE_DIR | unix.LANDLOCK_ACCESS_FS_MAKE_REG | unix.LANDLOCK_ACCESS_FS_MAKE_SOCK |
		unix.LANDLOCK_ACCESS_FS_MAKE_FIFO | unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK | unix.LANDLOCK_ACCESS_FS_MAKE_SYM

	knowsTruncate = 3
)

func restricts(handled uint64, allow func(ruleset) error) error {
	rules := unix.LandlockRulesetAttr{Access_fs: handled}
	set, _, refused := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&rules)), unsafe.Sizeof(rules), 0)
	if refused != 0 {
		return fmt.Errorf("landlock_create_ruleset: %w", refused)
	}
	defer unix.Close(int(set))
	if err := allow(ruleset(set)); err != nil {
		return err
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("prctl(PR_SET_NO_NEW_PRIVS): %w", err)
	}
	if _, _, refused = unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, set, 0, 0); refused != 0 {
		return fmt.Errorf("landlock_restrict_self: %w", refused)
	}
	return nil
}

func (r ruleset) allows(path string, access uint64) error {
	at, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s cannot be opened: %w", path, err)
	}
	defer unix.Close(at)
	var about unix.Stat_t
	if err := unix.Fstat(at, &about); err != nil {
		return fmt.Errorf("%s cannot be looked at: %w", path, err)
	}
	if about.Mode&unix.S_IFMT != unix.S_IFDIR {
		access &= readsFile | writesFile
	}
	below := unix.LandlockPathBeneathAttr{Allowed_access: access, Parent_fd: int32(at)}
	if _, _, refused := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(r), unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&below)), 0, 0, 0); refused != 0 {
		return fmt.Errorf("landlock_add_rule: %w", refused)
	}
	return nil
}

func (r ruleset) allowsBeside(closed, top string, access uint64) error {
	way, err := filepath.Rel(top, closed)
	if err != nil {
		return err
	}
	if way == "." {
		return nil
	}
	if !filepath.IsLocal(way) {
		return r.allows(top, access)
	}
	entries, err := os.ReadDir(top)
	if err != nil {
		return err
	}
	next, _, _ := strings.Cut(way, string(filepath.Separator))
	for _, entry := range entries {
		at := filepath.Join(top, entry.Name())
		switch {
		case entry.Name() == next:
			err = r.allowsBeside(closed, at, access)
		case entry.Type()&os.ModeSymlink == 0:
			err = r.allows(at, access)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func Apart() error {
	return restricts(unix.LANDLOCK_ACCESS_FS_REFER, func(r ruleset) error { return r.allows("/", unix.LANDLOCK_ACCESS_FS_REFER) })
}

func InDomain(all, own string, do func() error) error {
	done := make(chan error)
	go func() {
		runtime.LockOSThread()
		if unix.Gettid() == unix.Getpid() {
			err := InDomain(all, own, do)
			runtime.UnlockOSThread()
			done <- err
			return
		}
		err := entersDomain(all, own)
		if err == nil {
			err = do()
		}
		done <- err
	}()
	return <-done
}

func entersDomain(all, own string) error {
	version, _, refused := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if refused != 0 {
		return fmt.Errorf("landlock_create_ruleset: %w", refused)
	}
	every := uint64(readsFile | writesFile | changes)
	if version < knowsTruncate {
		every &^= unix.LANDLOCK_ACCESS_FS_TRUNCATE
	}
	return restricts(every, func(r ruleset) error {
		if err := r.allowsBeside(all, "/", readsFile); err != nil {
			return err
		}
		for _, shared := range []string{"/tmp", "/var/tmp", "/dev", "/proc"} {
			at, err := filepath.EvalSymlinks(shared)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err == nil {
				err = r.allowsBeside(all, at, every)
			}
			if err != nil {
				return err
			}
		}
		if own == "" {
			return nil
		}
		return r.allows(own, every)
	})
}
