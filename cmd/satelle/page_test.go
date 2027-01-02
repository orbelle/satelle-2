package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/lead"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

var (
	heading     = regexp.MustCompile(`^  (\S.*?)(?:  +(.*))?$`)
	optionName  = regexp.MustCompile(`--[a-z]+(?:-[a-z]+)*`)
	ofJSON      = regexp.MustCompile(`(?m)^(.+) take --json\.$`)
	fenced      = regexp.MustCompile("(?ms)^ *```[a-z]*\n(.*?)^ *```")
	inlined     = regexp.MustCompile("`([^`]+)`")
	invocation  = regexp.MustCompile(`(?:^|[\s(])(?:satelle(?:-2)?|"\$SATELLE") (-{0,2}[a-z][^|);&]*)`)
	variable    = regexp.MustCompile(`\bSATELLE(?:_[A-Z]+)*\b`)
	joined      = regexp.MustCompile(`moveEnv\+"([A-Z]+)=`)
	continued   = regexp.MustCompile(`\\\n\s*`)
	shellRemark = regexp.MustCompile(`\s#.*`)
)

func commandNames() []string {
	ofPrograms := map[string][]string{installAutomode: factory.Automodes(), installBrief: factory.Briefed(), installOwns: factory.Asking()}
	var names []string
	for _, name := range slices.Concat(slices.Collect(maps.Keys(anywhere)), slices.Collect(maps.Keys(outside)), slices.Collect(maps.Keys(commands))) {
		if ofPrograms[name] == nil {
			names = append(names, name)
		}
		for _, program := range ofPrograms[name] {
			names = append(names, program+" "+name)
		}
	}
	slices.Sort(names)
	return names
}

func commandOf(words []string, names []string) string {
	for n := min(3, len(words)); n > 0; n-- {
		if name := strings.Join(words[:n], " "); slices.Contains(names, name) {
			return name
		}
	}
	return ""
}

type helped struct{ options, said []string }

func ofHelp(t *testing.T, text string) map[string]*helped {
	t.Helper()
	found := map[string]*helped{}
	var now *helped
	for _, line := range strings.Split(text, "\n") {
		m := heading.FindStringSubmatch(line)
		if m == nil || strings.HasPrefix(line, "   ") {
			if now != nil && line != "" && line[0] == ' ' {
				now.said[len(now.said)-1] += " " + strings.TrimSpace(line)
			}
			continue
		}
		if strings.HasPrefix(m[1], "satelle ") {
			continue
		}
		for _, form := range strings.Split(m[1], ", ") {
			var name []string
			for _, word := range strings.Fields(form) {
				if !regexp.MustCompile(`^[a-z-]+$`).MatchString(word) || len(name) > 0 && word[0] == '-' {
					break
				}
				name = append(name, word)
			}
			key := strings.Join(name, " ")
			if found[key] == nil {
				found[key] = &helped{}
			}
			now = found[key]
			if form[0] != '-' {
				now.options = append(now.options, optionName.FindAllString(form, -1)...)
			}
			now.said = append(now.said, m[2])
		}
	}
	m := ofJSON.FindStringSubmatch(text)
	if m == nil {
		t.Fatal("the help does not say which commands take --json")
	}
	for _, name := range regexp.MustCompile(`, | and `).Split(m[1], -1) {
		if found[name] == nil {
			t.Fatalf("the help says that %q takes --json, and does not list it", name)
		}
		found[name].options = append(found[name].options, "--json")
	}
	for _, c := range found {
		slices.Sort(c.options)
		c.options = slices.Compact(c.options)
	}
	return found
}

func optionsOfTheProgram(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := []string{lead.Takes}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				text, _ := strconv.Unquote(lit.Value)
				if optionName.FindString(text) == text && text != "" && anywhere[text] == nil {
					found = append(found, text)
				}
			}
			return true
		})
	}
	slices.Sort(found)
	return slices.Compact(found)
}

func TestTheHelpNamesEveryCommandAndOptionAndNoOther(t *testing.T) {
	t.Parallel()
	listed := ofHelp(t, usage)
	if got, want := slices.Sorted(maps.Keys(listed)), commandNames(); !slices.Equal(got, want) {
		t.Errorf("the help lists the commands\n%q\nand the program has\n%q", got, want)
	}
	var options []string
	for _, c := range listed {
		options = append(options, c.options...)
	}
	slices.Sort(options)
	if got, want := slices.Compact(options), optionsOfTheProgram(t); !slices.Equal(got, want) {
		t.Errorf("the help lists the options\n%q\nand the program has\n%q", got, want)
	}
	if got := ofHelp(t, usage+"\n  paint ROOM [--red]      paint it\n\nlog take --json.\n"); got["paint"] == nil || !slices.Equal(got["paint"].options, []string{"--red"}) {
		t.Errorf("a command that the program does not have is not found in the help: %v", got["paint"])
	}
}

