package factory

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// RetiredTo is durable even if the process loses the import acknowledgement.
// Never automatically reactivate an authority: the other writer may be live.
func (f *Factory) RetiredTo() (string, error) {
	b, err := os.ReadFile(filepath.Join(f.Dir, "RETIRED"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil || len(b) == 0 {
		return "", fmt.Errorf("cannot verify retirement marker: %v", err)
	}
	return string(b), nil
}

// Retire prepares a consistent seed before disabling writes, under the same
// lock as every ledger and credential change. Retry only to the pinned URL.
func (f *Factory) Retire(actor, url string, prepare func(*State) error) error {
	return f.locked(false, func() error {
		if _, err := os.Lstat(filepath.Join(f.Dir, "replica")); !errors.Is(err, os.ErrNotExist) {
			return errors.New("cannot seed from a replica")
		}
		s, err := f.Snapshot()
		if err != nil {
			return err
		}
		if err := VerifyReplica(s); err != nil {
			return err
		}
		if err := requirePerson(s.Authority, actor, "owner", "hub seed"); err != nil {
			return err
		}
		target, err := f.RetiredTo()
		if err != nil {
			return err
		}
		if !s.Blank || url == "" || target != "" && url != target {
			return errors.New("seed requires an owned kernel ledger and a single destination")
		}
		if err := prepare(s); err != nil {
			return err
		}
		return publishOnce(filepath.Join(f.Dir, "RETIRED"), []byte(url))
	})
}
