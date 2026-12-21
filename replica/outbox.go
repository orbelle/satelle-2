package replica

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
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
	err = r.enqueue(hub.Command{Op: "observe", Observation: &o, Expected: s.Principal, Origin: s.Origin})
	return err == nil, err
}

const BatchEvery = 30 * time.Second

func (s *Store) SetBatchEvery(d time.Duration) {
	if s.remote != nil {
		s.remote.every.Store(int64(max(d, time.Nanosecond)))
	}
}

func (r *remote) batchEvery() time.Duration {
	if d := r.every.Load(); d > 0 {
		return time.Duration(d)
	}
	return BatchEvery
}

func (r *remote) flushDue() bool {
	if !r.hasOutbox() {
		return false
	}
	info, err := os.Stat(r.path("outbox.flushed"))
	return err != nil || time.Since(info.ModTime()) >= r.batchEvery()
}

func (r *remote) flushed() error {
	return os.WriteFile(r.path("outbox.flushed"), nil, 0600)
}

func (r *remote) enqueue(cmd hub.Command) error {
	return lock(r.path("outbox.lock"), func() error {
		if r.quarantined() {
			return ErrQuarantined
		}
		f, err := os.OpenFile(r.path("outbox.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		err = json.NewEncoder(f).Encode(cmd)
		return errors.Join(err, hostfs.Sync(f), f.Close())
	})
}

type reportedClaim struct {
	claim factory.DriverClaim
	at    time.Time
	seq   int64
}

func (s *Store) bufferReport(c factory.DriverClaim) error {
	if err := c.ReportError(); err != nil {
		return err
	}
	r := s.remote
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	var sent factory.DriverClaim
	if err := json.Unmarshal(b, &sent); err != nil {
		return err
	}
	now := s.Now()
	r.reported.Lock()
	defer r.reported.Unlock()
	if c.SameReport(r.report.claim) && now.Sub(r.report.at) < factory.HostReportEvery {
		return nil
	}
	c.Seq = max(time.Now().UnixNano(), r.report.seq+1)
	origin := s.Origin
	origin.Host = cmp.Or(origin.Host, hostname())
	if err := r.enqueue(hub.Command{Op: factory.OpDriverReport, Driver: &c, Expected: s.Principal, Origin: origin}); err != nil {
		return err
	}
	r.report = reportedClaim{claim: sent, at: now, seq: c.Seq}
	return nil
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
		if err := outboxEntry(cmd, v.Principal); err != nil {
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
	if err := r.flushed(); err != nil {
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
		rep, err := r.send(ctx, c, *v, batchOf(cmds[:n]))
		if errors.Is(err, hub.ErrHubUpgrade) {
			return r.sendEach(ctx, c, v, cmds)
		}
		if err != nil {
			return head, err
		}
		if rep.Result != nil && rep.Result.Warning != "" {
			fmt.Fprintln(os.Stderr, "hub batch:", rep.Result.Warning)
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

func outboxEntry(cmd hub.Command, principal string) error {
	if cmd.Expected != principal {
		return fmt.Errorf("invalid outbox entry for %q", principal)
	}
	switch {
	case cmd.Op == "observe" && cmd.Observation != nil:
		return cmd.Observation.Validate()
	case cmd.Op == factory.OpDriverReport && cmd.Driver != nil:
		return cmd.Driver.ReportError()
	}
	return fmt.Errorf("invalid outbox entry for %q", principal)
}

func batchOf(cmds []hub.Command) hub.Command {
	reports := slices.ContainsFunc(cmds, func(c hub.Command) bool { return c.Driver != nil })
	if !reports {
		batch := hub.Command{Op: hub.OpObserveBatch}
		for _, cmd := range cmds {
			batch.Observations = append(batch.Observations, factory.LateObservation{Origin: cmd.Origin, Observation: *cmd.Observation})
		}
		return batch
	}
	batch := hub.Command{Op: hub.OpHostBatch}
	for _, cmd := range cmds {
		batch.Batch = append(batch.Batch, hub.BatchEntry{Origin: cmd.Origin, Observation: cmd.Observation, Report: cmd.Driver})
	}
	return batch
}
