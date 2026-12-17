// Package replica keeps a verified, read-only copy of a single hub. Only
// observations have a durable send queue; a command always needs the hub.
package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/hostfs"
)

type metadata struct {
	hub.Position
	URL       string
	Principal string
	Checked   time.Time
}

type view struct {
	metadata
	state *factory.State
	size  int64
}

type known struct {
	hub.Position
	Principal, Integrity string
}

func (k known) idle(rep hub.Reply) bool {
	return len(rep.Events) == 0 && rep.State == nil && rep.Position == k.Position && rep.Principal == k.Principal &&
		(k.Head.Seq == 0 || rep.Prev == k.Head.Hash) && (rep.Integrity == "" || rep.Integrity == k.Integrity)
}

// remote is a joined hub. Its bearer is, in order: leaseFile
// (SATELLE_TOKEN_FILE), the sign-in credential in hubs.toml, then tokenFile
// (hub.local.toml's token_file).
type remote struct {
	dir, url, tokenFile, ca string
	leaseFile, auth         string
	// principal is the principal this replica joined as: its hubs.toml
	// entry is preferred over the resource's default entry.
	principal string
	acting    string
	skew      atomic.Int64

	seen      atomic.Pointer[known]
	confirmed atomic.Int64
	written   atomic.Int64
	halt      func(step string) error
}

func (r *remote) remember(v view) known {
	k := known{v.Position, v.Principal, v.state.Integrity}
	r.seen.Store(&k)
	return k
}

func (r *remote) step(name string) error {
	if r.halt == nil {
		return nil
	}
	return r.halt(name)
}

func (r *remote) put(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	r.written.Add(int64(len(b)))
	return writeAtomic(path, b)
}

func (r *remote) path(name string) string { return filepath.Join(r.dir, name) }

func lock(path string, fn func() error) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := hostfs.Lock(f); err != nil {
		return err
	}
	return fn()
}

