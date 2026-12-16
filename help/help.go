// Package help holds the agent-oriented help topics (SPEC 4.2): short topics,
// each with the mechanism, the format, one complete example and the
// diagnostics that apply, written for an agent that must turn a blank
// install into a working repository and steered toward Jidoka and Kaikaku.
package help

import (
	"embed"
	"fmt"
	"strings"
)

//go:embed topics/*.md
var files embed.FS

// Order lists the topics as satelle help shows them.
var Order = []string{"start", "stories", "workflows", "gates", "judges", "jidoka", "kaikaku", "constitution", "andon", "release", "packs", "hooks", "sync", "commands"}

// Topic is one help topic: its name, a one-line summary and the full text.
type Topic struct {
	Name    string `json:"name"`
	Summary string `json:"summary"`
	Body    string `json:"body"`
}

// Lookup returns the named topic.
func Lookup(name string) (Topic, bool) {
	switch name {
	case "init":
		name = "start"
	case "policy":
		name = "kaikaku"
	}
	data, err := files.ReadFile("topics/" + name + ".md")
	if err != nil || strings.ContainsAny(name, "/.") {
		return Topic{}, false
	}
	body := string(data)
	summary, _, _ := strings.Cut(body, "\n")
	return Topic{Name: name, Summary: summary, Body: body}, true
}

// Topics returns every topic in Order.
func Topics() []Topic {
	out := make([]Topic, 0, len(Order))
	for _, name := range Order {
		t, ok := Lookup(name)
		if !ok {
			panic("help: missing topic " + name)
		}
		out = append(out, t)
	}
	return out
}

// Overview is what satelle and satelle help print: what Satelle is, the
// commands, and the topics.
func Overview() string {
	var b strings.Builder
	b.WriteString("satelle: a kernel for running coding agents in Git under Jidoka (stop abnormal work at its source)\n")
	b.WriteString("and Kaikaku (change the process only as governed, reviewed work). New here? satelle help start\n\n")
	commands, _ := Lookup("commands")
	b.WriteString(commands.Body)
	b.WriteString("\nTopics (satelle help TOPIC):\n")
	for _, t := range Topics() {
		fmt.Fprintf(&b, "  %-10s %s\n", t.Name, t.Summary)
	}
	return b.String()
}
