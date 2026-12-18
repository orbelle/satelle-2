package factory

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/ledger"
)

type UnseededStory struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
}

type Unseeded struct {
	Events  uint64          `json:"events"`
	Stories []UnseededStory `json:"stories"`
	Blobs   []string        `json:"blobs,omitempty"`
}

func (u Unseeded) StoryIDs() []string {
	ids := make([]string, len(u.Stories))
	for i, st := range u.Stories {
		ids[i] = st.ID
	}
	return ids
}

func (u Unseeded) Summary() string {
	stories := fmt.Sprintf("%d stories", len(u.Stories))
	if len(u.Stories) > 0 {
		stories += " (" + strings.Join(u.StoryIDs(), ", ") + ")"
	}
	return fmt.Sprintf("%d events and %s, recorded by people and never seeded", u.Events, stories)
}

var ErrSeeded = errors.New("the hub was seeded: its ledger is a factory's, never archived by a seed")

const SeededMarker = "SEEDED"

func MarkSeeded(dir string, head Head) error {
	return publishOnce(filepath.Join(dir, SeededMarker), []byte(mustJSON(head)))
}

func (f *Factory) SeededAt() (*Head, error) {
	if f.Dir == "" {
		return nil, nil
	}
	b, err := os.ReadFile(filepath.Join(f.Dir, SeededMarker))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read the seed marker: %w", err)
	}
	var head Head
	if err := json.Unmarshal(b, &head); err != nil {
		return nil, fmt.Errorf("cannot read the seed marker: %w", err)
	}
	return &head, nil
}

var peopleOps = map[string]bool{
	"principal.add": true, "token.add": true, "token.rm": true,
	"story.new": true, OpStoryRevise: true, OpStoryTag: true, OpStoryConfirm: true, OpStoryCancel: true,
	OpStoryClose: true, OpStoryImport: true, OpPark: true, OpUnpark: true, OpPrioritySet: true, OpPriorityClear: true,
}

var storyBlob = regexp.MustCompile(`sha256:[0-9a-f]{64}`)

func UnseededWork(s *State) (Unseeded, error) {
	var u Unseeded
	if len(s.Events) == 0 {
		return u, errors.New("the hub holds no ledger")
	}
	if first := s.Events[0]; first.Operation != "init" {
		return u, fmt.Errorf("the hub's ledger does not start with init: event 1 is %s", first.Operation)
	}
	attached := map[string]bool{}
	for _, e := range s.Events[1:] {
		switch {
		case e.Operation == OpHubSeeded || e.Operation == OpHubRetired:
			return u, fmt.Errorf("%w: event %d is %s", ErrSeeded, e.Sequence, e.Operation)
		case e.Operation == OpSeal:
			continue
		case !peopleOps[e.Operation]:
			return u, fmt.Errorf("the hub's ledger holds work beyond people's: event %d is %s %s by %s", e.Sequence, e.Operation, e.Subject, e.Actor)
		case e.ActorKind != ledger.KindPerson:
			return u, fmt.Errorf("the hub's ledger holds work beyond people's: event %d is %s %s by %s, recorded as %s, not a person", e.Sequence, e.Operation, e.Subject, e.Actor, cmp.Or(e.ActorKind, "no kind"))
		}
		if it := s.Items[e.Subject]; it != nil && it.Kind == StoryKind {
			for _, sum := range storyBlob.FindAllString(e.Evidence, -1) {
				attached[sum] = true
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Kind != StoryKind {
			return u, fmt.Errorf("the hub's ledger holds %s, which is no story", id)
		}
		if it.Station != "" || it.Lease != nil || it.Run != nil || it.Git != nil || it.Train != nil {
			return u, fmt.Errorf("the hub's ledger holds story %s worked on at the hub", id)
		}
		u.Stories = append(u.Stories, UnseededStory{ID: id, Title: it.Fields["title"]})
	}
	u.Events = s.Sequence
	u.Blobs = slices.Sorted(maps.Keys(attached))
	return u, nil
}

func (f *Factory) heldBlobs() ([]string, error) {
	l, ok := f.BlobStore().(blobstore.Lister)
	if !ok {
		return nil, fmt.Errorf("the blob store %T cannot list the blobs it holds", f.BlobStore())
	}
	ctx, cancel := context.WithTimeout(context.Background(), blobTimeout)
	defer cancel()
	return l.Digests(ctx)
}

func (f *Factory) NeverSeeded() error {
	head, err := f.SeededAt()
	if err != nil {
		return err
	}
	if head != nil {
		return fmt.Errorf("%w: a seed imported its ledger at event %d", ErrSeeded, head.Seq)
	}
	return nil
}

func (f *Factory) Unseeded(s *State) (Unseeded, error) {
	if err := f.NeverSeeded(); err != nil {
		return Unseeded{}, err
	}
	u, err := UnseededWork(s)
	if err != nil {
		return u, err
	}
	held, err := f.heldBlobs()
	if err != nil {
		return u, err
	}
	for _, sum := range held {
		if !slices.Contains(u.Blobs, sum) {
			return u, fmt.Errorf("%w no story attaches: %s", ErrBlankHoldsBlobs, sum)
		}
	}
	u.Blobs = held
	return u, nil
}

func (f *Factory) ReplaceUnseeded(swap func(unseeded *State, work Unseeded) error) error {
	return f.serialized(func() error {
		s, err := f.Snapshot()
		if err != nil {
			return err
		}
		u, err := f.Unseeded(s)
		if err != nil {
			return err
		}
		return swap(s, u)
	})
}
