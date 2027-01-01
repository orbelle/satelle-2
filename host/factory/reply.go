package factory

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

var (
	replyBegins = regexp.MustCompile(`(?s)^\{\s*("(\\.|[^"\\])*"\s*(:|$)|('[^']*'|\w+)\s*:)`)
	replyCut    = regexp.MustCompile(`^\{\s*("[^"]*)?$`)
	replyNames  = regexp.MustCompile(`(?i)\b(verdict|action|answer)\b["']?\s*(:|$)`)
	replyHolds  = regexp.MustCompile(`(?i)\b(verdict|action|answer|reason)\b["']?\s*(:|$)`)
)

type replied struct {
	verdict string
	action  bool
	word    string
}

func lastAnswer(text string) (last json.RawMessage) {
	var first replied
	cut := false
	for at := 0; at < len(text); {
		rest := text[at:]
		if rest[0] != '{' || !replyBegins.MatchString(rest) && !replyCut.MatchString(rest) {
			at++
			continue
		}
		object, end := wholeObject(rest)
		if object == nil {
			end = brokenObject(rest, end)
			cut = cut || replyCut.MatchString(rest) || replyNames.MatchString(rest[:end])
			at += end
			continue
		}
		at += end
		says, is := repliedIn(object)
		if !is {
			continue
		}
		if last != nil && says != first {
			return nil
		}
		first, last, cut = says, object, false
	}
	if cut {
		return nil
	}
	return last
}

func repliedIn(object json.RawMessage) (says replied, is bool) {
	var a Answer
	a.Judged(object)
	says = replied{verdict: string(a.Verdict), action: len(a.Action) != 0}
	if says == (replied{}) {
		says.word = a.Word
	}
	return says, says != replied{}
}

func wholeObject(text string) (object json.RawMessage, end int) {
	made, from := escapedControls(text)
	read := json.NewDecoder(strings.NewReader(made))
	err := read.Decode(&object)
	if err == nil {
		return object, from[read.InputOffset()]
	}
	var broken *json.SyntaxError
	if errors.As(err, &broken) {
		return nil, max(1, from[min(int(broken.Offset)-1, len(made))])
	}
	return nil, len(text)
}

func escapedControls(text string) (string, []int) {
	const hex = "0123456789abcdef"
	var made []byte
	var from []int
	quoted, escaped := false, false
	for i := range len(text) {
		c := text[i]
		if quoted && !escaped && c < ' ' {
			made = append(made, '\\', 'u', '0', '0', hex[c>>4], hex[c&15])
			from = append(from, i, i, i, i, i, i)
			continue
		}
		made, from = append(made, c), append(from, i)
		if c == '"' && !escaped {
			quoted = !quoted
		}
		escaped = quoted && c == '\\' && !escaped
	}
	return string(made), append(from, len(text))
}

func brokenObject(text string, read int) (end int) {
	depth := 0
	for i := range len(text) {
		switch text[i] {
		case '{':
			depth++
		case '}':
			depth--
		}
		if depth == 0 {
			return max(read, i+1)
		}
	}
	if replyHolds.MatchString(text[:read]) {
		return len(text)
	}
	return read
}
