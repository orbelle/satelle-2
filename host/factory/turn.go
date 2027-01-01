package factory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/orbelle/satelle/v2/cloud/client"
)

const (
	turnFile  = "turn"
	aheadFile = "ahead"
)

func (f *Factory) opensForAll(name string) (*os.File, error) {
	const flags = os.O_CREATE | os.O_RDWR
	if folder, err := client.Folder("whole"); err == nil && os.MkdirAll(folder, 0o700) == nil {
		if file, err := os.OpenFile(filepath.Join(folder, name), flags, 0o600); err == nil {
			return file, nil
		}
	}
	return os.OpenFile(f.Runtime(name+".lock"), flags, 0o600)
}

func (f *Factory) TakesTurn(ctx context.Context) (done func(), err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	turn, err := f.holdsAlone(ctx, turnFile)
	if err != nil {
		return nil, err
	}
	ahead, err := f.holdsAlone(ctx, aheadFile)
	ahead.Close()
	if err != nil {
		turn.Close()
		return nil, err
	}
	return func() { turn.Close() }, nil
}

func (f *Factory) holdsAlone(ctx context.Context, name string) (*os.File, error) {
	file, err := f.opensForAll(name)
	if err != nil {
		return nil, nil
	}
	for errors.Is(syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB), syscall.EWOULDBLOCK) {
		if Wait(ctx, Between); ctx.Err() != nil {
			file.Close()
			return nil, ErrEnded
		}
	}
	return file, nil
}

func (f *Factory) goesAhead() (done func()) {
	file, err := f.opensForAll(aheadFile)
	if err != nil {
		return func() {}
	}
	syscall.Flock(int(file.Fd()), syscall.LOCK_SH)
	return func() { file.Close() }
}

func readsInTurn(ctx context.Context) func(f *Factory, host string) error {
	return func(f *Factory, host string) error {
		done, err := f.TakesTurn(ctx)
		if err != nil {
			return err
		}
		defer done()
		return readsAll(f, host)
	}
}

func (f *Factory) usesOrMakes(ctx context.Context, uses func() (why, err error), makes func(why error) error) error {
	why, err := uses()
	if why == nil || err != nil {
		return err
	}
	done, err := f.TakesTurn(ctx)
	if err != nil {
		return err
	}
	defer done()
	if why, err = uses(); why == nil || err != nil {
		return err
	}
	return makes(why)
}
