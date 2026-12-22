package host

import (
	"cmp"
	"encoding/json"
	"strings"
)

type message struct {
	Type      string
	Subtype   string
	SessionID string          `json:"session_id"`
	ToolUseID string          `json:"tool_use_id"`
	ToolName  string          `json:"tool_name"`
	IsError   bool            `json:"is_error"`
	Output    json.RawMessage `json:"structured_output"`
	Result    string
	Errors    []string
	Message   json.RawMessage
}

type block struct {
	Type      string
	ID        string
	Name      string
	Input     map[string]any
	ToolUseID string `json:"tool_use_id"`
	IsError   bool   `json:"is_error"`
	Content   json.RawMessage
}

func readMessages(line []byte, a *answer) (m message, blocks []block) {
	if json.Unmarshal(line, &m) != nil {
		return m, nil
	}
	var body struct{ Content []block }
	json.Unmarshal(m.Message, &body)
	for _, b := range body.Content {
		if b.Type == "tool_use" {
			a.calls[b.ID] = describe(b)
		}
	}
	a.session = cmp.Or(m.SessionID, a.session)
	if m.Type == "error" {
		if json.Unmarshal(m.Message, &a.fault) != nil {
			a.fault = string(m.Message)
		}
		a.fault = cmp.Or(a.fault, "it reports an error and does not say which")
	}
	if m.Type == "result" {
		if m.IsError {
			a.fault = cmp.Or(strings.Join(m.Errors, "; "), m.Result, m.Subtype)
		} else {
			a.judged(m.Output)
		}
	}
	return m, body.Content
}

func describe(b block) string {
	for _, key := range []string{"command", "file_path", "path", "target_file", "pattern", "url"} {
		if v, ok := b.Input[key].(string); ok {
			return b.Name + " " + v
		}
	}
	return b.Name
}
