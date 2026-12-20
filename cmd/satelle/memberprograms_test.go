package main

import (
	"strings"
	"testing"
)

func TestAC1ValidateAcceptsAMembersProgramsAndRejectsAProgramTwoMembersDeclare(t *testing.T) {
	repo, _, _ := constitutionFactory(t, map[string]string{
		"satelle.toml": "name = 'press'\n[members.self]\norigin = 'control'\n[members.infra]\norigin = 'infra'\nprograms = ['fly', 'flyctl']\n",
	})
	t.Chdir(repo)
	if out, err := stdout(t, func() error { return validateCommand(nil) }); err != nil || !strings.Contains(out, "valid: ") {
		t.Fatalf("validate refused a member's programs: %v\n%s", err, out)
	}

	repo, _, _ = constitutionFactory(t, map[string]string{
		"satelle.toml": "name = 'press'\n[members.self]\norigin = 'control'\nprograms = ['fly']\n[members.infra]\norigin = 'infra'\nprograms = ['fly', 'flyctl']\n",
	})
	t.Chdir(repo)
	_, err := stdout(t, func() error { return validateCommand(nil) })
	if err == nil {
		t.Fatal("validate passed a program two members declare")
	}
	for _, want := range []string{`program "fly" is declared by members infra and self`, "members.self.programs", "consequence:", "repair:"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q in %v", want, err)
		}
	}
}
