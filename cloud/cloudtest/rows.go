package cloudtest

import (
	"encoding/binary"
	"sync"
	"testing"
)

type Sent struct {
	mu   sync.Mutex
	rows [][][]byte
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
		return func(byte, []byte) {}, all.answers
	}), all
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
