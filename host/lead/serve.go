package lead

import (
	"errors"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

const unheld = 500 * time.Millisecond

var ErrServing = errors.New("serve already runs for this factory")

var errHeld = errors.New("another satelle holds the lock")

func (f *Factory) Lock() (*os.File, error) {
	file, err := f.Locks("serve.lock", unheld)
	if errors.Is(err, errHeld) {
		return nil, ErrServing
	}
	return file, err
}

func (f *Factory) Locks(name string, limit time.Duration) (*os.File, error) {
	file, err := os.OpenFile(f.Runtime(name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(limit); syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil; time.Sleep(factory.Between) {
		if time.Now().After(end) {
			file.Close()
			return nil, errHeld
		}
	}
	return file, nil
}

func (f *Factory) lapse() error {
	for _, who := range []string{factory.Worker, f.Me()} {
		var held []string
		f.Book.View(func(_ engine.Applied, state engine.State) {
			for _, id := range state.Live {
				for _, open := range state.Items[id].Open {
					if open.Worker == who && !slices.Contains(held, id) {
						held = append(held, id)
					}
				}
			}
		})
		for _, id := range held {
			var refused engine.Refusal
			if err := f.Book.LapseBut(id, who, "serve was stopped before it was finished", factory.Satelle, f.MayRun); err != nil && !errors.As(err, &refused) {
				return err
			}
		}
	}
	return nil
}
