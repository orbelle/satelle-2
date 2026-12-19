// Package help holds the agent-oriented help topics (SPEC 4.2): short topics,
// each with the mechanism, the format, one complete example and the
// diagnostics that apply, written for an agent that must turn a blank
// install into a working repository and steered toward Jidoka and Kaikaku.
package help

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"strings"
)

//go:embed topics/*.md topics/commands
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
	if name == "" || strings.ContainsAny(name, "/.") {
		return Topic{}, false
	}
	body, err := read(files, "topics/"+name)
	if err != nil {
		return Topic{}, false
	}
	summary, _, _ := strings.Cut(body, "\n")
	return Topic{Name: name, Summary: summary, Body: body}, true
}

func read(fsys fs.FS, name string) (string, error) {
	if data, err := fs.ReadFile(fsys, name+".md"); err == nil {
		return string(data), nil
	}
	return Assemble(fsys, name)
}

func Assemble(fsys fs.FS, dir string) (string, error) {
	var b strings.Builder
	err := fs.WalkDir(fsys, dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Ext(name) != ".md" {
			return err
		}
		data, err := fs.ReadFile(fsys, name)
		b.Write(data)
		return err
	})
	if err != nil {
		return "", err
	}
	return b.String(), nil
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
