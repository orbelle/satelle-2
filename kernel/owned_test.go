package kernel

import (
	"slices"
	"strings"
	"testing"
)

func ownedProcess() Process {
	return Process{Repository: Repository{Members: map[string]Member{
		"satelle-2-infra": {Owns: []Owned{
			{Program: "flyctl", Env: []string{"FLY_API_TOKEN", "FLY_ACCESS_TOKEN"}, Config: []string{"FLY_CONFIG_DIR"}},
			{Program: "fly", Env: []string{"FLY_API_TOKEN"}, Config: []string{"FLY_CONFIG_DIR"}},
		}},
		"satelle-2": {},
	}}}
}

func TestAC1AMemberDeclaresTheProgramsOnlyItsSessionsRunWithTheirCredentials(t *testing.T) {
	p := ownedProcess()
	if ds := p.declarations(); slices.ContainsFunc(ds, func(d Diagnostic) bool { return strings.Contains(d.Location, ".owns") }) {
		t.Fatalf("AC1: a valid declaration was refused: %+v", ds)
	}
	if got := p.OwnedPrograms(); got["flyctl"] != "satelle-2-infra" || got["fly"] != "satelle-2-infra" || len(got) != 2 {
		t.Fatalf("AC1: owned programs %v", got)
	}
	for _, bad := range []Owned{{Program: "/usr/bin/flyctl"}, {Program: "fly ctl"}, {Program: ""}, {Program: "flyctl", Env: []string{"FLY-TOKEN"}}, {Program: "flyctl", Config: []string{"~/.fly"}}} {
		ds := diagnoseMemberOwns("infra", Member{Owns: []Owned{bad}})
		if len(ds) != 1 || !strings.HasPrefix(ds[0].Location, "members.infra.owns[0]") {
			t.Fatalf("AC1: %+v accepted or misplaced: %+v", bad, ds)
		}
	}
	if ds := diagnoseMemberOwns("infra", Member{Owns: []Owned{{Program: "fly"}, {Program: "fly"}}}); len(ds) != 1 || ds[0].Location != "members.infra.owns[1].program" {
		t.Fatalf("AC1: a program declared twice by one member: %+v", ds)
	}
}

func TestAC1AProgramTwoMembersBothDeclareIsRejected(t *testing.T) {
	p := ownedProcess()
	p.Members["satelle-2"] = Member{Owns: []Owned{{Program: "flyctl"}}}
	ds := p.declarations()
	i := slices.IndexFunc(ds, func(d Diagnostic) bool { return strings.Contains(d.Message, `program "flyctl" is owned by members`) })
	if i < 0 || ds[i].Location != "members.satelle-2-infra.owns[0].program" || !strings.Contains(ds[i].Message, "satelle-2 and satelle-2-infra") {
		t.Fatalf("AC1: a program two members declare was accepted: %+v", ds)
	}
}

func TestAC2AnotherMembersSessionWithholdsTheDeclaredCredentialsAndTheOwnersKeepsThem(t *testing.T) {
	p := ownedProcess()
	w := p.Withheld("satelle-2")
	if !slices.Equal(w.Env, []string{"FLY_ACCESS_TOKEN", "FLY_API_TOKEN"}) || !slices.Equal(w.Config, []string{"FLY_CONFIG_DIR"}) {
		t.Fatalf("AC2: withheld %+v", w)
	}
	if w := p.Withheld("satelle-2-infra"); !w.Empty() {
		t.Fatalf("AC4: the owning member's session loses %+v", w)
	}
	if w := p.Withheld(""); !slices.Equal(w.Env, []string{"FLY_ACCESS_TOKEN", "FLY_API_TOKEN"}) {
		t.Fatalf("AC5: a session of no member keeps credentials: %+v", w)
	}
}

