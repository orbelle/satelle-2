package satelle

import (
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var markdownLink = regexp.MustCompile(`\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)

func TestAC3NoMarkdownLinkPointsAtAMissingFile(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	checked := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".md" {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		for _, m := range markdownLink.FindAllStringSubmatch(stripCodeBlocks(string(raw)), -1) {
			target := m[1]
			if u, err := url.Parse(target); err != nil || u.Scheme != "" || strings.HasPrefix(target, "#") || strings.HasPrefix(target, "//") {
				continue
			}
			file, _, _ := strings.Cut(target, "#")
			file, _, _ = strings.Cut(file, "?")
			if file == "" {
				continue
			}
			resolved := filepath.Join(filepath.Dir(path), filepath.FromSlash(file))
			if strings.HasPrefix(file, "/") {
				resolved = filepath.Join(root, filepath.FromSlash(file))
			}
			checked++
			if _, err := os.Stat(resolved); err != nil {
				t.Errorf("AC3: %s links to %s, which does not exist", rel, target)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("AC3: no relative Markdown link was found to check")
	}
}

func stripCodeBlocks(text string) string {
	var b strings.Builder
	fenced := false
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") || strings.HasPrefix(strings.TrimSpace(line), "~~~") {
			fenced = !fenced
			continue
		}
		if !fenced {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func TestAC7TheDocumentsSayThatJoinSetsUpTheService(t *testing.T) {
	t.Parallel()
	for name, wants := range map[string][]string{
		"SPEC.md": {"\n- Join sets up the service.", "--no-service", "service install --replace"},
		"RUN.md":  {"\n`satelle join` sets up the service", "\nsatelle join --no-service ", "\nsatelle service install --replace ", "without systemd"},
	} {
		raw, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", name))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range wants {
			if !strings.Contains(string(raw), want) {
				t.Errorf("AC7: docs/%s does not say %q", name, want)
			}
		}
	}
}

func TestAC7TheSpecSaysHowLoadHistoryAndTheHardLimitWorkTogether(t *testing.T) {
	t.Parallel()
	for name, wants := range map[string][]string{
		"SPEC.md":      {"\n- A factory can set one hard limit of stories at work", "the smallest of the hard limit, what the load of the machines allows together, and what the history allows", "parked at the end of its step"},
		"SUBSTRATE.md": {"\n### How many stories a factory runs\n", "Without it `7d`", "Without it 5", "Without it `parallel.limit`", "`cpu = 85`, `memory = 10`, `down = \"1m\"`"},
		"RUN.md":       {"The same goes for the table `parallel`"},
	} {
		text := mustRead(t, filepath.Join(repoRoot(t), "docs", name))
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("AC7: docs/%s does not say %q", name, want)
			}
		}
	}
}

func TestAC8TheRunDocumentNamesTheWorkerCommand(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "RUN.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\n## Make another machine a worker\n", "\nsatelle worker nuc ", "--trust", "loginctl enable-linger"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("AC8: docs/RUN.md does not say %q", want)
		}
	}
}

func TestAC2TheDocumentsSayHowAnAIClientMayChangeAFactory(t *testing.T) {
	t.Parallel()
	for name, wants := range map[string][]string{
		"SPEC.md": {"made as the person signed in, or by an AI client in its own name for that person.", "\n- An AI client changes a factory only where the person has let it, for each factory, in the browser. What a workflow leaves to a person alone waits there for that person."},
		"RUN.md":  {"\nTo let a client change a factory, open **Clients**", "`Claude for ann`", "| `raise` |", "| `change` |", "| `move` |", "| `answer` |", "| `start` |", "| `take_back` |", "| `act` |", "| `form` |"},
	} {
		text := mustRead(t, filepath.Join(repoRoot(t), "docs", name))
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("AC2: docs/%s does not say %q", name, want)
			}
		}
	}
}

