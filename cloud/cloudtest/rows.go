package cloudtest

import (
	"bytes"
	"encoding/binary"
	"sync"
	"testing"
)

type Sent struct {
	mu   sync.Mutex
	rows [][][]byte
	said []string
}

func (s *Sent) Said() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	said := s.said
	s.said = nil
	return said
}

func (s *Sent) Take() [][][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := s.rows
	s.rows = nil
	return rows
}

func Rows(t testing.TB, address string) (string, *Sent) {
	t.Helper()
	all := &Sent{}
	return carried(t, address, func() (asks, answers sight) {
		texts := map[string]string{}
		return func(kind byte, body []byte) { all.asks(texts, kind, body) }, all.answers
	}), all
}

func (s *Sent) asks(texts map[string]string, kind byte, body []byte) {
	first, rest, _ := bytes.Cut(body, []byte{0})
	second, _, _ := bytes.Cut(rest, []byte{0})
	text := ""
	switch kind {
	case 'P':
		text = string(second)
		texts[string(first)] = text
	case 'B':
		text = texts[string(second)]
	case 'Q':
		text = string(first)
	default:
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.said = append(s.said, text)
}

func (s *Sent) answers(kind byte, body []byte) {
	if kind != 'D' {
		return
	}
	row := make([][]byte, binary.BigEndian.Uint16(body))
	body = body[2:]
	for i := range row {
		size := int32(binary.BigEndian.Uint32(body))
		if body = body[4:]; size >= 0 {
			row[i], body = body[:size], body[size:]
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows = append(s.rows, row)
}
