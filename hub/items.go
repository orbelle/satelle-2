package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

const ItemsPath = "/v1/items/"

const (
	FoldFull    = "1"
	FoldActive  = "active"
	FoldChanges = "changes"
)

type BlobRef struct {
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

type ActiveFold struct {
	State  *factory.State `json:"state"`
	Stubs  []factory.Stub `json:"stubs"`
	Pinned []uint64       `json:"pinned"`

	encoded []byte
}

type plainFold ActiveFold

// MarshalJSON is the fold's encoding, made once per head when the hub
// serves it (encode), however many replicas read it.
func (f *ActiveFold) MarshalJSON() ([]byte, error) {
	if f.encoded != nil {
		return f.encoded, nil
	}
	return json.Marshal((*plainFold)(f))
}

func (f *ActiveFold) encode() error {
	b, err := json.Marshal((*plainFold)(f))
	if err != nil {
		return err
	}
	f.encoded = b
	return nil
}

func activeFoldOf(s *factory.State) *ActiveFold {
	return activeFoldWith(s, factory.ActiveSet(s), factory.Pinned(s))
}

func activeFoldWith(s *factory.State, keep map[string]bool, pinned []uint64) *ActiveFold {
	sealed := factory.Resealed(s, factory.SealVersion)
	held := *sealed
	held.Events = nil
	held.Items = make(map[string]*factory.Item, len(keep))
	stubs := []factory.Stub{}
	for id, it := range sealed.Items {
		if keep[id] {
			held.Items[id] = it
		} else {
			stubs = append(stubs, factory.StubOf(it))
		}
	}
	slices.SortFunc(stubs, func(a, b factory.Stub) int { return strings.Compare(a.ID, b.ID) })
	if pinned == nil {
		pinned = []uint64{}
	}
	return &ActiveFold{State: &held, Stubs: stubs, Pinned: pinned}
}

func (f *ActiveFold) Verify(p Position) error {
	switch {
	case f == nil || f.State == nil:
		return errors.New("missing active fold")
	case f.State.HubID != p.Hub:
		return ErrDiverged
	case len(f.State.Events) != 0:
		return errors.New("the active fold carries events")
	}
	if err := factory.VerifyPartial(factory.Head{Seq: p.Head.Seq, Hash: p.Head.Hash}, f.State, f.Stubs); err != nil {
		return err
	}
	seen := make(map[string]bool, len(f.State.Manifest))
	for id := range f.State.Items {
		seen[id] = true
	}
	for _, st := range f.Stubs {
		if seen[st.ID] {
			return fmt.Errorf("the active fold carries item %s twice", st.ID)
		}
		seen[st.ID] = true
	}
	for id := range f.State.Manifest {
		if !seen[id] {
			return fmt.Errorf("the active fold carries neither item %s nor its stub", id)
		}
	}
	for i, seq := range f.Pinned {
		if seq == 0 || seq > p.Head.Seq || i > 0 && seq <= f.Pinned[i-1] {
			return fmt.Errorf("the active fold pins event %d outside the chain or out of order", seq)
		}
	}
	return nil
}

func (c *Client) Item(ctx context.Context, id string, at uint64) (Reply, error) {
	return c.call(ctx, "GET", ItemsPath+url.PathEscape(id)+"?at="+strconv.FormatUint(at, 10), nil, nil)
}

// OnlyEpoch asks GET /v1/items/ID for the item's ID and epoch alone: no
// fields, events or blobs. A hub that predates it serves the whole item, which
// carries the epoch too.
const OnlyEpoch = "epoch"

// ItemEpoch is id's epoch as the hub holds it, the fence a driver act on a
// finished story names (a replica holds that story as a stub, without one).
func (c *Client) ItemEpoch(ctx context.Context, id string, at uint64) (uint64, error) {
	rep, err := c.call(ctx, "GET", ItemsPath+url.PathEscape(id)+"?at="+strconv.FormatUint(at, 10)+"&only="+OnlyEpoch, nil, nil)
	if err != nil {
		return 0, err
	}
	if rep.Item == nil || rep.Item.ID != id {
		return 0, fmt.Errorf("the hub served no item %s", id)
	}
	return rep.Item.Epoch, nil
}

func (h Server) serveItem(ctx context.Context, s *factory.State, path, at, only string, rep *Reply) (int, string) {
	id := strings.TrimPrefix(path, ItemsPath)
	n, err := strconv.ParseUint(at, 10, 64)
	if err != nil {
		return 400, "expected at=N"
	}
	if n > s.Sequence {
		return 409, ErrDiverged.Error()
	}
	it := s.Items[id]
	if it == nil {
		return 404, fmt.Sprintf("unknown item %q", id)
	}
	if only == OnlyEpoch {
		rep.Item = &factory.Item{ID: it.ID, Kind: it.Kind, Epoch: it.Epoch}
		return 200, ""
	}
	events := s.ItemEvents(id)
	blobs, err := citedBlobs(ctx, h.Factory.BlobStore(), it, events)
	if err != nil {
		return 503, ErrBlobStore.Error()
	}
	rep.Item, rep.Digest, rep.Blobs = it, factory.ItemDigest(it), blobs
	rep.Events = make([]Event, 0, len(events))
	for _, e := range events {
		rep.Events = append(rep.Events, Event{e.Envelope(), e.Hash})
	}
	return 200, ""
}

var blobCitation = regexp.MustCompile(`sha256:[0-9a-f]{64}`)

func citedBlobs(ctx context.Context, store blobstore.Store, it *factory.Item, events []factory.Event) ([]BlobRef, error) {
	fields, err := json.Marshal(it)
	if err != nil {
		return nil, err
	}
	texts := []string{string(fields)}
	for _, e := range events {
		texts = append(texts, e.Evidence)
	}
	out := []BlobRef{}
	seen := map[string]bool{}
	for _, text := range texts {
		for _, sum := range blobCitation.FindAllString(text, -1) {
			if seen[sum] {
				continue
			}
			seen[sum] = true
			size, held, err := blobSize(ctx, store, sum)
			if err != nil {
				return nil, err
			}
			if held {
				out = append(out, BlobRef{Digest: sum, Size: size})
			}
		}
	}
	return out, nil
}

func blobSize(ctx context.Context, store blobstore.Store, sum string) (int64, bool, error) {
	body, err := store.Open(ctx, sum)
	switch {
	case errors.Is(err, blobstore.ErrNotFound), errors.Is(err, blobstore.ErrInvalid):
		return 0, false, nil
	case err != nil:
		return 0, false, err
	}
	defer body.Close()
	n, err := io.Copy(io.Discard, body)
	return n, err == nil, err
}

func (rep Reply) CheckItem(id, hubID string, m factory.Manifest, h factory.History) error {
	seq, hash := h.Head()
	switch {
	case rep.Hub != hubID:
		return ErrDiverged
	case rep.Head.Seq == seq && rep.Head.Hash != hash:
		return ErrDiverged
	case rep.Head.Seq != seq:
		return fmt.Errorf("item %s was fetched at the hub's head %d and the replica is at %d: pull, then fetch it again", id, rep.Head.Seq, seq)
	case rep.Item == nil || rep.Item.ID != id:
		return fmt.Errorf("the hub's reply does not carry item %s", id)
	}
	entry, ok := m[id]
	switch {
	case !ok:
		return fmt.Errorf("item %s is not in the manifest at %d", id, seq)
	case factory.ItemDigest(rep.Item) != entry.Item || rep.Digest != entry.Item:
		return fmt.Errorf("item %s does not match its manifest digest at %d", id, seq)
	}
	rows := h.ItemIndex(id)
	for i, wire := range rep.Events {
		e := wire.Event(wire.Hash)
		switch {
		case e.Subject != id:
			return fmt.Errorf("event %d of item %s names %s", e.Sequence, id, e.Subject)
		case i >= len(rows) || e.Sequence != rows[i].Sequence:
			return fmt.Errorf("event %d of item %s is not the index row naming it there", e.Sequence, id)
		case ledger.HashOf(e) != rows[i].Hash || e.Hash != rows[i].Hash:
			return fmt.Errorf("event %d of item %s does not hash to the index at %d", e.Sequence, id, e.Sequence)
		}
	}
	if len(rep.Events) != len(rows) {
		return fmt.Errorf("item %s has %d events in the index and the reply carries %d", id, len(rows), len(rep.Events))
	}
	for _, b := range rep.Blobs {
		if !factory.ValidBlobDigest(b.Digest) || b.Size < 0 || b.Size > MaxBlob {
			return fmt.Errorf("item %s cites an invalid blob %q", id, b.Digest)
		}
	}
	return nil
}