// The sync lock may be held during network I/O. A read or hook must not
// spend longer waiting for another process than its entire refresh budget.
func (r *remote) withSync(ctx context.Context, fn func() error) error {
	f, err := os.OpenFile(r.path("sync.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	for {
		ok, err := hostfs.TryLock(f)
		if err != nil {
			return err
		}
		if ok {
			return fn()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func writeAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".write-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := hostfs.Replace(f.Name(), path); err != nil {
		return err
	}
	return hostfs.SyncDir(dir)
}

func put(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeAtomic(path, b)
}

func get(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// The view lock never spans HTTP. Recover an interrupted directory swap
// before any reader sees it. A complete generation includes all four files.
func (r *remote) disk(fn func() error) error {
	return lock(r.path("view.lock"), func() error {
		if _, err := os.Stat(r.path("replica")); errors.Is(err, os.ErrNotExist) {
			if _, err := os.Stat(r.path(".previous")); err == nil {
				if err := os.Rename(r.path(".previous"), r.path("replica")); err != nil {
					return err
				}
			}
		}
		return fn()
	})
}

func encodeEvents(events []factory.Event) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	for _, e := range events {
		if err := enc.Encode(hub.Event{Envelope: e.Envelope(), Hash: e.Hash}); err != nil {
			return nil, err
		}
	}
	return b.Bytes(), nil
}

func (r *remote) publish(v view) error { return r.replace(&v) }

func (r *remote) replace(v *view) error {
	tmp, err := os.MkdirTemp(r.dir, ".incoming-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	events, err := encodeEvents(v.state.Events)
	if err != nil {
		return err
	}
	r.written.Add(int64(len(events)))
	if err := writeAtomic(filepath.Join(tmp, "events.jsonl"), events); err != nil {
		return err
	}
	fold := *v.state
	fold.Events = nil
	for name, data := range map[string]any{"snapshot.json": fold, "hub.json": v.metadata, "head": v.Head} {
		if err := r.put(filepath.Join(tmp, name), data); err != nil {
			return err
		}
	}
	err = r.disk(func() error {
		prev, current := r.path(".previous"), r.path("replica")
		if err := os.RemoveAll(prev); err != nil {
			return err
		}
		if err := os.Rename(current, prev); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Rename(tmp, current); err != nil {
			return err
		}
		if err := hostfs.SyncDir(r.dir); err != nil {
			return err
		}
		return os.RemoveAll(prev)
	})
	if err == nil {
		v.size = int64(len(events))
	}
	return err
}

func (r *remote) advance(base view, v *view) error {
	appended := false
	err := r.disk(func() error {
		var head hub.Head
		if base.size == 0 || base.Hub != v.Hub || base.Head.Seq > v.Head.Seq || get(r.path("replica/head"), &head) != nil || head != base.Head {
			return nil
		}
		appended = true
		return r.append(base, v)
	})
	if err != nil || appended {
		return err
	}
	return r.replace(v)
}

func (r *remote) append(base view, v *view) error {
	events, err := encodeEvents(v.state.Events[base.Head.Seq:])
	if err != nil {
		return err
	}
	f, err := os.OpenFile(r.path("replica/events.jsonl"), os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	err = f.Truncate(base.size)
	if err == nil {
		_, err = f.WriteAt(events, base.size)
	}
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	r.written.Add(int64(len(events)))
	if err := r.step("events.jsonl"); err != nil {
		return err
	}
	fold := *v.state
	fold.Events = nil
	for _, file := range []struct {
		name string
		data any
	}{{"snapshot.json", fold}, {"hub.json", v.metadata}, {"head", v.Head}} {
		if err := r.put(r.path("replica/"+file.name), file.data); err != nil {
			return err
		}
		if err := r.step(file.name); err != nil {
			return err
		}
	}
	v.size = base.size + int64(len(events))
	return nil
}

func (r *remote) load() (v view, err error) {
	err = r.disk(func() error {
		stale, err := r.inspect(&v)
		if err != nil || !stale {
			return err
		}
		return r.repair(v)
	})
	if err != nil {
		err = fmt.Errorf("invalid replica (tampering or corruption): %w", err)
	}
	return
}

func (r *remote) repair(v view) error {
	f, err := os.OpenFile(r.path("replica/events.jsonl"), os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	err = f.Truncate(v.size)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := r.put(r.path("replica/hub.json"), v.metadata); err != nil {
		return err
	}
	return r.put(r.path("replica/head"), v.Head)
}

func (r *remote) read(v *view) error {
	_, err := r.inspect(v)
	return err
}

func (r *remote) inspect(v *view) (stale bool, err error) {
	var head hub.Head
	if err := get(r.path("replica/hub.json"), &v.metadata); err != nil {
		return false, err
	}
	if err := get(r.path("replica/head"), &head); err != nil {
		return false, err
	}
	if v.URL != r.url || v.Principal == "" {
		return false, errors.New("replica hub metadata changed")
	}
	var s factory.State
	if err := get(r.path("replica/snapshot.json"), &s); err != nil {
		return false, err
	}
	if s.Events != nil {
		return false, errors.New("unexpected history in replica fold")
	}
	data, err := os.ReadFile(r.path("replica/events.jsonl"))
	if err != nil {
		return false, err
	}
	var size int64
	for line := range bytes.Lines(data) {
		if uint64(len(s.Events)) == s.Sequence {
			break
		}
		if !bytes.HasSuffix(line, []byte("\n")) {
			return false, errors.New("replica history ends inside an event")
		}
		var e hub.Event
		if err := json.Unmarshal(line, &e); err != nil {
			return false, err
		}
		s.Events = append(s.Events, e.Event(e.Hash))
		size += int64(len(line))
	}
	if uint64(len(s.Events)) != s.Sequence {
		return false, errors.New("replica history is shorter than its fold")
	}
	at := hub.At(&s)
	switch {
	case at.Hub != v.Hub:
		return false, errors.New("replica history does not match head")
	case head == v.Head && at == v.Position:
	case head.Seq > 0 && head.Seq < at.Head.Seq && head.Seq <= uint64(len(s.Events)) && s.Events[head.Seq-1].Hash == head.Hash && (v.Head == head || v.Position == at):
		v.Position, stale = at, true
	default:
		return false, errors.New("replica history does not match head")
	}
	if err := factory.VerifyReplica(&s); err != nil {
		return false, err
	}
	v.state, v.size = &s, size
	return stale || int64(len(data)) > size, nil
}

var ErrQuarantined = errors.New("replica quarantined; inspect both heads, then a person may run satelle pull --reset")

func (r *remote) quarantined() bool {
	_, err := os.Stat(r.path("replica/QUARANTINED"))
	return !errors.Is(err, os.ErrNotExist)
}

func (r *remote) quarantine(v view, p hub.Position, cause error) error {
	err := put(r.path("replica/QUARANTINED"), map[string]any{"local": v.Position, "remote": p, "reason": cause.Error()})
	return errors.Join(ErrQuarantined, cause, err)
}
