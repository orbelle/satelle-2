package factory

import (
	"os"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	Worker  = query.Alone
	Every   = 500 * time.Millisecond
	Between = 10 * time.Millisecond
	Moves   = time.Minute
)

const (
	ByService = "service"
	ByHand    = "hand"
)

func (f *Factory) Holder() string {
	if !f.Serving() {
		return ""
	}
	if now, err := f.Served(); err == nil && now.Service {
		return ByService
	}
	return ByHand
}

func (f *Factory) Serving() bool {
	file, err := os.OpenFile(f.Runtime("serve.lock"), os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer file.Close()
	return syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil
}

func (f *Factory) NewID(prefix string) (string, error) {
	return ledger.NewID(prefix, func(id string) bool {
		_, err := f.Item(id)
		return err == nil || Exists(f.KeptFile(id))
	})
}

func Once(tell func(string)) func(string) {
	var mu sync.Mutex
	said := map[string]bool{}
	return func(s string) {
		mu.Lock()
		defer mu.Unlock()
		s = Veil(s)
		if !said[s] {
			said[s] = true
			tell(s)
		}
	}
}

func (f *Factory) Does(a engine.Action) bool {
	return f.Share.InHand(a, true) || slices.ContainsFunc(f.Share.Own(), func(o engine.Action) bool { return SameWork(o, a) })
}
