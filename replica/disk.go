// Package replica keeps a verified, read-only copy of a single hub. Only
// observations have a durable send queue; a command always needs the hub.
package replica

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/hostfs"
	"github.com/orbelle/satelle/v2/replica/replicadb"
)

type metadata struct {
	hub.Position
	URL       string
	Principal string
	Checked   time.Time
}

func (m metadata) meta() replicadb.Meta {
	return replicadb.Meta{Hub: m.Hub, URL: m.URL, Principal: m.Principal, Protocol: hub.Protocol, Checked: m.Checked}
}

func metadataOf(m replicadb.Meta, h replicadb.Head) metadata {
	return metadata{hub.Position{Hub: m.Hub, Head: hub.Head{Seq: h.Seq, Hash: h.Hash}}, m.URL, m.Principal, m.Checked}
}

type view struct {
	metadata
	state *factory.State
}

type known struct {
	hub.Position
	Principal, Integrity string
}

func (k known) idle(rep hub.Reply) bool {
	return len(rep.Events) == 0 && rep.State == nil && rep.Active == nil && rep.Changes == nil && rep.Position == k.Position && rep.Principal == k.Principal &&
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

	leases    atomic.Pointer[[]byte]
	seen      atomic.Pointer[known]
	confirmed atomic.Int64
	written   atomic.Int64
	halt      func(step string) error

	every    atomic.Int64
	reported sync.Mutex
	report   reportedClaim
}

func (r *remote) remember(v view) known {
	k := known{v.Position, v.Principal, v.state.Integrity}
	r.seen.Store(&k)
	return k
}

func (r *remote) path(name string) string { return filepath.Join(r.dir, name) }

func (r *remote) dbPath() string { return r.path(filepath.Join("replica", replicadb.File)) }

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
	if err = errors.Join(err, hostfs.Sync(f), f.Close()); err != nil {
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
	n, err := replicadb.Create(filepath.Join(tmp, replicadb.File), v.meta(), v.state)
	r.written.Add(n)
	if err != nil {
		return err
	}
	if err := hostfs.SyncDir(tmp); err != nil {
		return err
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

func (r *remote) advance(base view, v *view) error {
	if base.Hub != v.Hub || base.Head.Seq > v.Head.Seq {
		return r.publish(*v)
	}
	db, err := replicadb.Open(r.dbPath())
	if err != nil {
		return r.publish(*v)
	}
	defer db.Close()
	m, at, err := db.Position()
	if err != nil || m.Hub != base.Hub || at != (replicadb.Head{Seq: base.Head.Seq, Hash: base.Head.Hash}) {
		return r.publish(*v)
	}
	db.Step = r.halt
	err = db.Publish(at, v.meta(), v.state)
	r.written.Add(db.Written)
	if errors.Is(err, replicadb.ErrMoved) {
		return r.publish(*v)
	}
	return err
}

func (r *remote) touch(v view) error {
	db, err := replicadb.Open(r.dbPath())
	if err != nil {
		return err
	}
	defer db.Close()
	return db.Touch(v.meta())
}

func (r *remote) load() (v view, err error) {
	err = r.disk(func() error { return r.inspect(&v) })
	if err != nil {
		err = fmt.Errorf("invalid replica (tampering or corruption): %w", err)
	}
	return
}

func (r *remote) read(v *view) error { return r.inspect(v) }

func (r *remote) inspect(v *view) error {
	if !r.held() && r.legacy() {
		return r.inspectLegacy(v)
	}
	db, err := replicadb.Open(r.dbPath())
	if err != nil {
		return err
	}
	defer db.Close()
	m, s, err := db.Load()
	if err != nil {
		return err
	}
	if m.URL != r.url || m.Principal == "" {
		return errors.New("replica hub metadata changed")
	}
	seq, hash := s.Head()
	v.metadata = metadataOf(m, replicadb.Head{Seq: seq, Hash: hash})
	v.state = s
	return nil
}

func (r *remote) held() bool {
	_, err := os.Lstat(r.dbPath())
	return err == nil
}

func (r *remote) readMeta() (metadata, error) {
	var m metadata
	err := r.disk(func() error {
		if !r.held() && r.legacy() {
			return get(r.path("replica/hub.json"), &m)
		}
		db, err := replicadb.Open(r.dbPath())
		if err != nil {
			return err
		}
		defer db.Close()
		meta, head, err := db.Position()
		m = metadataOf(meta, head)
		return err
	})
	return m, err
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

func (r *remote) keepExpiries(x factory.Expiries) {
	if x == nil {
		return
	}
	b, err := json.Marshal(x)
	if err != nil {
		return
	}
	if last := r.leases.Load(); last != nil && string(*last) == string(b) {
		return
	}
	if writeAtomic(r.path(factory.ExpiriesFile), b) == nil {
		r.leases.Store(&b)
	}
}

func (r *remote) expiries() factory.Expiries {
	var x factory.Expiries
	if err := get(r.path(factory.ExpiriesFile), &x); err != nil {
		return nil
	}
	return x
}

func (r *remote) leased(v view) *factory.State { return factory.Overlaid(v.state, r.expiries()) }