func TestAC3TheGuardFindsTheProgramAsACommandWordDirectlyOrAfterAWrapperOrPath(t *testing.T) {
	p := ownedProcess()
	for _, cmd := range []string{
		"flyctl deploy", "fly status", "sudo flyctl deploy", "sudo -u root -E fly apps list", "env FLY_APP=x flyctl logs",
		"env -u HOME -i fly deploy", "exec flyctl ssh console", "command flyctl status", "/usr/local/bin/flyctl deploy",
		"~/.fly/bin/flyctl status", "cd x && FLY_APP=y fly deploy", "echo hi; sudo env exec command fly status",
		"x=$(flyctl apps list)", "go test ./... | flyctl logs", "if true; then fly status; fi", "\"flyctl\" deploy", "'fly' status",
		"sudo -- flyctl deploy", `x="$(flyctl apps list)"`, `echo "$(flyctl status)"`, "echo \"`flyctl status`\"",
		`echo "a $(echo "$(sudo fly status)") b"`, `echo "$(printf '%s)' x; fly logs)"`,
	} {
		c, ok := p.OwnedCommand(cmd, "satelle-2")
		if !ok || c.Owner != "satelle-2-infra" || (c.Program != "fly" && c.Program != "flyctl") {
			t.Errorf("AC3: %q not seen: %+v %v", cmd, c, ok)
		}
	}
	for _, cmd := range []string{
		"git commit -m 'flyctl deploy; fly status'", "echo flyctl", "grep -rn fly .", "command -v flyctl", "flyctl --version",
		"cat docs/fly.md", "ls ~/.fly", "go test ./... # flyctl deploy", `echo "flyctl $(date)"`, `git commit -m "fly \$(flyctl)"`,
	} {
		if c, ok := p.OwnedCommand(cmd, "satelle-2"); ok {
			t.Errorf("AC3: %q refused as %+v", cmd, c)
		}
	}
	c, _ := p.OwnedCommand("fly deploy", "satelle-2")
	if r := c.Reason("satelle-2"); !strings.Contains(r, "fly is a program only member satelle-2-infra") || !strings.Contains(r, "member satelle-2 holds") {
		t.Fatalf("AC3: the reason names neither the program nor its owner: %s", c.Reason("satelle-2"))
	}
}

func TestAC4TheOwningMembersSessionRunsTheProgram(t *testing.T) {
	if c, ok := ownedProcess().OwnedCommand("sudo flyctl deploy", "satelle-2-infra"); ok {
		t.Fatalf("AC4: the owning member's session was refused: %+v", c)
	}
}

func TestAC5ASessionOfNoMemberIsRefusedTheProgram(t *testing.T) {
	c, ok := ownedProcess().OwnedCommand("flyctl status", "")
	if !ok || c.Owner != "satelle-2-infra" || !strings.Contains(c.Reason(""), "bound to no member") {
		t.Fatalf("AC5: %+v %v", c, ok)
	}
}

func TestAC2AMemberKeepsACredentialVariableItDeclaresThoughAnotherMemberDeclaresItToo(t *testing.T) {
	p := ownedProcess()
	p.Members["satelle-2"] = Member{Owns: []Owned{{Program: "gh", Env: []string{"FLY_API_TOKEN", "GH_TOKEN"}, Config: []string{"GH_CONFIG_DIR"}}}}
	if w := p.Withheld("satelle-2"); !slices.Equal(w.Env, []string{"FLY_ACCESS_TOKEN"}) || !slices.Equal(w.Config, []string{"FLY_CONFIG_DIR"}) {
		t.Fatalf("AC2: satelle-2 is withheld its own credential: %+v", w)
	}
	if w := p.Withheld("satelle-2-infra"); !slices.Equal(w.Env, []string{"GH_TOKEN"}) || !slices.Equal(w.Config, []string{"GH_CONFIG_DIR"}) {
		t.Fatalf("AC4: satelle-2-infra is withheld its own credential: %+v", w)
	}
	if w := p.Withheld(""); !slices.Equal(w.Env, []string{"FLY_ACCESS_TOKEN", "FLY_API_TOKEN", "GH_TOKEN"}) {
		t.Fatalf("AC5: %+v", w)
	}
}

func TestAC3TheRefusalNamesOnlyTheOwnerAndTheProgram(t *testing.T) {
	c := OwnedCall{Program: "flyctl", Owner: "satelle-2-infra"}
	if c.Instead() != "raise a story for member satelle-2-infra, whose sessions run flyctl" {
		t.Fatalf("AC3: %s", c.Instead())
	}
}
