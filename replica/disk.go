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

func (r *remote) publish(v view) error {
	tmp, err := os.MkdirTemp(r.dir, ".incoming-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	for _, e := range v.state.Events {
		if err := enc.Encode(hub.Event{Envelope: e.Envelope(), Hash: e.Hash}); err != nil {
			return err
		}
	}
	if err := writeAtomic(filepath.Join(tmp, "events.jsonl"), b.Bytes()); err != nil {
		return err
	}
	fold := *v.state
	fold.Events = nil
	for name, data := range map[string]any{"snapshot.json": fold, "hub.json": v.metadata, "head": v.Head} {
		if err := put(filepath.Join(tmp, name), data); err != nil {
			return err
		}
	}
	return r.disk(func() error {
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
}

func (r *remote) load() (v view, err error) {
	err = r.disk(func() error { return r.read(&v) })
	if err != nil {
		err = fmt.Errorf("invalid replica (tampering or corruption): %w", err)
	}
	return
}

// read reads and verifies the published replica into v. It takes no lock
// and writes nothing; load wraps it in the view lock.
func (r *remote) read(v *view) error {
	var head hub.Head
	if err := get(r.path("replica/hub.json"), &v.metadata); err != nil {
		return err
	}
	if err := get(r.path("replica/head"), &head); err != nil {
		return err
	}
	if head != v.Head || v.URL != r.url || v.Principal == "" {
		return errors.New("replica head or hub metadata changed")
	}
	var s factory.State
	if err := get(r.path("replica/snapshot.json"), &s); err != nil {
		return err
	}
	if s.Events != nil {
		return errors.New("unexpected history in replica fold")
	}
	data, err := os.ReadFile(r.path("replica/events.jsonl"))
	if err != nil {
		return err
	}
	for line := range bytes.Lines(data) {
		var e hub.Event
		if err := json.Unmarshal(line, &e); err != nil {
			return err
		}
		s.Events = append(s.Events, e.Event(e.Hash))
	}
	if hub.At(&s) != v.Position {
		return errors.New("replica history does not match head")
	}
	if err := factory.VerifyReplica(&s); err != nil {
		return err
	}
	v.state = &s
	return nil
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
