package factory

import (
	"encoding/json"
)

func ownedMembers(b []byte) ([]member, error) {
	if ms, ok := splitMembers(b); ok {
		return ms, nil
	}
	return objectMembers(b)
}

func splitMembers(b []byte) ([]member, bool) {
	if !json.Valid(b) {
		return nil, false
	}
	i := skipSpace(b, 0)
	if i >= len(b) || b[i] != '{' {
		return nil, false
	}
	i = skipSpace(b, i+1)
	if b[i] == '}' {
		return nil, true
	}
	var out []member
	for {
		end, plain := stringEnd(b, i)
		if !plain {
			return nil, false
		}
		key := b[i:end]
		i = skipSpace(b, skipSpace(b, end)+1)
		vend := valueEnd(b, i)
		out = append(out, member{key: key, name: string(key[1 : len(key)-1]), value: json.RawMessage(b[i:vend:vend])})
		i = skipSpace(b, vend)
		if b[i] == '}' {
			return out, true
		}
		i = skipSpace(b, i+1)
	}
}

func skipSpace(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}
	return i
}

func stringEnd(b []byte, i int) (int, bool) {
	plain := true
	for j := i + 1; j < len(b); j++ {
		switch c := b[j]; {
		case c == '"':
			return j + 1, plain
		case c == '\\':
			plain = false
			j++
		case c >= 0x80:
			plain = false
		}
	}
	return len(b), false
}

func valueEnd(b []byte, i int) int {
	switch b[i] {
	case '"':
		end, _ := stringEnd(b, i)
		return end
	case '{', '[':
		depth := 0
		for j := i; j < len(b); j++ {
			switch b[j] {
			case '"':
				end, _ := stringEnd(b, j)
				j = end - 1
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return j + 1
				}
			}
		}
		return len(b)
	}
	j := i
	for j < len(b) && b[j] != ',' && b[j] != '}' && b[j] != ']' && b[j] != ' ' && b[j] != '\t' && b[j] != '\n' && b[j] != '\r' {
		j++
	}
	return j
}
