package replica

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/hostfs"
)

func (r *remote) hasOutbox() bool {
	info, err := os.Stat(r.path("outbox.jsonl"))
	return err == nil && info.Size() != 0
}

func (r *remote) outbox() ([]byte, error) {
	b, err := os.ReadFile(r.path("outbox.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

func (s *Store) Observe(op, item string, evidence any, once bool) (bool, error) {
	if s.remote == nil {
		return s.local().Observe(op, item, evidence, once)
	}
	r := s.remote
	b, err := json.Marshal(evidence)
	if err != nil {
		return false, err
	}
	var meta struct {
		Epoch uint64 `json:"epoch"`
	}
	if err := json.Unmarshal(b, &meta); err != nil {
		return false, err
	}
	if meta.Epoch == 0 {
		meta.Epoch = s.Epoch
	}
	o := factory.Observation{ID: rand.Text(), Op: op, Item: item, LeaseItem: s.LeaseItem, Epoch: meta.Epoch, At: time.Now(), Evidence: b}
	if err := o.Validate(); err != nil {
		return false, err
	}
	if r.acting != "" {
		_, err := s.run(r.acting, hub.Command{Op: "observe", Observation: &o})
		return err == nil, err
	}
	err = lock(r.path("outbox.lock"), func() error {
		if r.quarantined() {
			return ErrQuarantined
		}
		f, err := os.OpenFile(r.path("outbox.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		err = json.NewEncoder(f).Encode(hub.Command{Op: "observe", Observation: &o, Expected: s.Principal, Origin: s.Origin})
		return errors.Join(err, hostfs.Sync(f), f.Close())
	})
	return err == nil, err
}

// A hook may append while a flush is in flight. Remove only the acknowledged
// prefix, and only after verifying the hub head. Lost responses replay by ID.
func (r *remote) flush(ctx context.Context, c *hub.Client, v *view) error {
	var prefix []byte
	err := lock(r.path("outbox.lock"), func() error { var err error; prefix, err = r.outbox(); return err })
	if err != nil || len(prefix) == 0 {
		return err
	}
	var cmds []hub.Command
	var sizes []int
	for line := range bytes.Lines(prefix) {
		var cmd hub.Command
		if err := json.Unmarshal(line, &cmd); err != nil {
			return err
		}
		if cmd.Op != "observe" || cmd.Expected != v.Principal || cmd.Observation == nil {
			return fmt.Errorf("invalid outbox entry for %q", v.Principal)
		}
		if err := cmd.Observation.Validate(); err != nil {
			return err
		}
		cmds, sizes = append(cmds, cmd), append(sizes, len(line))
	}
	head, err := r.sendOutbox(ctx, c, v, cmds, sizes)
	if err != nil {
		return err
	}
	if err := r.pull(ctx, c, v, &head); err != nil {
		return err
	}
	return lock(r.path("outbox.lock"), func() error {
		b, err := r.outbox()
		if err != nil {
			return err
		}
		if !bytes.HasPrefix(b, prefix) {
			return errors.New("outbox changed during flush")
		}
		return writeAtomic(r.path("outbox.jsonl"), b[len(prefix):])
	})
}

const outboxBatchBytes = 512 << 10

func (r *remote) sendOutbox(ctx context.Context, c *hub.Client, v *view, cmds []hub.Command, sizes []int) (hub.Position, error) {
	var head hub.Position
	for len(cmds) > 0 {
		n, size := 0, 0
		for n < len(cmds) && n < hub.MaxObservationBatch && (n == 0 || size+sizes[n] <= outboxBatchBytes) {
			size += sizes[n]
			n++
		}
		batch := hub.Command{Op: hub.OpObserveBatch}
		for _, cmd := range cmds[:n] {
			batch.Observations = append(batch.Observations, factory.LateObservation{Origin: cmd.Origin, Observation: *cmd.Observation})
		}
		rep, err := r.send(ctx, c, *v, batch)
		if errors.Is(err, hub.ErrHubUpgrade) {
			return r.sendEach(ctx, c, v, cmds)
		}
		if err != nil {
			return head, err
		}
		head, cmds, sizes = rep.Position, cmds[n:], sizes[n:]
	}
	return head, nil
}

func (r *remote) sendEach(ctx context.Context, c *hub.Client, v *view, cmds []hub.Command) (hub.Position, error) {
	var head hub.Position
	for _, cmd := range cmds {
		rep, err := r.send(ctx, c, *v, cmd)
		if err != nil {
			return head, err
		}
		head = rep.Position
	}
	return head, nil
}