func page(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func codeOf(text string) (lines []string) {
	for _, m := range fenced.FindAllStringSubmatch(text, -1) {
		for _, line := range strings.Split(continued.ReplaceAllString(m[1], " "), "\n") {
			lines = append(lines, shellRemark.ReplaceAllString(line, ""))
		}
	}
	for _, m := range inlined.FindAllStringSubmatch(fenced.ReplaceAllString(text, ""), -1) {
		lines = append(lines, strings.Join(strings.Fields(m[1]), " "))
	}
	return lines
}

func namedOn(text string, names []string) (found, unknown []string) {
	for _, line := range codeOf(text) {
		if anywhere[line] != nil {
			found = append(found, line)
		}
		for _, m := range invocation.FindAllStringSubmatch(line, -1) {
			name := commandOf(strings.Fields(m[1]), names)
			if name == "" {
				unknown = append(unknown, line)
				continue
			}
			found = append(found, name)
			for _, option := range optionName.FindAllString(strings.TrimPrefix(m[1], name), -1) {
				found = append(found, name+" "+option)
			}
		}
	}
	return found, unknown
}

func TestThePagesNameEveryCommandWithItsOptionsAndNoOther(t *testing.T) {
	t.Parallel()
	names := commandNames()
	var has []string
	for name, c := range ofHelp(t, usage) {
		has = append(has, name)
		for _, option := range c.options {
			has = append(has, name+" "+option)
		}
	}
	slices.Sort(has)
	var named []string
	for _, file := range []string{"docs/FACTORY.md", "docs/RUN.md", "docs/SUBSTRATE.md", "docs/MACHINES.md", "README.md"} {
		found, unknown := namedOn(page(t, file), names)
		if len(unknown) != 0 {
			t.Errorf("%s names a command that satelle does not have: %q", file, unknown)
		}
		if gone := testutil.Without(found, has); len(gone) != 0 {
			t.Errorf("%s names an option that the help does not have: %q", file, gone)
		}
		if file == "docs/RUN.md" || file == "docs/SUBSTRATE.md" {
			named = append(named, found...)
		}
	}
	if missing := testutil.Without(has, named); len(missing) != 0 {
		t.Errorf("neither RUN.md nor SUBSTRATE.md names %q", missing)
	}
	found, unknown := namedOn("Run `satelle paint ROOM`, or\n\n```sh\nsatelle join \\\n  --red   # satelle leave\n```\n", names)
	if !slices.Equal(unknown, []string{"satelle paint ROOM"}) || !slices.Equal(found, []string{"join", "join --red"}) {
		t.Errorf("the check finds %q and %q", found, unknown)
	}
}

func repeats(text string, listed map[string]*helped) (found []string) {
	flat := strings.ToLower(strings.Join(strings.Fields(strings.ReplaceAll(text, "`", "")), " "))
	for name, c := range listed {
		for _, said := range c.said {
			for _, part := range strings.Split(said, "; ") {
				if len(strings.Fields(part)) > 3 && strings.Contains(flat, strings.ToLower(part)) {
					found = append(found, name+": "+part)
				}
			}
		}
	}
	return found
}

func TestWhatACommandDoesIsSaidOnlyInTheHelp(t *testing.T) {
	t.Parallel()
	listed := ofHelp(t, usage)
	for _, file := range []string{"docs/FACTORY.md", "docs/RUN.md", "docs/SUBSTRATE.md", "docs/MACHINES.md", "docs/HOSTING.md", "docs/PLATFORMS.md", "README.md"} {
		for _, again := range repeats(page(t, file), listed) {
			t.Errorf("%s says again what the help says of %s", file, again)
		}
	}
	if got := repeats("Know that `unhold` will Take a story\noff hold.", listed); len(got) != 1 {
		t.Errorf("a page that repeats the help is not found: %q", got)
	}
}

func variablesOfTheProgram(t *testing.T, files []string, dirs ...string) (found []string) {
	t.Helper()
	for _, dir := range dirs {
		before := len(files)
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case d.IsDir() && slices.Contains([]string{"testdata", "hosttest"}, d.Name()):
				return filepath.SkipDir
			case !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go"):
				files = append(files, path)
			}
			return nil
		})
		if err != nil || len(files) == before {
			t.Fatalf("%s holds no file of the program: %v", dir, err)
		}
	}
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		found = append(found, variable.FindAllString(string(data), -1)...)
		for _, m := range joined.FindAllStringSubmatch(string(data), -1) {
			found = append(found, "SATELLE_MOVE_"+m[1])
		}
	}
	slices.Sort(found)
	return slices.Compact(found)
}

func variablesOf(text string) []string {
	return slices.DeleteFunc(variable.FindAllString(text, -1), func(name string) bool { return strings.HasPrefix(name, "SATELLE_TEST_") })
}

func TestThePagesNameEveryVariableAndNoOther(t *testing.T) {
	t.Parallel()
	has := variablesOfTheProgram(t, []string{"../../scripts/install.sh", "../../images.toml"}, ".", "../../host", "../../engine")
	named := variablesOf(page(t, "docs/RUN.md") + page(t, "docs/SUBSTRATE.md"))
	if missing := testutil.Without(has, named); len(missing) != 0 {
		t.Errorf("neither RUN.md nor SUBSTRATE.md names %q", missing)
	}
	if gone := testutil.Without(append(named, variablesOf(page(t, "docs/MACHINES.md"))...), has); len(gone) != 0 {
		t.Errorf("RUN.md, SUBSTRATE.md or MACHINES.md names %q, which the program does not know", gone)
	}
	if got := testutil.Without(variablesOf("Set `SATELLE_COLOUR` and `SATELLE_TEST_BROWSER`."), has); !slices.Equal(got, []string{"SATELLE_COLOUR"}) {
		t.Errorf("the check finds %q", got)
	}
	dir := t.TempDir()
	for below, name := range map[string]string{"work": "SATELLE_COLOUR", "hosttest": "SATELLE_SMELL"} {
		if err := os.Mkdir(filepath.Join(dir, below), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, below, "env.go"), []byte("package sample\n\nvar of = \""+name+"=\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := variablesOfTheProgram(t, nil, dir); !slices.Equal(got, []string{"SATELLE_COLOUR"}) {
		t.Errorf("the variables of a package below are %q", got)
	}
}
