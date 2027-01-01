package factory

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

func readMessages(line []byte, a *Answer, verbs map[string]string) (m message, blocks []block) {
	if json.Unmarshal(line, &m) != nil {
		return m, nil
	}
	var body struct {
		Model   string
		Content []block
	}
	json.Unmarshal(m.Message, &body)
	if body.Model != "<synthetic>" {
		a.Ran = cmp.Or(body.Model, a.Ran)
	}
	for _, b := range body.Content {
		if b.Type == "tool_use" {
			a.Calls[b.ID] = describe(b)
		}
		if m.Type == "assistant" {
			a.does(b, verbs)
		}
	}
	a.Session = cmp.Or(m.SessionID, a.Session)
	a.Began = a.Began || m.SessionID != "" || m.Type == "assistant" || m.Type == "result" && !m.IsError
	if m.Type == "error" {
		if json.Unmarshal(m.Message, &a.Fault) != nil {
			a.Fault = string(m.Message)
		}
		a.Fault = cmp.Or(a.Fault, "it reports an error and does not say which")
	}
	if m.Type == "result" {
		if m.IsError {
			a.Fault = cmp.Or(strings.Join(m.Errors, "; "), m.Result, m.Subtype)
		} else {
			a.Judged(m.Output)
		}
	}
	return m, body.Content
}

func (a *Answer) does(b block, verbs map[string]string) {
	switch b.Type {
	case "text":
		a.Did = writing
	case "tool_use":
		a.Did = b.Name
		if verb := verbs[b.Name]; verb != "" {
			a.Did = strings.TrimSpace(verb + " " + target(b.Input))
		}
	}
}

func describe(b block) string {
	return strings.TrimSpace(b.Name + " " + target(b.Input))
}

func target(input map[string]any) string {
	for _, key := range []string{"command", "commandline", "file_path", "path", "target_file", "targetfile", "pattern", "url"} {
		for name, value := range input {
			if v, ok := value.(string); ok && strings.EqualFold(name, key) {
				return v
			}
		}
	}
	return ""
}
