package kernel

import (
	"slices"
	"strings"
	"testing"
)

func TestAC1AMembersDeclaredProgramsValidateAndANeedThatIsNotAProgramNameIsRefused(t *testing.T) {
	if ds := diagnoseMemberNeeds("infra", Member{Needs: []string{"flyctl", "docker-compose", "/usr/local/bin/gh", "python3.12"}}); len(ds) != 0 {
		t.Fatalf("AC1: declared programs refused: %+v", ds)
	}
	for _, bad := range []string{"", "flyctl deploy", "fly/ctl", "--version", "flyctl;rm", "flyctl\n"} {
		ds := diagnoseMemberNeeds("infra", Member{Needs: []string{bad}})
		if len(ds) != 1 || ds[0].Location != "members.infra.needs[0]" || !strings.Contains(ds[0].Message, "is not a program name") {
			t.Fatalf("AC1: need %q: %+v", bad, ds)
		}
	}
	if ds := diagnoseMemberNeeds("infra", Member{Needs: []string{"flyctl", "flyctl"}}); len(ds) != 1 || ds[0].Location != "members.infra.needs[1]" {
		t.Fatalf("AC1: a repeated need: %+v", ds)
	}
	p := Process{Repository: Repository{Members: map[string]Member{"infra": {Needs: []string{"flyctl"}}, "app": {Needs: []string{"docker", "flyctl"}}, "self": {}}}}
	if got := p.MemberNeeds(); !slices.Equal(got, []string{"docker", "flyctl"}) {
		t.Fatalf("AC1: the programs members need are %v", got)
	}
	p.Members["infra"] = Member{Needs: []string{"fly ctl"}}
	if !slices.ContainsFunc(p.declarations(), func(d Diagnostic) bool { return d.Location == "members.infra.needs[0]" }) {
		t.Fatal("AC1: validation does not read members.<m>.needs")
	}
}
