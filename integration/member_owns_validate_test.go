package integration

import (
	"path/filepath"
	"strings"
	"testing"
)

const ownsFlyctl = "[[members.self.owns]]\nprogram = \"flyctl\"\nenv = [\"FLY_API_TOKEN\"]\nconfig = [\"FLY_CONFIG_DIR\"]\n"

func TestAC1ValidateAcceptsTheProgramsAMemberOwnsAndRejectsAProgramTwoMembersDeclare(t *testing.T) {
	f := newHostFixture(t)
	repo := f.hubHost()
	settings := filepath.Join(repo, ".satelle", "satelle.toml")
	writeFile(t, settings, read(t, settings)+"\n"+ownsFlyctl)
	if out := f.expect(0, repo, "validate"); !strings.Contains(out, "valid: ") {
		t.Fatalf("AC1: validate refused a member's owned program:\n%s", out)
	}
	writeFile(t, settings, read(t, settings)+"\n[members.infra]\norigin = \"\"\n[[members.infra.owns]]\nprogram = \"flyctl\"\nenv = [\"FLY_API_TOKEN\"]\n")
	code, out := f.satelle(repo, "validate")
	if code == 0 || !strings.Contains(out, `program "flyctl" is owned by members infra and self`) || !strings.Contains(out, "members.self.owns[0].program") {
		t.Fatalf("AC1: validate accepted a program two members declare: exit %d\n%s", code, out)
	}
}

const ownedBySessionReport = `printf '%s|%s|' "${FLY_API_TOKEN-unset}" "$FLY_CONFIG_DIR" > "$0"; [ -d "$FLY_CONFIG_DIR" ] && for e in "$FLY_CONFIG_DIR"/* "$FLY_CONFIG_DIR"/.[!.]*; do [ -e "$e" ] && printf 'entry ' >> "$0"; done; printf 'end' >> "$0"`

func TestAC2SatelleOpenStartsASessionOfAnotherMembersStoryWithoutTheCredentialsAndAnEmptyConfigDirectory(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, project, _, ids := worktreeRepoWith(t, c, func(project string) {
		settings := filepath.Join(project, "satelle.toml")
		writeFile(t, settings, read(t, settings)+"\n[members.infra]\norigin = \"git@example.com:infra.git\"\n[[members.infra.owns]]\nprogram = \"flyctl\"\nenv = [\"FLY_API_TOKEN\"]\nconfig = [\"FLY_CONFIG_DIR\"]\n")
	})
	mark := filepath.Join(t.TempDir(), "seen")
	code, out, errOut := c.exec(repo, "", []string{"FLY_API_TOKEN=secret", "FLY_CONFIG_DIR=" + t.TempDir()}, "open", ids[0], "--", "sh", "-c", ownedBySessionReport, mark)
	if code != 0 {
		t.Fatalf("open: exit %d\n%s%s", code, out, errOut)
	}
	want := "unset|" + filepath.Join(project, "runtime", "open", ids[0]+"-1", "withheld", "FLY_CONFIG_DIR") + "|end"
	if got := read(t, mark); got != want {
		t.Fatalf("AC2: the opened session saw %q, want %q", got, want)
	}
}
