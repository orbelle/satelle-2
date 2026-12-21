package hub

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

const SnapshotPath = "/v1/snapshot"

const SnapshotsAtOnce = 2

const SnapshotRetryAfter = time.Second

const SnapshotRetryBudget = time.Minute

const snapshotLastPause = 8 * time.Second

const snapshotChunk = 32 << 10

var ErrSnapshotsBusy = errors.New("the hub is already sending as many snapshots as it sends at once")

var snapshotSlots = make(chan struct{}, SnapshotsAtOnce)

func admitSnapshot() (func(), bool) {
	select {
	case snapshotSlots <- struct{}{}:
		return func() { <-snapshotSlots }, true
	default:
		return nil, false
	}
}

func writeSnapshot(w io.Writer, rep Reply, s *factory.State) error {
	rep.State = nil
	var head bytes.Buffer
	enc := json.NewEncoder(&head)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rep); err != nil {
		return err
	}
	envelope := bytes.TrimRight(head.Bytes(), "\n")
	if len(envelope) < 2 || envelope[len(envelope)-1] != '}' {
		return errors.New("the snapshot reply is not a JSON object")
	}
	out := bufio.NewWriterSize(w, snapshotChunk)
	out.Write(envelope[:len(envelope)-1])
	if len(envelope) > 2 {
		out.WriteString(",")
	}
	out.WriteString(`"state":`)
	if s == nil {
		out.WriteString("null")
	} else if err := s.WriteJSON(out); err != nil {
		return err
	}
	out.WriteString("}\n")
	return out.Flush()
}

func (c *Client) Snapshot(ctx context.Context) (Reply, error) {
	end := time.Now().Add(SnapshotRetryBudget)
	after := c.after
	if after == nil {
		after = time.After
	}
	var pause, waited time.Duration
	for {
		rep, err := c.call(ctx, "GET", SnapshotPath, nil, nil)
		asked, shed := RetryAfter(err)
		if !shed || !Busy(err) {
			return rep, err
		}
		pause = min(max(2*pause, SnapshotRetryAfter), snapshotLastPause)
		wait := max(pause+rand.N(pause/2+1), asked)
		if waited+wait > SnapshotRetryBudget || time.Now().Add(wait).After(end) {
			return rep, err
		}
		if deadline, ok := ctx.Deadline(); ok && time.Now().Add(wait).After(deadline) {
			return rep, err
		}
		select {
		case <-ctx.Done():
			return rep, err
		case <-after(wait):
		}
		waited += wait
	}
}
