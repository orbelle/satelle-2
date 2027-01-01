package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	remadeFolder = "remade"
	remadeEnd    = ".line"
	remadeMost   = 100
)

var errNoState = errors.New("there is no state.db")

var ErrEnded = errors.New("it was ended before it could finish")

func Ended(ctx context.Context) error {
	if ctx != nil && ctx.Err() != nil {
		return ErrEnded
	}
	return nil
}

type otherForm struct{ has, wants string }

func (o otherForm) Error() string {
	return fmt.Sprintf("state.db is of another form: it has %q, and this program has %q", o.has, o.wants)
}

type Opener struct {
	Command string
	Form    string
	Ends    context.Context
	Runs    string
	said    atomic.Bool
}

func (f *Factory) madeAgain(by *Opener, to uint64, why error) {
	if by.Command == "" || to == 0 || why == nil || by.said.Swap(true) {
		return
	}
	reason := why.Error()
	switch {
	case errors.As(why, new(engine.Unfit)):
		reason = "state.db does not fit the ledger: " + reason
	case !errors.Is(why, errNoState) && !errors.As(why, new(otherForm)):
		reason = "state.db cannot be opened or read: " + reason
	}
	dir, now := f.runtime(remadeFolder), time.Now()
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	waiting, _ := os.ReadDir(dir)
	for _, old := range waiting[:max(0, len(waiting)-remadeMost+1)] {
		os.Remove(filepath.Join(dir, old.Name()))
	}
	line := fmt.Sprintf("the state was made again for satelle %s at %s: %s", by.Command, now.UTC().Format(time.RFC3339Nano), reason)
	replaceFile(filepath.Join(dir, fmt.Sprintf("%d-%d%s", now.UnixNano(), os.Getpid(), remadeEnd)), strings.Join(strings.Fields(veil(line)), " "))
}

func (f *Factory) tellRemade(log, tell func(string)) {
	unless := func(err error) {
		if !errors.Is(err, os.ErrNotExist) {
			tell("why a command made the state again cannot be read: " + err.Error())
		}
	}
	dir := f.runtime(remadeFolder)
	waiting, err := os.ReadDir(dir)
	if err != nil {
		unless(err)
		return
	}
	for _, file := range waiting {
		path := filepath.Join(dir, file.Name())
		if filepath.Ext(path) != remadeEnd {
			continue
		}
		line, err := os.ReadFile(path)
		if err == nil {
			err = os.Remove(path)
		}
		if err != nil {
			unless(err)
			continue
		}
		log(string(line))
	}
}
