package factory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/kernel"
)

const OpRecordAttached = "record.attached"

type Record struct {
	Name    string `json:"name"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
	Station string `json:"station"`
	Round   int    `json:"round"`
	Epoch   uint64 `json:"epoch"`
	Seq     uint64 `json:"seq,omitempty"`
	Actor   string `json:"actor,omitempty"`
}

var ErrRecordMismatch = errors.New("the record's body does not match its hash")

func ValidRecordName(name string) bool { return kernel.RecordName.MatchString(name) }

func (f *Factory) AttachRecord(actor, id string, epoch uint64, name, sum string, size int64) (Record, error) {
	var rec Record
	err := f.update(func(s *State) error {
		if !ValidRecordName(name) {
			return fmt.Errorf("record name %q: a name is lower case letters, digits and hyphens, starting with a letter", name)
		}
		if !ValidBlobDigest(sum) {
			return fmt.Errorf("record %s: invalid body digest %q", name, sum)
		}
		it, err := s.held(actor, id, epoch, f.now().UnixMilli())
		if err != nil {
			return err
		}
		if err := f.storedSize(sum, size); err != nil {
			return fmt.Errorf("record %s: %w", name, err)
		}
		rec = Record{Name: name, SHA256: sum, Size: size, Station: it.Station, Round: s.SessionRound(id, it.Station, epoch), Epoch: epoch}
		s.record(actor, OpRecordAttached, id, it.Station, mustJSON(rec))
		rec.Seq, rec.Actor = s.Events[len(s.Events)-1].Sequence, actor
		return nil
	})
	return rec, err
}

func (f *Factory) storedSize(sum string, size int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), blobTimeout)
	defer cancel()
	r, err := f.BlobStore().Open(ctx, sum)
	if errors.Is(err, blobstore.ErrNotFound) {
		return fmt.Errorf("body %s is not stored; store the body before the record that names it", sum)
	}
	if err != nil {
		return err
	}
	defer r.Close()
	n, err := io.Copy(io.Discard, r)
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("body %s holds %d bytes, not the %d the record names", sum, n, size)
	}
	return nil
}

func RecordOf(e Event) (Record, bool) {
	if e.Operation != OpRecordAttached {
		return Record{}, false
	}
	var r Record
	if json.Unmarshal([]byte(e.Evidence), &r) != nil || r.Name == "" || !ValidBlobDigest(r.SHA256) {
		return Record{}, false
	}
	r.Seq, r.Actor = e.Sequence, e.Actor
	return r, true
}

func (s *State) Records(id string) []Record {
	var out []Record
	for _, e := range s.ItemEvents(id) {
		if r, ok := RecordOf(e); ok && e.Subject == id {
			out = append(out, r)
		}
	}
	return out
}

func (s *State) LatestRecords(id string, names []string) (found []Record, missing []string) {
	latest := map[string]Record{}
	for _, r := range s.Records(id) {
		latest[r.Name] = r
	}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		if r, ok := latest[name]; ok {
			found = append(found, r)
		} else {
			missing = append(missing, name)
		}
	}
	return found, missing
}

func MissingRecordsCause(station string, missing []string) string {
	return fmt.Sprintf("station %s reads the record %s, which the item does not hold; a session attaches it with satelle attach NAME --file F", station, strings.Join(missing, ", "))
}

type RecordBody struct {
	Record
	Body []byte
}

func ReadRecord(blob func(string) ([]byte, error), r Record) ([]byte, error) {
	body, err := blob(r.SHA256)
	if err != nil {
		if errors.Is(err, blobstore.ErrMismatch) {
			return nil, fmt.Errorf("record %s at %s: %w", r.Name, r.SHA256, ErrRecordMismatch)
		}
		return nil, fmt.Errorf("record %s at %s: %w", r.Name, r.SHA256, err)
	}
	if BlobDigest(body) != r.SHA256 {
		return nil, fmt.Errorf("record %s at %s: %w", r.Name, r.SHA256, ErrRecordMismatch)
	}
	return body, nil
}

func ReadRecords(blob func(string) ([]byte, error), records []Record) ([]RecordBody, error) {
	out := make([]RecordBody, 0, len(records))
	for _, r := range records {
		body, err := ReadRecord(blob, r)
		if err != nil {
			return nil, err
		}
		out = append(out, RecordBody{Record: r, Body: body})
	}
	return out, nil
}
