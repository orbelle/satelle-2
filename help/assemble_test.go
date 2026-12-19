package help

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

var fragmentName = regexp.MustCompile(`^[0-9]{3}-[a-z0-9-]+(\.md)?$`)

func TestAC2TheCommandsTopicIsItsFragmentsJoinedInNameOrder(t *testing.T) {
	commands, ok := Lookup("commands")
	if !ok {
		t.Fatal("no commands topic")
	}
	var joined strings.Builder
	groups := 0
	err := fs.WalkDir(files, "topics/commands", func(name string, d fs.DirEntry, err error) error {
		if err != nil || name == "topics/commands" {
			return err
		}
		if !fragmentName.MatchString(d.Name()) {
			t.Errorf("%s: a fragment is named NNN-name.md and a group NNN-name", name)
		}
		if d.IsDir() {
			groups++
			if _, err := fs.Stat(files, name+"/000-group.md"); err != nil {
				t.Errorf("%s: a group starts with 000-group.md", name)
			}
			return nil
		}
		data, err := fs.ReadFile(files, name)
		if !strings.HasSuffix(string(data), "\n") {
			t.Errorf("%s: a fragment ends with a newline", name)
		}
		joined.Write(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if commands.Body != joined.String() {
		t.Fatal("the commands topic is not its fragments joined")
	}
	var headings []string
	for _, line := range strings.Split(commands.Body, "\n") {
		if line != "" && !strings.HasPrefix(line, " ") {
			headings = append(headings, line)
		}
	}
	want := []string{"Every command, grouped; global flags go before the command.", "Setup", "Hub (satelle help sync)", "Harness (satelle help hooks)",
		"Intake", "Driver (satelle help workflows: the agent pool and launchers)", "Work",
		"Agent commands (run in a story worktree; they act on its lease)", "Operator", "Read"}
	if groups != len(want)-1 || strings.Join(headings[:len(want)], "\n") != strings.Join(want, "\n") {
		t.Fatalf("headings %q in %d groups, want %q", headings, groups, want)
	}
	if !strings.HasSuffix(commands.Body, "\nExit status: 0 success, 2 a refusal or hold, 1 another failure.\n") {
		t.Fatal("the topic no longer ends with the exit status")
	}
	if !strings.Contains(Overview(), commands.Body) {
		t.Fatal("the overview does not carry the assembled commands")
	}
}

func TestAC2ANewCommandIsANewFragmentPlacedByItsName(t *testing.T) {
	fsys := fstest.MapFS{
		"t/000-preamble.md":        {Data: []byte("Every command\n")},
		"t/010-setup/000-group.md": {Data: []byte("Setup\n")},
		"t/010-setup/010-a.md":     {Data: []byte("    satelle a\n")},
		"t/010-setup/020-c.md":     {Data: []byte("    satelle c\n")},
		"t/999-trailer.md":         {Data: []byte("Exit status\n")},
	}
	before, err := Assemble(fsys, "t")
	if err != nil {
		t.Fatal(err)
	}
	fsys["t/010-setup/015-b.md"] = &fstest.MapFile{Data: []byte("    satelle b\n")}
	fsys["t/010-setup/030-d.md"] = &fstest.MapFile{Data: []byte("    satelle d\n")}
	after, err := Assemble(fsys, "t")
	if err != nil {
		t.Fatal(err)
	}
	if before != "Every command\nSetup\n    satelle a\n    satelle c\nExit status\n" {
		t.Fatalf("before: %q", before)
	}
	if after != "Every command\nSetup\n    satelle a\n    satelle b\n    satelle c\n    satelle d\nExit status\n" {
		t.Fatalf("after: %q", after)
	}
}
