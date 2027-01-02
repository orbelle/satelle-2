package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func headed(text string, names []string) (entries [][]string) {
	for _, line := range strings.Split(text, "\n") {
		m := heading.FindStringSubmatch(line)
		if m == nil || strings.HasPrefix(line, "   ") {
			continue
		}
		var forms []string
		for _, form := range strings.Split(m[1], ", ") {
			forms = append(forms, commandOf(strings.Fields(form), names))
		}
		entries = append(entries, forms)
	}
	return entries
}

func TestEachCommandPrintsItsOwnHelpAlsoOutsideOfAFactory(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	env := slices.DeleteFunc(os.Environ(), func(e string) bool {
		return regexp.MustCompile(`^(SATELLE|XDG_|HOME=)`).MatchString(e)
	})
	run := func(args ...string) (string, string, int) {
		var out, fault bytes.Buffer
		cmd := exec.Command(program, args...)
		cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = home, append(env, "HOME="+home), &out, &fault
		cmd.Run()
		return out.String(), fault.String(), cmd.ProcessState.ExitCode()
	}
	helpOf := func(words string) string {
		out, fault, code := run(append(strings.Fields(words), "--help")...)
		if code != 0 || out == "" || fault != "" {
			t.Errorf("satelle %s --help ends with %d and says %q %q", words, code, out, fault)
		}
		return out
	}
	names := commandNames()
	var printed []string
	for _, name := range names {
		out := helpOf(name)
		printed = append(printed, strings.Split(out, "\n")...)
		entries := headed(out, names)
		if len(entries) == 0 || slices.ContainsFunc(entries, func(forms []string) bool { return !slices.Contains(forms, name) }) {
			t.Errorf("satelle %s --help prints the help of %q", name, entries)
		}
	}
	whole, _, _ := run("help")
	if first := strings.Index(whole, "satelle help factory"); first < 0 || first > strings.Index(whole, "\n  ") {
		t.Errorf("the help does not name the page to read first before the commands:\n%s", whole)
	}
	if out, fault, code := run("help", "factory"); code != 0 || fault != "" || out != page(t, "docs/FACTORY.md") {
		t.Errorf("satelle help factory ends with %d and prints %q %q, which is not docs/FACTORY.md", code, out, fault)
	}
	for _, line := range strings.Split(whole, "\n") {
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "  satelle without a command") && !slices.Contains(printed, line) {
			t.Errorf("no command prints this line of its help: %q", line)
		}
	}
	between := func(first, next string) string {
		from, to := strings.Index(whole, "\n  "+first), strings.Index(whole, "\n  "+next)
		if from < 0 || to < from {
			t.Fatalf("the help does not list %q before %q", first, next)
		}
		return whole[from+1 : to+1]
	}
	last := whole[strings.LastIndex(strings.TrimSpace(whole), "\n")+1:]
	for name, want := range map[string]string{
		"lead":     between("lead MACHINE", "serve "),
		"story ls": between("story ls", "story show") + "\nstory ls takes --json.\n",
		"hold":     between("hold ID", "unhold ID") + "\n" + last,
	} {
		if out := helpOf(name); out != want {
			t.Errorf("satelle %s --help prints\n%s\nand not\n%s", name, out, want)
		}
	}
	for _, word := range append([]string{"claude"}, groups...) {
		var got []string
		for _, forms := range headed(helpOf(word), names) {
			got = append(got, forms...)
		}
		slices.Sort(got)
		want := slices.DeleteFunc(slices.Clone(names), func(name string) bool { return !strings.HasPrefix(name, word+" ") })
		if got = slices.Compact(got); !slices.Equal(got, want) {
			t.Errorf("satelle %s --help prints the help of %q and not of %q", word, got, want)
		}
	}
	if out, fault, code := run("paint", "--help"); code != 2 || out != "" || fault != whole {
		t.Errorf("the help of a command that is not there ends with %d and says %q %q", code, out, fault)
	}
	if !strings.Contains(whole, "\nsatelle COMMAND --help prints the help of each command") {
		t.Error("the help does not say that each command takes --help")
	}
	if left, err := os.ReadDir(home); err != nil || len(left) != 0 {
		t.Errorf("asking for help wrote %v, %v", left, err)
	}
}

func TestHelpAnywhereAfterACommandCarriesNothingOut(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("One", "a text")
	var asked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		rw.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	before := w.ok("log")
	for _, args := range [][]string{
		{"hold", "--help", id, "no", "money"},
		{"hold", id, "no", "money", "--help"},
		{"hold", id, "--until", "--help", "no money"},
		{"lead", "--help"},
		{"request", "--help"},
		{"login", "--help", server.URL},
		{"login", server.URL, "--help"},
		{"key", "ls", server.URL, "--help"},
	} {
		if out := w.ok(args...); !strings.HasPrefix(out, args[0]+" ") {
			t.Errorf("%q does not print the help: %s", args, out)
		}
	}
	if after := w.ok("log"); after != before {
		t.Errorf("asking for help was recorded:\n%s\nand before\n%s", after, before)
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("asking for help asked the server %d times", n)
	}
	if out := w.ok("hold", id, "it lacks --help"); !strings.HasSuffix(out, "on hold until it is taken off: it lacks --help") {
		t.Errorf("a reason that contains --help is not taken: %s", out)
	}
}

func TestHelpStartPrintsThePageOfTheDocumentsWithoutAFactoryAndWithoutANetwork(t *testing.T) {
	t.Parallel()
	page, err := os.ReadFile("../../docs/START.md")
	if err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	network := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		rw.WriteHeader(http.StatusBadGateway)
	}))
	defer network.Close()
	home := t.TempDir()
	prints := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(program, args...)
		cmd.Dir, cmd.Env = home, []string{"HOME=" + home, "PATH=/usr/bin:/bin", "HTTP_PROXY=" + network.URL, "HTTPS_PROXY=" + network.URL}
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("satelle %v: %v", args, err)
		}
		return string(out)
	}
	if said := prints("help", "start"); said != string(page) {
		t.Errorf("satelle help start prints another text than docs/START.md:\n%s", said)
	}
	if left, err := os.ReadDir(home); err != nil || len(left) != 0 || asked.Load() != 0 {
		t.Errorf("satelle help start asked the network %d times and wrote %v, %v", asked.Load(), left, err)
	}
	if named, list := strings.Index(prints("help"), "satelle help start"), strings.Index(usage, "\n  init "); named < 0 || named > list {
		t.Errorf("satelle help names the page at %d, and its list of commands begins at %d", named, list)
	}
	files := regexp.MustCompile(`(?ms)(<<'?EOF'?[^\n]*\n).*?^EOF$`)
	if words := len(strings.Fields(files.ReplaceAllString(string(page), "$1"))); words > 2000 {
		t.Errorf("without the text of files the page has %d words, and at most 2000 are allowed", words)
	}
}
