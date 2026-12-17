package migrate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

type jsonKind int

const (
	jsonObject jsonKind = iota
	jsonArray
	jsonString
	jsonOther
)

type jsonNode struct {
	kind jsonKind
	keys []string
	vals map[string]*jsonNode
	arr  []*jsonNode
	str  string
	raw  string
}

func parseJSON(data []byte) (*jsonNode, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	n, err := decodeNode(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("expected one JSON value")
	}
	return n, nil
}

func decodeNode(dec *json.Decoder) (*jsonNode, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			n := &jsonNode{kind: jsonObject, vals: map[string]*jsonNode{}}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := kt.(string)
				if !ok {
					return nil, errors.New("object key is not a string")
				}
				v, err := decodeNode(dec)
				if err != nil {
					return nil, err
				}
				if _, dup := n.vals[key]; !dup {
					n.keys = append(n.keys, key)
				}
				n.vals[key] = v
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return n, nil
		case '[':
			n := &jsonNode{kind: jsonArray}
			for dec.More() {
				v, err := decodeNode(dec)
				if err != nil {
					return nil, err
				}
				n.arr = append(n.arr, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return n, nil
		}
		return nil, fmt.Errorf("unexpected %v", t)
	case string:
		return &jsonNode{kind: jsonString, str: t}, nil
	case json.Number:
		return &jsonNode{kind: jsonOther, raw: t.String()}, nil
	case bool:
		return &jsonNode{kind: jsonOther, raw: fmt.Sprint(t)}, nil
	case nil:
		return &jsonNode{kind: jsonOther, raw: "null"}, nil
	}
	return nil, fmt.Errorf("unexpected token %v", tok)
}

func (n *jsonNode) encode() []byte {
	var b bytes.Buffer
	n.write(&b, 0)
	b.WriteByte('\n')
	return b.Bytes()
}

func quoteJSON(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

func (n *jsonNode) write(b *bytes.Buffer, depth int) {
	pad := strings.Repeat("  ", depth+1)
	switch n.kind {
	case jsonObject:
		if len(n.keys) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for i, k := range n.keys {
			b.WriteString(pad + quoteJSON(k) + ": ")
			n.vals[k].write(b, depth+1)
			if i < len(n.keys)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString(strings.Repeat("  ", depth) + "}")
	case jsonArray:
		if len(n.arr) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[\n")
		for i, v := range n.arr {
			b.WriteString(pad)
			v.write(b, depth+1)
			if i < len(n.arr)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString(strings.Repeat("  ", depth) + "]")
	case jsonString:
		b.WriteString(quoteJSON(n.str))
	default:
		b.WriteString(n.raw)
	}
}

func (n *jsonNode) empty() bool {
	switch n.kind {
	case jsonObject:
		return len(n.keys) == 0
	case jsonArray:
		return len(n.arr) == 0
	}
	return false
}

func (n *jsonNode) hollow() bool {
	if n.kind != jsonObject {
		return false
	}
	for _, k := range n.keys {
		if v := n.vals[k]; v.kind == jsonObject || v.kind == jsonArray {
			return false
		}
	}
	return true
}

func (n *jsonNode) get(path ...string) *jsonNode {
	for _, k := range path {
		if n == nil || n.kind != jsonObject {
			return nil
		}
		n = n.vals[k]
	}
	return n
}

func (n *jsonNode) delete(key string) {
	delete(n.vals, key)
	for i, k := range n.keys {
		if k == key {
			n.keys = append(n.keys[:i], n.keys[i+1:]...)
			return
		}
	}
}

func (n *jsonNode) holds(match func(string) bool) bool {
	switch n.kind {
	case jsonString:
		return match(n.str)
	case jsonObject:
		for _, k := range n.keys {
			if v := n.vals[k]; v.kind == jsonString && match(v.str) {
				return true
			}
		}
	}
	return false
}

func (n *jsonNode) prune(match func(string) bool) []string {
	var removed []string
	switch n.kind {
	case jsonArray:
		kept := n.arr[:0]
		for _, v := range n.arr {
			if v.holds(match) {
				removed = append(removed, v.matched(match))
				continue
			}
			got := v.prune(match)
			removed = append(removed, got...)
			if len(got) > 0 && (v.empty() || v.hollow()) {
				continue
			}
			kept = append(kept, v)
		}
		n.arr = kept
	case jsonObject:
		for _, k := range append([]string(nil), n.keys...) {
			v := n.vals[k]
			was := v.empty()
			got := v.prune(match)
			removed = append(removed, got...)
			if len(got) > 0 && !was && v.empty() {
				n.delete(k)
			}
		}
	}
	return removed
}

func (n *jsonNode) matched(match func(string) bool) string {
	if n.kind == jsonString {
		return n.str
	}
	for _, k := range n.keys {
		if v := n.vals[k]; v.kind == jsonString && match(v.str) {
			return v.str
		}
	}
	return ""
}

func (n *jsonNode) replace(match func(string) bool, with string) []string {
	var replaced []string
	switch n.kind {
	case jsonString:
		if match(n.str) {
			replaced = append(replaced, n.str)
			n.str = with
		}
	case jsonArray:
		for _, v := range n.arr {
			replaced = append(replaced, v.replace(match, with)...)
		}
	case jsonObject:
		for _, k := range n.keys {
			replaced = append(replaced, n.vals[k].replace(match, with)...)
		}
	}
	return replaced
}

func (n *jsonNode) dropStrings(keep func(string) bool, path ...string) []string {
	arr := n.get(path...)
	if arr == nil || arr.kind != jsonArray {
		return nil
	}
	var dropped []string
	kept := arr.arr[:0]
	for _, v := range arr.arr {
		if v.kind == jsonString && !keep(v.str) {
			dropped = append(dropped, v.str)
			continue
		}
		kept = append(kept, v)
	}
	arr.arr = kept
	if len(dropped) > 0 && arr.empty() {
		parent := n.get(path[:len(path)-1]...)
		parent.delete(path[len(path)-1])
		if len(path) > 1 && parent.empty() {
			n.get(path[:len(path)-2]...).delete(path[len(path)-2])
		}
	}
	return dropped
}
