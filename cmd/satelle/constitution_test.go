package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// constitutionFactory commits files under .satelle/ of a new control
// repository, applies that commit in its ledger and returns the repository,
// its ledger directory and the applied revision.
func constitutionFactory(t *testing.T, files map[string]string) (repo, runtime, rev string) {
	t.Helper()
	repo = testutil.TempDir(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := gitCmd(repo, args...)
		cmd.Env = append(cmd.Env, "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.com", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	for name, text := range files {
		path := filepath.Join(repo, ".satelle", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".")
	git("commit", "-q", "-m", "policy")
	rev = git("rev-parse", "HEAD")
	runtime = filepath.Join(repo, ".satelle", "runtime")
	f, err := factory.InitOwned(runtime, "press", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p, err := policy.Load(repo, rev)
		if err != nil {
			return kernel.Process{}, "", err
		}
		return p.Process, rev, nil
	}); err != nil {
		t.Fatal(err)
	}
	return repo, runtime, rev
}

// AC1, AC2: satelle constitution --member satelle-2 prints the factory's
// text then the member's, each under a heading naming its file, read at the
// applied revision; without --member, the factory's only; an unapplied
// working-tree edit to either file is not printed.
func TestConstitutionCommandPrintsTheAppliedText(t *testing.T) {
	repo, runtime, rev := constitutionFactory(t, map[string]string{
		"satelle.toml":                      "name = 'press'\n[members.self]\norigin = 'control'\n[members.satelle-2]\norigin = 'member'\n",
		"constitution.md":                   "+++\ntitle = \"Press\"\nsummary = \"The factory.\"\n+++\nApplied factory rules.\n",
		"members/satelle-2/constitution.md": "# satelle-2\n\nApplied member rules.\n",
	})
	for name, text := range map[string]string{"constitution.md": "Edited factory rules.\n", "members/satelle-2/constitution.md": "# Edited\n"} {
		if err := os.WriteFile(filepath.Join(repo, ".satelle", filepath.FromSlash(name)), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g := globals{dir: runtime}
	out, err := stdout(t, func() error { return constitutionCommand([]string{"--member", "satelle-2"}, g) })
	if err != nil {
		t.Fatal(err)
	}
	want := "# Constitution at applied policy " + rev[:12] + "\n\n" +
		"## .satelle/constitution.md\n\nTitle: Press\nSummary: The factory.\n\nApplied factory rules.\n\n" +
		"## .satelle/members/satelle-2/constitution.md\n\nTitle: satelle-2\n\n# satelle-2\n\nApplied member rules.\n" +
		"\nComposed: 189 bytes, 0 constitution-overlap advisories for member satelle-2.\n"
	if out != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
	out, err = stdout(t, func() error { return constitutionCommand(nil, g) })
	if err != nil || strings.Contains(out, "members/satelle-2") || !strings.Contains(out, "## .satelle/constitution.md") || strings.Contains(out, "Edited") {
		t.Fatalf("factory only: %q, %v", out, err)
	}
	if _, err := stdout(t, func() error { return constitutionCommand([]string{"--member", "ghost"}, g) }); err == nil || !strings.Contains(err.Error(), `member "ghost" is not declared`) {
		t.Fatalf("undeclared member: %v", err)
	}
	if _, err := stdout(t, func() error { return constitutionCommand([]string{"extra"}, g) }); err == nil || err.Error() != constitutionUsage {
		t.Fatalf("usage: %v", err)
	}
}

// AC6: in a single-repository factory only .satelle/constitution.md
// applies, and --member self prints the same as no --member.
func TestConstitutionCommandSingleRepository(t *testing.T) {
	_, runtime, _ := constitutionFactory(t, map[string]string{
		"satelle.toml":    "name = 'solo'\n[members.self]\norigin = 'here'\n",
		"constitution.md": "# Solo\n\nOne repository.\n",
	})
	g := globals{dir: runtime}
	plain, err := stdout(t, func() error { return constitutionCommand(nil, g) })
	if err != nil {
		t.Fatal(err)
	}
	self, err := stdout(t, func() error { return constitutionCommand([]string{"--member", "self"}, g) })
	if err != nil || self != plain || !strings.Contains(plain, "One repository.") || strings.Count(plain, "## .satelle/") != 1 {
		t.Fatalf("self %q, plain %q, %v", self, plain, err)
	}
}

// AC2, AC8: in a member checkout, whose factory pointer names the control
// repository, satelle constitution --member satelle-2 finds the control
// checkout and prints the applied text, as the context-limit index and
// doctor tell the session to run it there.
func TestAC8ConstitutionCommandRunsInAMemberCheckout(t *testing.T) {
	repo, _, rev := constitutionFactory(t, map[string]string{
		"satelle.toml":                      "name = 'press'\n[members.self]\norigin = 'control'\n[members.satelle-2]\norigin = 'member'\n",
		"constitution.md":                   "# Press\n\nApplied factory rules.\n",
		"members/satelle-2/constitution.md": "# satelle-2\n\nApplied member rules.\n",
	})
	checkout := testutil.TempDir(t)
	if out, err := gitCmd(checkout, "init", "-q", "-b", "main").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	t.Chdir(checkout)
	if _, err := stdout(t, func() error { return constitutionCommand([]string{"--member", "satelle-2"}, globals{}) }); err == nil {
		t.Fatal("a checkout no factory points at found a control repository")
	}
	if _, err := writeMemberEntry(filepath.Join(repo, ".satelle"), "satelle-2", checkout, checkout+"-wt"); err != nil {
		t.Fatal(err)
	}
	out, err := stdout(t, func() error { return constitutionCommand([]string{"--member", "satelle-2"}, globals{}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "# Constitution at applied policy "+rev[:12]) {
		t.Fatalf("output:\n%s", out)
	}
	at := -1
	for _, part := range []string{"## .satelle/constitution.md", "Applied factory rules.", "## .satelle/members/satelle-2/constitution.md", "Applied member rules."} {
		i := strings.Index(out, part)
		if i <= at {
			t.Fatalf("%q is missing or out of order in:\n%s", part, out)
		}
		at = i
	}
}

// AC8: satelle help constitution states what it is, where it lives, how it
// reaches sessions and how it changes, and help commands lists the command.
func TestHelpDocumentsConstitution(t *testing.T) {
	topic, ok := help.Lookup("constitution")
	if !ok {
		t.Fatal("no constitution topic")
	}
	for _, section := range []string{"WHAT IT IS", "WHERE IT LIVES", "HOW IT REACHES SESSIONS", "HOW IT CHANGES", "DIAGNOSTICS",
		".satelle/constitution.md", ".satelle/members/<member>/constitution.md", "git show", "no-constitution", "long-constitution"} {
		if !strings.Contains(topic.Body, section) {
			t.Errorf("help constitution lacks %q", section)
		}
	}
	commands, _ := help.Lookup("commands")
	if !strings.Contains(commands.Body, "satelle constitution [--member M]") {
		t.Fatal("help commands does not list satelle constitution")
	}
}

// AC3: satelle validate errors on a constitution for an undeclared member,
// naming the file, the consequence and the repair.
func TestValidateRefusesAnUndeclaredMembersConstitution(t *testing.T) {
	repo, _, _ := constitutionFactory(t, map[string]string{
		"satelle.toml":                  "name = 'press'\n[members.self]\norigin = 'control'\n",
		"members/other/constitution.md": "# Other\n",
	})
	t.Chdir(repo)
	_, err := stdout(t, func() error { return validateCommand(nil) })
	if err == nil {
		t.Fatal("validate passed")
	}
	for _, want := range []string{".satelle/members/other/constitution.md", `member "other" is not declared`, "consequence:", "repair:"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q in %v", want, err)
		}
	}
}

const overlapRule = "Every change lands through a reviewed pull request, never a direct push."

// overlapFactory is a factory whose member satelle-2 repeats a line of the
// factory's constitution and shares another with member other.
func overlapFactory(t *testing.T) (repo, runtime string) {
	t.Helper()
	const shared = "Run go test -race before every push, and never skip a failing test."
	repo, runtime, _ = constitutionFactory(t, map[string]string{
		"satelle.toml":                      "name = 'press'\n[members.self]\norigin = 'control'\n[members.satelle-2]\norigin = 'member'\n[members.other]\norigin = 'other'\n",
		"constitution.md":                   "# Press\n\n- " + overlapRule + "\n",
		"members/satelle-2/constitution.md": "# satelle-2\n\n- " + overlapRule + "\n- " + shared + "\n",
		"members/other/constitution.md":     "# other\n\n" + shared + "\n",
	})
	return repo, runtime
}

// AC1, AC2: satelle validate reports constitution-overlap for a member line
// repeating the factory's (both files, both lines, the text) and for a line
// two members share (it belongs in the factory's), and passes as for any
// advisory.
func TestValidateAdvisesConstitutionOverlap(t *testing.T) {
	repo, _ := overlapFactory(t)
	t.Chdir(repo)
	out, err := stdout(t, func() error { return validateCommand(nil) })
	if err != nil {
		t.Fatalf("validate: %v\n%s", err, out)
	}
	for _, want := range []string{
		"warning: .satelle/members/satelle-2/constitution.md:line 3: constitution-overlap: repeats .satelle/constitution.md line 3: \"" + overlapRule + "\"",
		"warning: .satelle/members/satelle-2/constitution.md:line 4: constitution-overlap: repeats .satelle/members/other/constitution.md line 3:",
		"warning: .satelle/members/other/constitution.md:line 3: constitution-overlap: repeats .satelle/members/satelle-2/constitution.md line 4:",
		"the line belongs in the factory's constitution",
		"satelle advisory accept 'constitution-overlap@.satelle/members/satelle-2/constitution.md:line 3'",
		"valid: ",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
}

// AC3: constitutions with no repeated line, and a factory with one
// constitution only, draw no constitution-overlap.
func TestValidateWithoutConstitutionOverlap(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"distinct": {
			"satelle.toml":                      "name = 'press'\n[members.self]\norigin = 'control'\n[members.satelle-2]\norigin = 'member'\n",
			"constitution.md":                   "# Press\n\n- " + overlapRule + "\n",
			"members/satelle-2/constitution.md": "# satelle-2\n\n- satelle-2 is the binary that drives every factory session.\n",
		},
		"single": {
			"satelle.toml":    "name = 'solo'\n[members.self]\norigin = 'here'\n",
			"constitution.md": "# Solo\n\n- " + overlapRule + "\n- " + overlapRule + "\n",
		},
	} {
		repo, _, _ := constitutionFactory(t, files)
		t.Chdir(repo)
		out, err := stdout(t, func() error { return validateCommand(nil) })
		if err != nil || strings.Contains(out, "constitution-overlap") {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
	}
}

// AC5: satelle constitution --member M ends with the composed size in bytes
// and the count of overlap advisories for that member.
func TestConstitutionCommandStatesSizeAndOverlaps(t *testing.T) {
	_, runtime := overlapFactory(t)
	g := globals{dir: runtime}
	for member, count := range map[string]int{"satelle-2": 2, "other": 1} {
		out, err := stdout(t, func() error { return constitutionCommand([]string{"--member", member}, g) })
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
		body := strings.SplitN(out, "\n\n", 2)[1]
		composed := strings.TrimSuffix(body, "\n"+lines[len(lines)-1]+"\n")
		want := fmt.Sprintf("Composed: %d bytes, %d constitution-overlap advisories for member %s.", len(composed), count, member)
		if last := lines[len(lines)-1]; last != want {
			t.Fatalf("%s: last line %q, want %q", member, last, want)
		}
	}
	out, err := stdout(t, func() error { return constitutionCommand(nil, g) })
	if err != nil || !strings.HasSuffix(out, "0 constitution-overlap advisories (the factory's constitution only).\n") {
		t.Fatalf("factory only: %q, %v", out, err)
	}
}
