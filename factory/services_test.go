package factory

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

var memberServices = []string{"web", "server", "hub", "cli", "platform"}

func servicesProcess(services []string) kernel.Process {
	p := trainProcess(kernel.Enforce)
	m := p.Members["self"]
	m.Services = slices.Clone(services)
	p.Members["self"] = m
	return p
}

func servicesLedger(t *testing.T, services []string) *Factory {
	t.Helper()
	f, _ := trainLedgerOf(t, servicesProcess(services))
	if err := f.AddPrincipal("bob", "orch", kernel.Principal{Roles: []string{OrchestratorRole}}); err != nil {
		t.Fatal(err)
	}
	return f
}

func serviceStory(title string, tags ...string) StoryFile {
	return StoryFile{Title: title, Tags: tags, Body: "## Description\nAs an owner, I want " + title + ".\n"}
}

func namesEveryService(t *testing.T, err error, ac string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: the change was accepted", ac)
	}
	for _, s := range memberServices {
		if !strings.Contains(err.Error(), "service:"+s) {
			t.Fatalf("%s: the refusal does not name service:%s: %v", ac, s, err)
		}
	}
	if !strings.Contains(err.Error(), `"self"`) {
		t.Fatalf("%s: the refusal does not name the member: %v", ac, err)
	}
}

func TestAC2AStoryTaggedWithOneOfItsMembersServicesIsRaisedAndCarriesIt(t *testing.T) {
	f := servicesLedger(t, memberServices)
	r, err := f.NewStory("bob", serviceStory("hub work", "service:hub", PriorityHigh))
	if err != nil {
		t.Fatalf("AC2: %v", err)
	}
	it := snapshot(t, f).Items[r.ID]
	if kernel.ServiceOf(it.Tags) != "hub" {
		t.Fatalf("AC2: the story's service is %q, tags %v", kernel.ServiceOf(it.Tags), it.Tags)
	}
}

func TestAC3AStoryWithNoUnknownOrTwoServiceTagsIsRefusedAtRaiseAndReviseNamingTheServices(t *testing.T) {
	f := servicesLedger(t, memberServices)
	for _, tags := range [][]string{nil, {PriorityHigh}, {"service:web2"}, {"service:"}, {"service:web", "service:hub"}} {
		_, err := f.NewStory("bob", serviceStory("bad "+strings.Join(tags, " "), tags...))
		namesEveryService(t, err, "AC3 story new "+strings.Join(tags, " "))
	}
	if n := len(snapshot(t, f).Stories()); n != 0 {
		t.Fatalf("AC3: %d stories were raised by refused changes", n)
	}
	r, err := f.NewStory("bob", serviceStory("inbox", "service:web"))
	if err != nil {
		t.Fatal(err)
	}
	st := serviceStory("inbox revised", "service:web2")
	st.ID = r.ID
	_, err = f.ReviseStory("bob", st, "rename")
	namesEveryService(t, err, "AC3 story revise")
}

func TestAC3StoryTagThatLeavesNoUnknownOrTwoServiceTagsIsRefusedNamingTheServices(t *testing.T) {
	f := servicesLedger(t, memberServices)
	r, err := raiseConfirmed(f, "bob", serviceStory("tag me", "service:hub"))
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []struct{ add, rm []string }{
		{nil, []string{"service:hub"}},
		{[]string{"service:web"}, nil},
		{[]string{"service:web2"}, []string{"service:hub"}},
	} {
		_, err := f.TagStory("orch", r.ID, change.add, change.rm)
		namesEveryService(t, err, "AC3 story tag")
	}
	if tags := snapshot(t, f).Items[r.ID].Tags; !slices.Equal(tags, []string{"service:hub"}) {
		t.Fatalf("AC3: a refused change altered the tags: %v", tags)
	}
	it, err := f.TagStory("orch", r.ID, []string{"service:cli", PriorityHigh}, []string{"service:hub"})
	if err != nil {
		t.Fatalf("AC3: moving the story to another declared service: %v", err)
	}
	if kernel.ServiceOf(it.Tags) != "cli" {
		t.Fatalf("AC3: tags %v", it.Tags)
	}
}

func TestAC4AMemberThatDeclaresNoServicesRefusesAStoryCarryingAServiceTag(t *testing.T) {
	f := servicesLedger(t, nil)
	_, err := f.NewStory("bob", serviceStory("hub work", "service:hub"))
	if err == nil || !strings.Contains(err.Error(), "declares no services") || !strings.Contains(err.Error(), "service:hub") {
		t.Fatalf("AC4: %v", err)
	}
	r, err := raiseConfirmed(f, "bob", serviceStory("plain"))
	if err != nil {
		t.Fatalf("AC4: a story without a service tag: %v", err)
	}
	if _, err := f.TagStory("orch", r.ID, []string{"service:hub"}, nil); err == nil || !strings.Contains(err.Error(), "declares no services") {
		t.Fatalf("AC4: story tag gave a service to a member declaring none: %v", err)
	}
}

func TestAC5TheStoryTemplateForAMemberShowsOneOfItsServicesOnTheTagsLine(t *testing.T) {
	shape := bddShape
	for _, out := range []string{
		string(MemberStoryTemplate("story", &shape, strings.Repeat("ab", 20), "app", memberServices)),
		string(MemberStoryTemplate("story", nil, "", "app", memberServices)),
	} {
		var line string
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, "tags = ") {
				line = l
			}
		}
		if !strings.Contains(line, "service:<one of web, server, hub, cli, platform>") || !strings.Contains(out, "member = \"app\"") {
			t.Fatalf("AC5: tags line %q in:\n%s", line, out)
		}
	}
	if out := string(MemberStoryTemplate("story", &shape, "", "self", nil)); strings.Contains(out, "service:") {
		t.Fatalf("AC5: a member without services is shown a service tag:\n%s", out)
	}
}

func TestAC6AStoryRaisedBeforeItsMemberDeclaredServicesHasNoServiceAndKeepsItsPlace(t *testing.T) {
	f := servicesLedger(t, nil)
	r, err := raiseConfirmed(f, "bob", serviceStory("legacy"))
	if err != nil {
		t.Fatal(err)
	}
	before := *snapshot(t, f).Items[r.ID]
	rep, err := f.ApplyPolicy("bob", "", source(servicesProcess(memberServices), revB, nil))
	if err != nil {
		t.Fatalf("AC6: applying services: %v", err)
	}
	if slices.ContainsFunc(rep.Unplaced, func(u Unplaced) bool { return u.Item == r.ID }) {
		t.Fatalf("AC6: the story was left unplaced: %+v", rep.Unplaced)
	}
	after := snapshot(t, f).Items[r.ID]
	if after.Station != before.Station || after.Workflow != before.Workflow || after.Hold != nil || after.Cancelled || kernel.ServiceOf(after.Tags) != "" {
		t.Fatalf("AC6: the story moved or was held: before %s/%s, after %s/%s hold %+v", before.Workflow, before.Station, after.Workflow, after.Station, after.Hold)
	}
	if _, err := f.TagStory("orch", r.ID, []string{PriorityHigh}, nil); err != nil {
		t.Fatalf("AC6: a priority on the story is refused: %v", err)
	}
}
