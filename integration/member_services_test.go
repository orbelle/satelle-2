package integration

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/frame"
)

const selfServices = `services = ["web", "server", "hub", "cli", "platform"]` + "\n"

func declareSelfServices(s string) string {
	return strings.Replace(s, selfDefault, selfDefault+selfServices, 1)
}

func serviceStoryFile(title string, tags ...string) string {
	quoted := make([]string, len(tags))
	for i, tag := range tags {
		quoted[i] = `"` + tag + `"`
	}
	return "+++\ntitle = \"" + title + "\"\nmember = \"self\"\ncategory = \"feature\"\ntags = [" + strings.Join(quoted, ", ") + "]\n+++\n" +
		"## Description\nAs an owner, I want " + title + ", so that it is shown.\n\n## Acceptance criteria\n1. Given a, when b, then c.\n"
}

var raisedID = regexp.MustCompile(`sto_[0-9a-f]{8}`)

func TestAC1ValidateAcceptsAMembersServicesAndRejectsOneThatIsNotAPlainLabelOrIsListedTwice(t *testing.T) {
	f := newHostFixture(t)
	f.selfRoute = declareSelfServices
	repo := f.hubHost()
	if out := f.expect(0, repo, "validate"); !strings.Contains(out, "valid: ") {
		t.Fatalf("AC1: validate refused the services:\n%s", out)
	}
	settings := filepath.Join(repo, ".satelle", "satelle.toml")
	for bad, want := range map[string]string{
		`services = ["web", "server", "web"]`: `service "web" is listed twice`,
		`services = ["web", "hub web"]`:       `service "hub web" is not a plain label`,
		`services = ["service:hub"]`:          `service "service:hub" is not a plain label`,
	} {
		writeFile(t, settings, strings.Replace(f.settings(), selfServices, bad+"\n", 1))
		code, out := f.satelle(repo, "validate")
		if code == 0 || !strings.Contains(out, want) || !strings.Contains(out, "members.self.services[") {
			t.Fatalf("AC1: validate accepted %s: exit %d\n%s", bad, code, out)
		}
	}
}

func TestAC2AC3AC5AStoryCarriesExactlyOneOfItsMembersServicesAndIsShownWithIt(t *testing.T) {
	f := newHostFixture(t)
	f.selfRoute = declareSelfServices
	repo := f.hubHost()

	template := f.expect(0, repo, "story", "template", "--member", "self")
	if !regexp.MustCompile(`(?m)^tags = .*service:<one of web, server, hub, cli, platform>`).MatchString(template) {
		t.Fatalf("AC5: the template's tags line:\n%s", template)
	}

	for name, tags := range map[string][]string{"none": nil, "unknown": {"service:web2"}, "two": {"service:web", "service:hub"}} {
		file := filepath.Join(repo, "bad-"+name+".md")
		writeFile(t, file, serviceStoryFile("bad "+name, tags...))
		code, out := f.satelle(repo, "story", "new", file)
		if code == 0 || !strings.Contains(out, "service:web, service:server, service:hub, service:cli, service:platform") {
			t.Fatalf("AC3: story new with %s service tags: exit %d\n%s", name, code, out)
		}
	}

	file := filepath.Join(repo, "hub.md")
	writeFile(t, file, serviceStoryFile("hub work", "service:hub"))
	id := raisedID.FindString(f.expect(0, repo, "story", "new", file))
	if id == "" {
		t.Fatal("AC2: story new printed no id")
	}
	if out := f.expect(0, repo, "show", id); !regexp.MustCompile(`(?m)^service:\s+hub$`).MatchString(out) {
		t.Fatalf("AC2: satelle show does not name the service:\n%s", out)
	}
	var item frame.Item
	if err := json.Unmarshal([]byte(f.expect(0, repo, "show", id, "--json")), &item); err != nil || item.Service != "hub" {
		t.Fatalf("AC2: show --json service %q: %v", item.Service, err)
	}
	var fr frame.Frame
	if err := json.Unmarshal([]byte(f.expect(0, repo, "status", "--json")), &fr); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, st := range fr.Stories {
		if st.ID == id {
			found = st.Service == "hub"
		}
	}
	if !found {
		t.Fatalf("AC2: status --json does not name %s's service: %+v", id, fr.Stories)
	}

	code, out := f.satelle(repo, "story", "tag", id, "--add", "service:web2", "--rm", "service:hub")
	if code == 0 || !strings.Contains(out, "service:web, service:server, service:hub, service:cli, service:platform") {
		t.Fatalf("AC3: story tag to an unknown service: exit %d\n%s", code, out)
	}
}
