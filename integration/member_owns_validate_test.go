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
