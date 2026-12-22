package ledger

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
)

// Schema is the ledger schema this binary writes.
const Schema = 3

// Actor kinds (SPEC 3.1): a person, an agent, or Satelle itself.
const (
	KindPerson  = "person"
	KindAgent   = "agent"
	KindSatelle = "satelle"
)

// ValidKind reports whether k is one of the three actor kinds.
func ValidKind(k string) bool {
	return k == KindPerson || k == KindAgent || k == KindSatelle
}

// Event is one ledger entry. The stored form keeps the schema 2 field names
// so that a schema 2 snapshot still decodes; the hash is defined over the
// canonical form (Canonical), which appendix D also uses as the /v1 event.
type Event struct {
	Sequence  uint64
	Prev      string `json:",omitempty"`
	At        string `json:",omitempty"`
	Actor     string
	ActorKind string `json:",omitempty"`
	Session   string `json:",omitempty"`
	Host      string `json:",omitempty"`
	Operation string
	Subject   string
	Station   string
	Epoch     uint64 `json:",omitempty"`
	Evidence  string
	Hash      string `json:",omitempty"`
}

// Envelope is the canonical event on the sync wire, without its hash.
type Envelope struct {
	Seq       uint64 `json:"seq"`
	Prev      string `json:"prev"`
	At        string `json:"at"`
	Actor     string `json:"actor"`
	ActorKind string `json:"actor_kind"`
	Session   string `json:"session"`
	Host      string `json:"host"`
	Op        string `json:"op"`
	Item      string `json:"item"`
	Station   string `json:"station"`
	Epoch     uint64 `json:"epoch"`
	Evidence  string `json:"evidence"`
}

func (e Event) Envelope() Envelope {
	return Envelope{e.Sequence, e.Prev, e.At, e.Actor, e.ActorKind, e.Session, e.Host, e.Operation, e.Subject, e.Station, e.Epoch, e.Evidence}
}
func (e Envelope) Event(hash string) Event {
	return Event{e.Seq, e.Prev, e.At, e.Actor, e.ActorKind, e.Session, e.Host, e.Op, e.Item, e.Station, e.Epoch, e.Evidence, hash}
}

// Canonical is the event without its hash, the form appendix D fixes: keys in
// the order seq, prev, at, actor, actor_kind, session, host, op, item,
// station, epoch, evidence, every key present (empty strings and zero
// included), no HTML escaping and no trailing newline. actor is the principal
// name; actor_kind carries its kind.
func (e Event) Canonical() []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(e.Envelope()); err != nil {
		panic(err) // only strings and integers
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
}

// HashOf is sha256(prev || canonical JSON of the event without its hash).
func HashOf(e Event) string {
	h := sha256.New()
	h.Write([]byte(e.Prev))
	h.Write(e.Canonical())
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// Head returns the sequence and hash of the last event ("" for none).
func Head(events []Event) (uint64, string) {
	if len(events) == 0 {
		return 0, ""
	}
	last := events[len(events)-1]
	return last.Sequence, last.Hash
}

// Append numbers, links and hashes e after events.
func Append(events []Event, e Event) []Event {
	seq, prev := Head(events)
	e.Sequence, e.Prev = seq+1, prev
	e.Hash = HashOf(e)
	return append(events, e)
}

// Verify checks numbering, actor kinds and the hash chain.
func Verify(events []Event) error { return Continue(0, "", events) }

func Continue(last uint64, prev string, events []Event) error {
	for i, e := range events {
		if want := last + uint64(i) + 1; e.Sequence != want {
			return fmt.Errorf("event %d out of sequence", want)
		}
		if !ValidKind(e.ActorKind) {
			return fmt.Errorf("event %d: actor kind %q is not person, agent or satelle", e.Sequence, e.ActorKind)
		}
		if e.Prev != prev {
			return fmt.Errorf("event %d: chain broken (prev %q, want %q)", e.Sequence, e.Prev, prev)
		}
		if e.Hash != HashOf(e) {
			return fmt.Errorf("event %d: hash does not match its content", e.Sequence)
		}
		prev = e.Hash
	}
	return nil
}

var prefixShape = regexp.MustCompile(`^[a-z]{3}$`)

// ValidPrefix reports whether prefix can prefix item IDs: three lowercase letters.
func ValidPrefix(prefix string) bool { return prefixShape.MatchString(prefix) }

// NewID mints prefix_<8 random hex>, retrying while taken reports a clash.
func NewID(prefix string, taken func(string) bool) (string, error) {
	return NewIDFrom(nil, prefix, taken)
}

// NewIDFrom is NewID drawing its random hex from r (nil: crypto/rand).
func NewIDFrom(r io.Reader, prefix string, taken func(string) bool) (string, error) {
	if r == nil {
		r = rand.Reader
	}
	if !ValidPrefix(prefix) {
		return "", fmt.Errorf("prefix %q must be three lowercase letters", prefix)
	}
	for range 64 {
		b := make([]byte, 4)
		if _, err := io.ReadFull(r, b); err != nil {
			return "", err
		}
		id := prefix + "_" + hex.EncodeToString(b)
		if taken == nil || !taken(id) {
			return id, nil
		}
	}
	return "", errors.New("could not mint a free item ID")
}
