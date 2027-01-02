package host

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestACommandWaitsInTheFactoryWhenTheFolderOfTheUserCannotBeUsed(t *testing.T) {
	virtually(t, func(t *testing.T) {
		w := newKept(t)
		file := filepath.Join(t.TempDir(), "in the way")
		write(t, file, "x")
		t.Setenv("XDG_CONFIG_HOME", file)
		waitsOnTheClock(t)
		done, err := w.takesTurn(t.Context())
		must(t, err)
		ctx, end := context.WithTimeout(t.Context(), time.Second)
		defer end()
		if _, err := Read(w.Root, &Opener{Form: "mine", Ends: ctx}); !errors.Is(err, ErrEnded) {
			t.Errorf("while another command has the turn, it gets %v", err)
		}
		done()
		w.readsLikeTheLedger("mine")
	})
}

type failsToRead struct {
	*Store
	reads chan<- struct{}
	fails <-chan error
}

func (f failsToRead) Read(uint64) ([]ledger.Event, error) {
	close(f.reads)
	return nil, <-f.fails
}

func TestWhenACommandFailsToMakeTheStateOneThatWaitsMakesIt(t *testing.T) {
	virtually(t, func(t *testing.T) {
		w := newKept(t)
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		waitsOnTheClock(t)
		reads, fails, fault := make(chan struct{}), make(chan error, 1), errors.New("the ledger cannot be read")
		first := make(chan error, 1)
		go func() {
			_, err := fromKept(w.Root, &Opener{Command: "status", Form: "mine"}, func(s *Store) engine.Store { return failsToRead{s, reads, fails} })
			first <- err
		}()
		select {
		case <-reads:
		case err := <-first:
			t.Fatalf("the first command ends before it makes the state: %v", err)
		}
		ctx, end := context.WithTimeout(t.Context(), 30*time.Second)
		defer end()
		const waiting = 3
		others := make(chan error, waiting)
		for range waiting {
			go func() {
				f, err := Read(w.Root, &Opener{Command: "story ls", Form: "mine", Ends: ctx})
				if err == nil {
					err = f.Close()
				}
				others <- err
			}()
		}
		select {
		case err := <-others:
			t.Errorf("a command does not wait for the one that makes the state: %v", err)
			others <- err
		case <-time.After(10 * between):
		}
		fails <- fault
		if err := <-first; !errors.Is(err, fault) {
			t.Errorf("the first command gets %v", err)
		}
		for range waiting {
			if err := <-others; err != nil {
				t.Errorf("after the first command failed, one that waited gets %v", err)
			}
		}
		if lines := w.remade(); len(lines) != 2 {
			t.Errorf("one command failed to make the state and one of those that waited makes it, and the log gets %q", lines)
		}
		w.readsLikeTheLedger("mine")
	})
}
