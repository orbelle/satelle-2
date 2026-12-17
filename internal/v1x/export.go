package v1x

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const MaxLine = 64 << 20

type Summary struct {
	ID       string          `json:"id"`
	Kind     string          `json:"kind"`
	Title    string          `json:"title"`
	Status   string          `json:"status"`
	Category string          `json:"category,omitempty"`
	Tags     []string        `json:"tags,omitempty"`
	Body     string          `json:"body,omitempty"`
	Criteria []string        `json:"criteria,omitempty"`
	HeadHash string          `json:"head_hash,omitempty"`
	Record   json.RawMessage `json:"record,omitempty"`
}

type Event struct {
	Seq     int64           `json:"seq,omitempty"`
	ID      string          `json:"id"`
	Item    string          `json:"item,omitempty"`
	Kind    string          `json:"kind"`
	Actor   string          `json:"actor"`
	At      time.Time       `json:"at"`
	Payload json.RawMessage `json:"payload,omitempty"`
	Prev    string          `json:"prev,omitempty"`
	Hash    string          `json:"hash"`
}

type Attachment struct {
	Name          string    `json:"name"`
	SHA256        string    `json:"sha256,omitempty"`
	Size          int64     `json:"size,omitempty"`
	MediaType     string    `json:"media_type,omitempty"`
	Actor         string    `json:"actor,omitempty"`
	StoredAt      time.Time `json:"stored_at,omitzero"`
	Body          *string   `json:"body,omitempty"`
	ContentBase64 *string   `json:"content_base64,omitempty"`
}

func (a Attachment) Content() ([]byte, error) {
	switch {
	case a.ContentBase64 != nil:
		return base64.StdEncoding.DecodeString(*a.ContentBase64)
	case a.Body != nil:
		return []byte(*a.Body), nil
	}
	return nil, fmt.Errorf("attachment %q carries no body", a.Name)
}

type Item struct {
	Line        int          `json:"-"`
	Summary     Summary      `json:"summary"`
	Events      []Event      `json:"events"`
	Attachments []Attachment `json:"attachments"`
}

func Read(r io.Reader) ([]Item, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), MaxLine)
	var out []Item
	seen := map[string]int{}
	n := 0
	for sc.Scan() {
		n++
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var it Item
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&it); err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		it.Line = n
		it.Summary.ID = strings.TrimSpace(it.Summary.ID)
		if it.Summary.ID == "" {
			return nil, fmt.Errorf("line %d: the item's summary has no id", n)
		}
		if first, ok := seen[it.Summary.ID]; ok {
			return nil, fmt.Errorf("line %d: 1.x item %s is already on line %d", n, it.Summary.ID, first)
		}
		seen[it.Summary.ID] = n
		out = append(out, it)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("line %d: %w", n+1, err)
	}
	return out, nil
}

func (it Item) Title() string {
	if t := strings.TrimSpace(it.Summary.Title); t != "" {
		return t
	}
	return it.Summary.ID
}

