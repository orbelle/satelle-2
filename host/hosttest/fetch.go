package hosttest

import (
	"context"
	"os"
	"os/exec"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
)

func (w *Trial) FetchesAs(kind, item string, args ...string) (said string, err error) {
	w.T.Helper()
	file, through, err := w.Registered(kind, item)
	Must(w.T, err)
	defer factory.EndLeft(file)
	argv := append(append(through, os.Args[0], fetches), args...)
	cmd := exec.CommandContext(w.T.Context(), argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = w.Root, append(os.Environ(), "SATELLE_FACTORY="+w.Root)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (w *Trial) AnswersThem() (stop func()) {
	w.T.Helper()
	held, err := w.Lock()
	Must(w.T, err)
	ctx, cancel := context.WithCancel(context.Background())
	var all sync.WaitGroup
	all.Go(func() {
		for ctx.Err() == nil {
			w.AnswersFetches(ctx, func(s string) { w.T.Error(s) }, all.Go)
			factory.Wait(ctx, factory.Between)
		}
	})
	stop = sync.OnceFunc(func() { cancel(); all.Wait(); held.Close() })
	w.T.Cleanup(stop)
	return stop
}

func BareOf(t *testing.T, from, bare string) string {
	t.Helper()
	Git(t, from, "clone", "--quiet", "--bare", from, bare)
	return bare
}
