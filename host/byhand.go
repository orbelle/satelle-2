package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/engine"
)

const handMark = ".hand"

func (f *Factory) InFolder(ctx context.Context, id string, do func(dir string) error) error {
	it, err := f.item(id)
	if err != nil {
		return err
	}
	if it.Ended {
		return fmt.Errorf("%s has ended, so its files are not changed any more", id)
	}
	for _, open := range it.Open {
		if open.Kind != engine.KindPerson {
			return fmt.Errorf("work on %s runs: put it on hold, and try again when that has ended", id)
		}
	}
	if err := os.MkdirAll(f.runtime("work"), 0o755); err != nil {
		return err
	}
	held, err := f.locks(filepath.Join("work", id+handMark), 0)
	if errors.Is(err, errHeld) {
		return fmt.Errorf("another satelle worktree %s runs", id)
	}
	if err != nil {
		return err
	}
	defer held.Close()
	p, err := f.made(ctx, id)
	if err != nil {
		return err
	}
	return do(p.dir)
}

func (f *Factory) inHands(id string) bool {
	if !exists(f.workDir(id) + handMark) {
		return false
	}
	held, err := f.locks(filepath.Join("work", id+handMark), 0)
	if err != nil {
		return true
	}
	held.Close()
	return false
}
