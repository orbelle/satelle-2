package serverload

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
)

const (
	Owner  = "bob"
	Driver = "driver"
)

type Ledger struct {
	Factory    *factory.Factory
	Stories    []string
	Events     int
	StateBytes int
	SeedBytes  int64
}

func Generate(dir string, l Limits) (*Ledger, error) {
	runtime := filepath.Join(dir, "runtime")
	if err := os.MkdirAll(runtime, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(runtime, "lock"), nil, 0o600); err != nil {
		return nil, err
	}
	f, err := factory.InitOwnedIn(factory.NewCachedLedger(&heapStore{}), "load", factory.Owner{Name: Owner})
	if err != nil {
		return nil, err
	}
	f.Dir = runtime
	if err := f.AddPrincipal(Owner, Driver, kernel.Principal{Roles: []string{factory.DriverRole, "operator"}}); err != nil {
		return nil, err
	}
	words := rand.New(rand.NewPCG(1, 2))
	body := max(1, l.StateBytes/l.Stories)
	out := &Ledger{Factory: f}
	for i := range l.Stories {
		r, err := f.NewStory(Owner, factory.StoryFile{Title: fmt.Sprintf("Load story %d", i+1), Body: "## Intent\n" + prose(words, body)})
		if err != nil {
			return nil, fmt.Errorf("story %d: %w", i+1, err)
		}
		out.Stories = append(out.Stories, r.ID)
	}
	for k := range l.Pins {
		key := fmt.Sprintf("load-%04d@stories/load.md:%d", k%max(1, l.Accepted), k%max(1, l.Accepted)+1)
		if err := f.AcceptAdvisory(Owner, key, "accepted while the factory carries the load harness's advisories"); err != nil {
			return nil, fmt.Errorf("pin %d: %w", k+1, err)
		}
	}
	head, err := f.Head()
	if err != nil {
		return nil, err
	}
	if int(head.Seq) > l.Events {
		return nil, fmt.Errorf("the ledger holds %d events after its stories, over the %d asked for", head.Seq, l.Events)
	}
	for k := 0; int(head.Seq)+k < l.Events; k++ {
		i := k % len(out.Stories)
		tag := []string{fmt.Sprintf("load-%d", i%5)}
		var add, rm []string
		if (k/len(out.Stories))%2 == 0 {
			add = tag
		} else {
			rm = tag
		}
		if _, err := f.TagStory(Owner, out.Stories[i], add, rm); err != nil {
			return nil, fmt.Errorf("event %d: %w", int(head.Seq)+k+1, err)
		}
	}
	if err := putBlobs(f, l.SeedBytes); err != nil {
		return nil, err
	}
	s, err := f.Snapshot()
	if err != nil {
		return nil, err
	}
	out.Events = len(s.Events)
	if out.StateBytes, err = foldedBytes(s); err != nil {
		return nil, err
	}
	report, err := hub.CheckSeed(f, Owner, false)
	if err != nil {
		return nil, err
	}
	out.SeedBytes = report.Bytes
	switch {
	case out.Events != l.Events:
		return nil, fmt.Errorf("the ledger holds %d events, not %d", out.Events, l.Events)
	case out.StateBytes < l.StateBytes:
		return nil, fmt.Errorf("the folded state is %d bytes, under the %d asked for", out.StateBytes, l.StateBytes)
	case out.SeedBytes < l.SeedBytes:
		return nil, fmt.Errorf("the seed archive is %d bytes, under the %d asked for", out.SeedBytes, l.SeedBytes)
	}
	return out, nil
}

func foldedBytes(s *factory.State) (int, error) {
	folded := *s
	folded.Events = nil
	b, err := json.Marshal(&folded)
	return len(b), err
}

func putBlobs(f *factory.Factory, total int64) error {
	random := rand.NewChaCha8([32]byte{7})
	size := int64(hub.MaxBlob / 4)
	for written := int64(0); written < total; {
		n := min(size, total-written)
		data := make([]byte, n)
		if _, err := random.Read(data); err != nil {
			return err
		}
		if _, err := f.PutBlob(data); err != nil {
			return err
		}
		written += n
	}
	return nil
}

var vocabulary = strings.Fields("the driver claims a story at its station and the gates judge the revision it presents " +
	"while the hub records every act as an event in one hash chained ledger that replicas follow by long poll " +
	"an agent works in its worktree under a lease renewed while the session runs and a reviewer of another family approves")

func prose(r *rand.Rand, n int) string {
	var b strings.Builder
	for b.Len() < n {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(vocabulary[r.IntN(len(vocabulary))])
	}
	return b.String()
}

type heapStore struct {
	mu     sync.Mutex
	events []factory.Event
	state  *factory.State
	leases factory.Expiries
}

var errNoLedger = errors.New("serverload: no ledger")

func (h *heapStore) ProbeHead() (factory.Head, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return factory.HeadOf(h.events), nil
}

func (h *heapStore) LoadHead() (factory.Head, *factory.State, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state == nil {
		return factory.Head{}, nil, errNoLedger
	}
	b, err := json.Marshal(h.state)
	if err != nil {
		return factory.Head{}, nil, err
	}
	var s factory.State
	if err := json.Unmarshal(b, &s); err != nil {
		return factory.Head{}, nil, err
	}
	return factory.HeadOf(h.events), &s, nil
}

func (h *heapStore) ReadEvents(after uint64, limit int) ([]factory.Event, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state == nil {
		return nil, errNoLedger
	}
	if after > uint64(len(h.events)) {
		return nil, fmt.Errorf("serverload: no events after %d: the head is at %d", after, len(h.events))
	}
	out := h.events[after:]
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (h *heapStore) Commit(expected factory.Head, events []factory.Event, state *factory.State) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if expected != factory.HeadOf(h.events) {
		return factory.ErrStaleHead
	}
	h.events = append(h.events, events...)
	h.state = state
	return nil
}

func (h *heapStore) LoadExpiries() (factory.Expiries, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.leases.Put(nil), nil
}

func (h *heapStore) PutExpiries(expected factory.Head, rows []factory.Expiry) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if expected != factory.HeadOf(h.events) {
		return factory.ErrStaleHead
	}
	h.leases = h.leases.Put(rows)
	return nil
}
