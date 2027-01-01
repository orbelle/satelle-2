package factory_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestACommandWaitsInTheFactoryWhenTheFolderOfTheUserCannotBeUsed(t *testing.T) {
	w := newKept(t)
	file := filepath.Join(t.TempDir(), "in the way")
	hosttest.Write(t, file, "x")
	t.Setenv("XDG_CONFIG_HOME", file)
	done, err := w.TakesTurn(t.Context())
	hosttest.Must(t, err)
	ctx, end := context.WithTimeout(t.Context(), time.Second)
	defer end()
	if _, err := host.Read(w.Root, &factory.Opener{Form: "mine", Ends: ctx}); !errors.Is(err, factory.ErrEnded) {
		t.Errorf("while another command has the turn, it gets %v", err)
	}
	done()
	w.ReadsLikeTheLedger("mine")
}

type failsToRead struct {
	*factory.Store
	reads chan<- struct{}
	fails <-chan error
}

func (f failsToRead) Read(uint64) ([]ledger.Event, error) {
	close(f.reads)
	return nil, <-f.fails
}

func TestWhenACommandFailsToMakeTheStateOneThatWaitsMakesIt(t *testing.T) {
	w := newKept(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	reads, fails, fault := make(chan struct{}), make(chan error, 1), errors.New("the ledger cannot be read")
	first := make(chan error, 1)
	go func() {
		_, err := factory.FromKept(w.Root, &factory.Opener{Command: "status", Form: "mine"}, func(s *factory.Store) engine.Store { return failsToRead{s, reads, fails} })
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
			f, err := host.Read(w.Root, &factory.Opener{Command: "story ls", Form: "mine", Ends: ctx})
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
	case <-time.After(10 * factory.Between):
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
	if lines := w.Remade(); len(lines) != 2 {
		t.Errorf("one command failed to make the state and one of those that waited makes it, and the log gets %q", lines)
	}
	w.ReadsLikeTheLedger("mine")
}
