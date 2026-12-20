package integration

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAC1ValidateAcceptsTheProgramsAMemberNeedsAndRejectsANeedThatIsNotAProgramName(t *testing.T) {
	f := newHostFixture(t)
	f.selfRoute = func(s string) string {
		return strings.Replace(s, "default_workflow = \"delivery\"\n", "default_workflow = \"delivery\"\nneeds = [\"flyctl\", \"/usr/bin/env\"]\n", 1)
	}
	repo := f.hubHost()
	if out := f.expect(0, repo, "validate"); !strings.Contains(out, "valid: ") {
		t.Fatalf("AC1: validate refused a member's declared programs:\n%s", out)
	}
	settings := filepath.Join(repo, ".satelle", "satelle.toml")
	writeFile(t, settings, strings.Replace(read(t, settings), `needs = ["flyctl", "/usr/bin/env"]`, `needs = ["flyctl deploy"]`, 1))
	code, out := f.satelle(repo, "validate")
	if code == 0 || !strings.Contains(out, `need "flyctl deploy" is not a program name`) || !strings.Contains(out, "members.self.needs[0]") {
		t.Fatalf("AC1: validate accepted a need that is not a program name: exit %d\n%s", code, out)
	}
}
