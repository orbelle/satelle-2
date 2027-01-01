package engine

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const memoryUnits = "MGT"

type Memory struct{ most int64 }

func (m *Memory) amount() int64 {
	if m == nil {
		return 0
	}
	return m.most
}

func (m *Memory) UnmarshalText(b []byte) error {
	most, is := MemoryOf(string(b))
	if !is {
		return fmt.Errorf("memory is %q, and it is a whole number above 0 with M, G or T, such as \"8G\"", b)
	}
	m.most = most
	return nil
}

func (m Memory) MarshalText() ([]byte, error) { return []byte(MemorySaid(m.most)), nil }

func MemoryOf(text string) (amount int64, is bool) {
	if text == "" {
		return 0, false
	}
	last := len(text) - 1
	unit := strings.IndexByte(memoryUnits, text[last])
	n, err := strconv.ParseUint(text[:last], 10, 64)
	if unit < 0 || err != nil || n == 0 || n > math.MaxInt64>>(20+10*unit) {
		return 0, false
	}
	return int64(n) << (20 + 10*unit), true
}

func MemorySaid(n int64) string {
	n >>= 20
	unit := 0
	for ; unit < len(memoryUnits)-1 && n%1024 == 0; unit++ {
		n /= 1024
	}
	return strconv.FormatInt(n, 10) + memoryUnits[unit:unit+1]
}

func (s *Set) Memory(a Action) int64 {
	switch {
	case s == nil:
		return 0
	case a.Gate != "":
		return s.Gates[a.Gate].Memory.amount()
	}
	return s.Workflows[a.Workflow].Steps[a.Step].Memory.amount()
}

func (s *Set) MostMemory() (most int64) {
	if s == nil {
		return 0
	}
	for _, g := range s.Gates {
		most = max(most, g.Memory.amount())
	}
	for _, w := range s.Workflows {
		for _, step := range w.Steps {
			most = max(most, step.Memory.amount())
		}
	}
	return most
}
