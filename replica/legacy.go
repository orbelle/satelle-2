package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/hostfs"
	"github.com/orbelle/satelle/v2/replica/replicadb"
)

var legacyFiles = []string{"snapshot.json", "events.jsonl", "head", "hub.json"}

func (r *remote) legacy() bool {
	_, err := os.Lstat(r.path("replica/snapshot.json"))
	return err == nil
}

func (r *remote) inspectLegacy(v *view) error {
	var head hub.Head
	if err := get(r.path("replica/hub.json"), &v.metadata); err != nil {
		return err
	}
	if err := get(r.path("replica/head"), &head); err != nil {
		return err
	}
	if v.URL != r.url || v.Principal == "" {
		return errors.New("replica hub metadata changed")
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
		if uint64(len(s.Events)) == s.Sequence {
			break
		}
		if !bytes.HasSuffix(line, []byte("\n")) {
			return errors.New("replica history ends inside an event")
		}
		var e hub.Event
		if err := json.Unmarshal(line, &e); err != nil {
			return err
		}
		s.Events = append(s.Events, e.Event(e.Hash))
	}
	if uint64(len(s.Events)) != s.Sequence {
		return errors.New("replica history is shorter than its fold")
	}
	at := hub.At(&s)
	switch {
	case at.Hub != v.Hub:
		return errors.New("replica history does not match head")
	case head == v.Head && at == v.Position:
	case head.Seq > 0 && head.Seq < at.Head.Seq && s.Events[head.Seq-1].Hash == head.Hash && (v.Head == head || v.Position == at):
		v.Position = at
	default:
		return errors.New("replica history does not match head")
	}
	if err := factory.VerifyReplica(&s); err != nil {
		return err
	}
	v.state = &s
	return nil
}

func (r *remote) migrate(ctx context.Context) error {
	return r.withSync(ctx, func() error {
		if !r.legacy() || r.quarantined() {
			return nil
		}
		var v view
		if err := r.disk(func() error { return r.inspectLegacy(&v) }); err != nil {
			return r.quarantine(v, hub.Position{}, err)
		}
		r.principal = v.Principal
		if err := r.disk(func() error { return r.adopt(&v) }); err != nil {
			return err
		}
		if err := r.step("replica.db"); err != nil {
			return err
		}
		c, err := r.client()
		if err != nil {
			return nil
		}
		if err := r.pull(ctx, c, &v, nil); err != nil {
			if errors.Is(err, ErrQuarantined) {
				return err
			}
			return nil
		}
		if err := r.step("pulled"); err != nil {
			return err
		}
		return r.disk(func() error {
			for _, name := range legacyFiles {
				if err := os.Remove(r.path("replica/" + name)); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
			return hostfs.SyncDir(r.path("replica"))
		})
	})
}

func (r *remote) adopt(legacy *view) error {
	if v, ok := r.continues(*legacy); ok {
		*legacy = v
		return nil
	}
	legacy.state = factory.Reduce(factory.Resealed(legacy.state, factory.SealVersion))
	return r.convert(*legacy)
}

func (r *remote) continues(legacy view) (view, bool) {
	var v view
	if !r.held() || r.inspect(&v) != nil || v.Hub != legacy.Hub || v.Principal != legacy.Principal || v.Head.Seq < legacy.Head.Seq {
		return view{}, false
	}
	if legacy.Head.Seq == 0 {
		return v, true
	}
	row, ok := v.state.IndexAt(legacy.Head.Seq)
	return v, ok && row.Hash == legacy.Head.Hash
}

func (r *remote) convert(v view) error {
	tmp, err := os.MkdirTemp(r.path("replica"), ".migrate-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	n, err := replicadb.Create(filepath.Join(tmp, replicadb.File), v.meta(), v.state)
	r.written.Add(n)
	if err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(tmp, replicadb.File), r.dbPath()); err != nil {
		return err
	}
	return hostfs.SyncDir(r.path("replica"))
}

func (r *remote) step(name string) error {
	if r.halt == nil {
		return nil
	}
	return r.halt(name)
}
