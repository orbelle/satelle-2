package factory

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

const OpSessionLogStored = "session.log.stored"

type SessionLog struct {
	Session  string `json:"session"`
	Epoch    uint64 `json:"epoch"`
	Log      string `json:"log"`
	Bytes    int    `json:"bytes"`
	Dropped  int64  `json:"dropped,omitempty"`
	Withheld string `json:"withheld,omitempty"`
}

func (s *State) SessionLogOf(id string, epoch uint64) (SessionLog, bool) {
	for _, e := range s.ItemEvents(id) {
		if e.Operation != OpSessionLogStored {
			continue
		}
		var l SessionLog
		if json.Unmarshal([]byte(e.Evidence), &l) == nil && l.Epoch == epoch && l.Log != "" {
			return l, true
		}
	}
	return SessionLog{}, false
}

func (f *Factory) RecordSessionLog(id string, l SessionLog) error {
	return f.update(func(s *State) error {
		if l.Epoch == 0 || l.Log == "" || l.Session == "" {
			return errors.New("a session log names its session, epoch and blob")
		}
		it := s.Items[id]
		if it == nil {
			return fmt.Errorf("no item %s in the ledger", id)
		}
		if l.Epoch > it.Epoch {
			return fmt.Errorf("%s has had no epoch %d", id, l.Epoch)
		}
		if _, ok := s.SessionLogOf(id, l.Epoch); ok {
			return nil
		}
		s.record("satelle", OpSessionLogStored, id, it.Station, mustJSON(l))
		return nil
	})
}

func (s *State) SessionLogEpochs(id string) []uint64 {
	var out []uint64
	for _, e := range s.ItemEvents(id) {
		if e.Operation != OpSessionLogStored {
			continue
		}
		var l SessionLog
		if json.Unmarshal([]byte(e.Evidence), &l) == nil && l.Log != "" && !slices.Contains(out, l.Epoch) {
			out = append(out, l.Epoch)
		}
	}
	slices.Sort(out)
	return out
}

type streamLine struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	IsError bool   `json:"is_error"`
	Result  string `json:"result"`
	Model   string `json:"model"`
	Message *struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Errors []string `json:"errors"`
}

type streamBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
	ToolUseID string          `json:"tool_use_id"`
}

func streamBlocks(raw json.RawMessage) []streamBlock {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return []streamBlock{{Type: "text", Text: text}}
	}
	var blocks []streamBlock
	_ = json.Unmarshal(raw, &blocks)
	return blocks
}

func blockText(raw json.RawMessage) string {
	var parts []string
	for _, b := range streamBlocks(raw) {
		switch {
		case b.Type == "text":
			parts = append(parts, b.Text)
		case b.Type != "":
			parts = append(parts, "["+b.Type+"]")
		}
	}
	return strings.Join(parts, "\n")
}

func indented(w io.Writer, label, text string) {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	fmt.Fprintf(w, "%s %s\n", label, lines[0])
	for _, l := range lines[1:] {
		fmt.Fprintf(w, "    %s\n", l)
	}
}

func RenderSessionLog(r io.Reader, w io.Writer) error {
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := br.ReadBytes('\n')
		if t := bytes.TrimSpace(line); len(t) > 0 {
			renderStreamLine(w, t)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func renderStreamLine(w io.Writer, line []byte) {
	var l streamLine
	if line[0] != '{' || json.Unmarshal(line, &l) != nil || l.Type == "" {
		indented(w, "|", string(line))
		return
	}
	switch l.Type {
	case "system":
		if l.Subtype == "init" {
			fmt.Fprintf(w, "session: started (model %s)\n", cmpOr(l.Model, "-"))
		}
	case "assistant":
		if l.Message == nil {
			return
		}
		for _, b := range streamBlocks(l.Message.Content) {
			switch b.Type {
			case "text":
				if strings.TrimSpace(b.Text) != "" {
					indented(w, "assistant:", b.Text)
				}
			case "tool_use":
				indented(w, "tool "+b.Name+":", string(b.Input))
			}
		}
	case "user":
		if l.Message == nil {
			return
		}
		for _, b := range streamBlocks(l.Message.Content) {
			if b.Type != "tool_result" {
				continue
			}
			label := "  result:"
			if b.IsError {
				label = "  error:"
			}
			indented(w, label, blockText(b.Content))
		}
	case "result":
		label := "final " + cmpOr(l.Subtype, "result") + ":"
		if l.IsError {
			label = strings.TrimSpace("final error "+l.Subtype) + ":"
		}
		text := l.Result
		if text == "" && len(l.Errors) > 0 {
			text = strings.Join(l.Errors, "\n")
		}
		indented(w, label, text)
	}
}