func TestAC10TheDocumentsDescribeTheSettingAndTheCommand(t *testing.T) {
	t.Parallel()
	for name, wants := range map[string][]string{
		"SPEC.md":      {"\nThe orchestrator or a person can start one story on a commit that is not applied. It is a trial:"},
		"SUBSTRATE.md": {"\n### A trial of a commit\n", "\n[trial]\nends = ", "| `trial.ends` |", "| `trial.secrets` |", "by the rules of the version it is on"},
		"RUN.md":       {"\n## Try a commit before it is applied\n", "\nsatelle story new story.toml --commit COMMIT ", "\nsatelle story ls --commit COMMIT --json "},
	} {
		raw, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", name))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range wants {
			if !strings.Contains(string(raw), want) {
				t.Errorf("AC10: docs/%s does not say %q", name, want)
			}
		}
	}
}

func TestAC9TheRunDocumentSaysHowToConnect(t *testing.T) {
	t.Parallel()
	_, section, found := strings.Cut(mustRead(t, filepath.Join(repoRoot(t), "docs", "RUN.md")), "\n## Connect an AI client\n")
	section, _, _ = strings.Cut(section, "\n## ")
	for _, want := range []string{"SERVER/mcp", "claude mcp add --transport http satelle SERVER/mcp", "on the web", "on a phone", "**Clients**"} {
		if !found || !strings.Contains(section, want) {
			t.Errorf("AC9: docs/RUN.md does not say %q in its section on AI clients", want)
		}
	}
}

func TestAC1TheDocumentsSayWhoseTheLimitIsAndWhatIsFinishedNext(t *testing.T) {
	t.Parallel()
	for name, wants := range map[string][]string{
		"SPEC.md":      {"is the factory's, not the kernel's", "The kernel counts and orders.", "The limit is a consideration", "\n- Finishing comes before starting.", "what to finish next"},
		"SUBSTRATE.md": {"\n### Which item is next\n", "\n#### A gate that judges the room\n", "Where such a gate judges a move, the table does not."},
		"RUN.md":       {"\n## Finish what holds the most back\n", "\nsatelle order "},
	} {
		text := mustRead(t, filepath.Join(repoRoot(t), "docs", name))
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("AC1: docs/%s does not say %q", name, want)
			}
		}
	}
}

func TestAC7TheDocumentsDescribeAHoldAndWhomAParkedStepIsFor(t *testing.T) {
	t.Parallel()
	for name, wants := range map[string][]string{
		"SUBSTRATE.md": {"\n| `steps.NAME.for` |", "\nA story on hold is not counted", "shown beside the limit"},
		"RUN.md":       {"\n## Put a story on hold\n", "\nsatelle hold sto_1 --after ", "\nsatelle hold sto_1 --until ", "\nsatelle unhold ", "Update every machine", "is for the orchestrator, is on hold"},
		"SPEC.md":      {"\nA hold is not a route:", "are not in that count", "how many are on hold is shown beside the limit"},
	} {
		text := mustRead(t, filepath.Join(repoRoot(t), "docs", name))
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("AC7: docs/%s does not say %q", name, want)
			}
		}
	}
}

func TestTheDocumentsNameTwoServicesAC10(t *testing.T) {
	t.Parallel()
	flat := func(name string) string {
		return strings.Join(strings.Fields(mustRead(t, filepath.Join(repoRoot(t), filepath.FromSlash(name)))), " ")
	}
	for name, wants := range map[string][]string{
		"docs/SPEC.md": {"Two services, each one binary and one app: server (public pages, sign-in, MCP and factory pages) and hub (the workers' protocol).",
			"Workers keep working while the server deploys.", "A release swaps the server first, then the hub. When it starts,", "Both services report through one shared component."},
		"docs/HOSTING.md": {"defines the container images of two services:", "Start the server first, then the hub; nothing is done to the database before.", "## The public pages",
			"`SATELLE_SERVER_SITE_URL` is no longer read."},
	} {
		for _, want := range wants {
			if !strings.Contains(flat(name), want) {
				t.Errorf("AC10: %s does not say %q", name, want)
			}
		}
	}
	for _, name := range []string{"docs/HOSTING.md", "docs/SPEC.md", "docs/RUN.md", "README.md"} {
		text := strings.ToLower(flat(name))
		for _, gone := range []string{"three services", "then web", "then the site", "web or server", "builds the four"} {
			if strings.Contains(text, gone) {
				t.Errorf("AC10: %s still says %q", name, gone)
			}
		}
	}
}
