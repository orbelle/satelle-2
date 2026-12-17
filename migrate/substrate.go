package migrate

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/orbelle/satelle/v2/policy"
)

type packCopy struct{ pack, file, why string }

var packCopies = []packCopy{
	{"jidoka-delivery", "kinds/story.toml", "the story shape (jidoka-delivery pack)"},
	{"jidoka-delivery", "gates.toml", "the gates (jidoka-delivery and kaikaku packs)"},
	{"jidoka-delivery", "skills/plan.md", "skill (jidoka-delivery pack)"},
	{"jidoka-delivery", "skills/coder.md", "skill (jidoka-delivery pack)"},
	{"jidoka-delivery", "skills/code-review.md", "skill (jidoka-delivery pack)"},
	{"jidoka-delivery", "principles/jidoka.md", "principle (jidoka-delivery pack)"},
	{"jidoka-delivery", "principles/story-shape.md", "principle (jidoka-delivery pack)"},
	{"jidoka-delivery", "scripts/pr.sh", "the pr command's script (jidoka-delivery pack)"},
	{"jidoka-delivery", "agents.toml", "the agent pool and rosters (jidoka-delivery pack)"},
	{"kaikaku", "workflows/substrate.toml", "the substrate workflow for process changes (kaikaku pack)"},
	{"kaikaku", "skills/substrate.md", "skill (kaikaku pack)"},
	{"kaikaku", "skills/recover.md", "skill (kaikaku pack)"},
	{"kaikaku", "skills/constitution-review.md", "skill (kaikaku pack)"},
	{"kaikaku", "principles/mechanism-vs-substrate.md", "principle (kaikaku pack)"},
	{"kaikaku", "principles/reference-not-restate.md", "principle (kaikaku pack)"},
	{"kaikaku", "scripts/land.sh", "the land command's script (kaikaku pack)"},
	{"andon", "requests.toml", "the request policies (andon pack)"},
}

const kaikakuGates = `validate = { kind = "check", command = "validate" }
weakening = { kind = "check", builtin = "weakening" }
constitution = { kind = "judge", skill = "constitution-review", roster = "constitution", panel = 1, combine = "all" }
process-approve = { kind = "approval", role = "reviewer" }
`

func packFile(pack, file string) ([]byte, error) {
	return fs.ReadFile(policy.Packs, "packs/"+pack+"/"+file)
}

func withoutComments(file string, data []byte) []byte {
	var keep []string
	for i, line := range strings.Split(string(data), "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasSuffix(file, ".toml") && strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "#:schema"):
			continue
		case strings.HasSuffix(file, ".sh") && strings.HasPrefix(t, "#") && !(i == 0 && strings.HasPrefix(t, "#!")) && !strings.HasPrefix(t, "# shellcheck"):
			continue
		}
		keep = append(keep, line)
	}
	return []byte(strings.TrimLeft(strings.Join(keep, "\n"), "\n"))
}

func withoutGate(data []byte, name string) []byte {
	var keep []string
	for _, line := range strings.Split(string(data), "\n") {
		if key, _, ok := strings.Cut(line, "="); ok && strings.TrimSpace(key) == name {
			continue
		}
		keep = append(keep, line)
	}
	return []byte(strings.Join(keep, "\n"))
}

func deliveryWorkflow(commands []string) string {
	gates := []string{`"unit"`}
	for _, c := range commands {
		if c == "vet" {
			gates = append(gates, `"vet"`)
		}
	}
	quoted := make([]string, len(commands))
	for i, c := range commands {
		quoted[i] = fmt.Sprintf("%q", c)
	}
	return `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "backlog"

[stations]
backlog = { gates = ["story-shape"], return = "backlog", rounds = 2, next = "code" }
unit = { gates = [` + strings.Join(gates, ", ") + `], return = "code", rounds = 3, next = "approval" }
approval = { gates = ["cold-review", "approve"], return = "code", rounds = 3, next = "approved" }
approved = { wait = "candidate", next = "done" }
done = { terminal = true }

[stations.code]
role = "developer"
agent = "claude"
skill = "coder"
worktree = true
scope.write = ["**"]
scope.deny = [".satelle/**", ".claude/**", ".grok/**", ".pi/**", ".cursor/**"]
commands = [` + strings.Join(quoted, ", ") + `]
gates = ["scope"]
return = "code"
rounds = 3
next = "unit"
`
}

func tomlQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func settingsTOML(name string, members []Member) string {
	var b strings.Builder
	fmt.Fprintf(&b, "name = %s\nmode = \"observe\"\n", tomlQuote(name))
	for _, m := range members {
		fmt.Fprintf(&b, "\n[members.%s]\n", tomlKey(m.Name))
		if m.Origin != "" {
			fmt.Fprintf(&b, "origin = %s\n", tomlQuote(m.Origin))
		}
		fmt.Fprintf(&b, "main = %s\n", tomlQuote(m.Main))
		if m.Workflow != "" {
			fmt.Fprintf(&b, "default_workflow = %s\n", tomlQuote(m.Workflow))
		}
		if len(m.Commands) > 0 {
			fmt.Fprintf(&b, "\n[members.%s.commands]\n", tomlKey(m.Name))
			for _, k := range sortedKeys(m.Commands) {
				fmt.Fprintf(&b, "%s = %s\n", tomlKey(k), tomlQuote(m.Commands[k]))
			}
		}
	}
	b.WriteString("\n[hooks.claude]\nmode = \"observe\"\n\n[jidoka]\nrepeat = 2\nwindow = \"14d\"\nrefusals = 3\ncorrection = \"substrate\"\n")
	return b.String()
}

func tomlKey(k string) string {
	for _, r := range k {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return tomlQuote(k)
		}
	}
	return k
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

type frontMatter struct {
	title, description string
	body               string
}

func splitFrontMatter(text string) frontMatter {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var fm frontMatter
	for _, fence := range []string{"---", "+++"} {
		if !strings.HasPrefix(text, fence+"\n") {
			continue
		}
		head, body, ok := strings.Cut(text[len(fence)+1:], "\n"+fence+"\n")
		if !ok {
			continue
		}
		for _, line := range strings.Split(head, "\n") {
			key, value, found := strings.Cut(line, ":")
			if fence == "+++" {
				key, value, found = strings.Cut(line, "=")
			}
			if !found {
				continue
			}
			value = strings.Trim(strings.TrimSpace(value), `"'`)
			switch strings.TrimSpace(key) {
			case "title":
				fm.title = value
			case "description", "summary":
				fm.description = value
			}
		}
		fm.body = strings.TrimSpace(body)
		return fm
	}
	fm.body = strings.TrimSpace(text)
	return fm
}

func firstHeading(body string) string {
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "# ") {
			return strings.TrimSpace(line[2:])
		}
	}
	return ""
}

func withoutFirstHeading(body string) string {
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "# ") {
			return strings.TrimSpace(strings.Join(append(slices.Clone(lines[:i]), lines[i+1:]...), "\n"))
		}
	}
	return body
}

func firstSentence(text string) string {
	for _, para := range strings.Split(text, "\n\n") {
		para = strings.TrimSpace(para)
		if para == "" || strings.HasPrefix(para, "#") {
			continue
		}
		para = strings.Join(strings.Fields(strings.TrimLeft(para, "-* ")), " ")
		if i := strings.Index(para, ". "); i > 0 {
			para = para[:i+1]
		}
		return cut(para, 200)
	}
	return ""
}

func constitution(title, summary, body string) []byte {
	if summary == "" {
		summary = firstSentence(body)
	}
	if summary == "" {
		summary = title + ", moved from Satelle 1.x to Satelle 2."
	}
	return []byte(fmt.Sprintf("+++\ntitle = %s\nsummary = %s\n+++\n# %s\n\n%s\n", tomlQuote(title), tomlQuote(summary), title, strings.TrimSpace(body)))
}

type principle struct {
	file, title, description string
	body                     []byte
}

func readPrinciples(dir, prefix string) []principle {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []principle
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		fm := splitFrontMatter(string(data))
		title := firstHeading(fm.body)
		body := fm.body
		if title == "" {
			title = fm.title
			if title == "" {
				title = strings.TrimSuffix(e.Name(), ".md")
			}
			body = "# " + title + "\n\n" + body
		}
		desc := fm.description
		if desc == "" {
			desc = firstSentence(withoutFirstHeading(fm.body))
		}
		out = append(out, principle{file: prefix + e.Name(), title: title, description: desc, body: []byte(strings.TrimSpace(body) + "\n")})
	}
	return out
}
