package kernel

import (
	"slices"
	"strings"
	"testing"
)

func TestAC1AMembersServicesValidateAndANameThatIsNotAPlainLabelOrIsListedTwiceIsRejected(t *testing.T) {
	if ds := diagnoseMemberServices("app", Member{Services: []string{"web", "server", "hub", "cli", "platform"}}); len(ds) != 0 {
		t.Fatalf("AC1: declared services refused: %+v", ds)
	}
	for _, bad := range []string{"", "hub web", "service:hub", "web/ui", "-web", "hub\n"} {
		ds := diagnoseMemberServices("app", Member{Services: []string{bad}})
		if len(ds) != 1 || ds[0].Location != "members.app.services[0]" || !strings.Contains(ds[0].Message, "is not a plain label") {
			t.Fatalf("AC1: service %q: %+v", bad, ds)
		}
	}
	if ds := diagnoseMemberServices("app", Member{Services: []string{"web", "hub", "web"}}); len(ds) != 1 || ds[0].Location != "members.app.services[2]" || !strings.Contains(ds[0].Message, "listed twice") {
		t.Fatalf("AC1: a repeated service: %+v", ds)
	}
	p := Process{Repository: Repository{Members: map[string]Member{"app": {Services: []string{"web", "web"}}}}}
	if !slices.ContainsFunc(p.declarations(), func(d Diagnostic) bool { return d.Location == "members.app.services[1]" }) {
		t.Fatal("AC1: validation does not read members.<m>.services")
	}
}

func TestAC3AC4AC6ServiceTagsAreExactlyOneOfTheMembersServicesOrNoneWhenItDeclaresNone(t *testing.T) {
	services := []string{"web", "server", "hub", "cli", "platform"}
	if err := CheckServiceTags("app", services, []string{"priority:high", "service:hub"}); err != nil {
		t.Fatalf("AC2: %v", err)
	}
	for _, tags := range [][]string{nil, {"priority:high"}, {"service:web2"}, {"service:web", "service:hub"}} {
		err := CheckServiceTags("app", services, tags)
		if err == nil || !strings.Contains(err.Error(), "service:web, service:server, service:hub, service:cli, service:platform") {
			t.Fatalf("AC3: tags %v: %v", tags, err)
		}
	}
	if err := CheckServiceTags("app", nil, []string{"service:hub"}); err == nil || !strings.Contains(err.Error(), "declares no services") {
		t.Fatalf("AC4: %v", err)
	}
	if err := CheckServiceTags("app", nil, []string{"priority:high"}); err != nil {
		t.Fatalf("AC4: a member without services refused a story without a service tag: %v", err)
	}
	if got := ServiceOf([]string{"priority:high"}); got != "" {
		t.Fatalf("AC6: a story with no service tag has service %q", got)
	}
	if got := ServiceOf([]string{"service:hub", "epic:x"}); got != "hub" {
		t.Fatalf("AC2: service %q", got)
	}
}
