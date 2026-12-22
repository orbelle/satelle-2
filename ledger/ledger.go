// Package ledger defines the schema 3 event, its hash chain and the prefixed
// IDs of ledger items. It performs no file I/O; the store lives in factory.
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
	"sync/atomic"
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
	hashed.Add(1)
	h := sha256.New()
	h.Write([]byte(e.Prev))
	h.Write(e.Canonical())
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

var hashed atomic.Uint64

func Hashed() uint64 { return hashed.Load() }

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

// Seal recomputes sequence links and hashes in place. It is used once, when
// an unchained (schema 1 or 2) history is carried into schema 3.
func Seal(events []Event) {
	prev := ""
	for i := range events {
		events[i].Prev = prev
		events[i].Hash = HashOf(events[i])
		prev = events[i].Hash
	}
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

// Prefixes maps item kinds to ID prefixes. request is the kernel's own kind;
// story, goal and candidate are the kinds the first example workflows declared, known
// here so that intake works before any policy is applied (SPEC 3.3).
var Prefixes = map[string]string{"request": "req", "story": "sto", "goal": "gol", "candidate": "cnd"}

// IntakeKinds are the kinds the kernel mints without a policy declaring
// them: requests (the Andon cord) and stories (satelle story new). Their
// built-in prefixes stay taken unless a policy redeclares the kind.
var IntakeKinds = []string{"request", "story"}

var idPattern = regexp.MustCompile(`^([a-z]{3})_[0-9a-f]{8}$`)

// ParseID returns the prefix of a well-formed item ID such as sto_1a2b3c4d.
func ParseID(id string) (string, bool) {
	m := idPattern.FindStringSubmatch(id)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// CheckID verifies that id is well formed and carries kind's prefix from the
// built-in map (Prefixes). A ledger with an applied policy uses CheckPrefix
// with the prefix the policy declares for the kind.
func CheckID(kind, id string) error {
	return CheckPrefix(kind, Prefixes[kind], id)
}

// CheckPrefix verifies that id is well formed and, when want is not empty,
// carries the prefix want declared for kind.
func CheckPrefix(kind, want, id string) error {
	prefix, ok := ParseID(id)
	if !ok {
		return fmt.Errorf("item ID %q is not <prefix>_<8 hex>", id)
	}
	if want != "" && prefix != want {
		return fmt.Errorf("item %s: kind %s takes prefix %s_", id, kind, want)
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

// NewHubID mints the hub identity recorded at init (SPEC 7).
func NewHubID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "hub_" + hex.EncodeToString(b), nil
}

func Mismatch(events []Event) (uint64, string) {
	prev := ""
	for i, e := range events {
		seq := uint64(i + 1)
		switch {
		case e.Sequence != seq:
			return seq, "out of sequence"
		case e.Prev != prev:
			return seq, "previous hash does not link"
		case e.Hash != HashOf(e):
			return seq, "hash does not match its content"
		}
		prev = e.Hash
	}
	return 0, ""
}

func (e Event) EvidenceDigest() string {
	sum := sha256.Sum256([]byte(e.Evidence))
	return "sha256:" + hex.EncodeToString(sum[:])
}