func (it Item) Body() string {
	if it.Summary.Body != "" {
		return it.Summary.Body
	}
	var rec map[string]any
	if json.Unmarshal(it.Summary.Record, &rec) != nil {
		return ""
	}
	for _, key := range []string{"body", "description"} {
		if s, ok := rec[key].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func (it Item) Criteria() []string {
	if len(it.Summary.Criteria) > 0 {
		return it.Summary.Criteria
	}
	var rec map[string]json.RawMessage
	if json.Unmarshal(it.Summary.Record, &rec) != nil {
		return nil
	}
	for _, key := range []string{"criteria", "acceptance_criteria", "acceptance"} {
		var list []string
		if json.Unmarshal(rec[key], &list) == nil && len(list) > 0 {
			return list
		}
	}
	return nil
}

var ErrChain = errors.New("1.x chain does not verify")

func (it Item) Verify() error {
	if len(it.Events) == 0 {
		return fmt.Errorf("%w: no events", ErrChain)
	}
	prev := ""
	for i, e := range it.Events {
		item := e.Item
		if item == "" {
			item = it.Summary.ID
		}
		if item != it.Summary.ID {
			return fmt.Errorf("%w: event %d (%s) names item %s", ErrChain, i+1, e.ID, item)
		}
		if e.Prev != "" && e.Prev != prev {
			return fmt.Errorf("%w: event %d (%s) follows %s, not %s", ErrChain, i+1, e.ID, e.Prev, cmpOr(prev, "the start"))
		}
		e.Item, e.Prev = item, prev
		sum, err := HashOf(e)
		if err != nil {
			return fmt.Errorf("%w: event %d (%s): %v", ErrChain, i+1, e.ID, err)
		}
		if sum != e.Hash {
			return fmt.Errorf("%w: event %d (%s) hashes to %s, not its recorded %s", ErrChain, i+1, e.ID, sum, e.Hash)
		}
		prev = sum
	}
	if h := it.Summary.HeadHash; h != "" && h != prev {
		return fmt.Errorf("%w: the summary's head %s is not the last event's hash %s", ErrChain, h, prev)
	}
	return nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func Canonical(e Event) ([]byte, error) {
	payload, err := canonicalPayload(e.Payload)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString(`{"actor":`)
	writeString(&b, e.Actor)
	b.WriteString(`,"at":`)
	writeString(&b, e.At.UTC().Format(time.RFC3339Nano))
	b.WriteString(`,"id":`)
	writeString(&b, e.ID)
	b.WriteString(`,"item":`)
	writeString(&b, e.Item)
	b.WriteString(`,"kind":`)
	writeString(&b, e.Kind)
	b.WriteString(`,"payload":`)
	b.Write(payload)
	b.WriteString(`,"prev":`)
	writeString(&b, e.Prev)
	b.WriteByte('}')
	return b.Bytes(), nil
}

func HashOf(e Event) (string, error) {
	c, err := Canonical(e)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(c)
	return hex.EncodeToString(sum[:]), nil
}

func canonicalPayload(p []byte) ([]byte, error) {
	if len(bytes.TrimSpace(p)) == 0 || bytes.Equal(bytes.TrimSpace(p), []byte("null")) {
		return []byte("null"), nil
	}
	dec := json.NewDecoder(bytes.NewReader(p))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("payload is not JSON: %w", err)
	}
	if dec.More() {
		return nil, errors.New("payload is more than one JSON value")
	}
	return encode(v)
}

func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

func writeString(b *bytes.Buffer, s string) {
	out, _ := encode(s)
	b.Write(out)
}

type History struct {
	Format   int     `json:"format"`
	V1ID     string  `json:"v1_id"`
	Verified bool    `json:"verified"`
	Summary  Summary `json:"summary"`
	Events   []Event `json:"events"`
}

const HistoryFormat = 1

func (it Item) History(verified bool) ([]byte, error) {
	events := it.Events
	if events == nil {
		events = []Event{}
	}
	return json.Marshal(History{Format: HistoryFormat, V1ID: it.Summary.ID, Verified: verified, Summary: it.Summary, Events: events})
}

func ReadHistory(data []byte) (History, error) {
	var h History
	if err := json.Unmarshal(data, &h); err != nil {
		return History{}, err
	}
	if h.Format != HistoryFormat {
		return History{}, fmt.Errorf("1.x history format %d, want %d", h.Format, HistoryFormat)
	}
	return h, nil
}

func (it *Item) Seal() error {
	prev := ""
	for i := range it.Events {
		e := &it.Events[i]
		e.Item, e.Prev = it.Summary.ID, prev
		sum, err := HashOf(*e)
		if err != nil {
			return err
		}
		e.Hash, prev = sum, sum
	}
	it.Summary.HeadHash = prev
	return nil
}

func (it Item) JSONLine() ([]byte, error) { return json.Marshal(it) }
