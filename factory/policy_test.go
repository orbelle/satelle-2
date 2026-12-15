package factory

import (
	"errors"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

const revA = "1111111111111111111111111111111111111111"
const revB = "2222222222222222222222222222222222222222"
const revC = "3333333333333333333333333333333333333333"

func storyFlow(name, prefix string) kernel.Flow {
	return kernel.Flow{Name: name, Kind: "story", Prefix: prefix, Version: 1, Start: "backlog",
		Stations: map[string]kernel.Station{"backlog": {Next: "done"}, "done": {Terminal: true}}}
}

func process(flows ...kernel.Flow) kernel.Process {
	p := kernel.Process{Workflows: map[string]kernel.Flow{}}
	p.Members = map[string]kernel.Member{"self": {}, "satelle-2": {}}
	for _, f := range flows {
		p.Workflows[f.Name] = f
	}
	return p
}

func source(p kernel.Process, rev string, seen *kernel.Authority) PolicySource {
	return func(auth kernel.Authority) (kernel.Process, string, error) {
		if seen != nil {
			*seen = auth
		}
		return p, rev, nil
	}
}

func TestApplyPlacesUnplacedStories(t *testing.T) {
	f := ownedLedger(t)
	raise := func(st StoryFile) string {
		t.Helper()
		r, err := f.NewStory("bob", st)
		if err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	plain := raise(StoryFile{Title: "plain", Origin: OriginBootstrap})
	named := raise(StoryFile{Title: "named", Workflow: "ghost"})
	landed := raise(StoryFile{Title: "landed", Origin: OriginBootstrap, State: StateDone, Revision: "abc1234"})
	stranger := raise(StoryFile{Title: "elsewhere", Member: "other"})

	if _, err := f.ApplyPolicy("nobody", source(process(storyFlow("delivery", "sto")), revA, nil)); err == nil {
		t.Fatal("an undeclared principal applied policy")
	}
	var seen kernel.Authority
	rep, err := f.ApplyPolicy("bob", source(process(storyFlow("delivery", "sto")), revA, &seen))
	if err != nil {
		t.Fatal(err)
	}
	if seen == nil || len(seen) != 1 {
		t.Fatalf("policy validated against %v, not the hub's authority", seen)
	}
	if len(rep.Placed) != 1 || rep.Placed[0] != (Placement{plain, "delivery", "backlog"}) || len(rep.Unplaced) != 2 {
		t.Fatalf("report: %+v", rep)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if s.Policy == nil || s.Policy.Revision != revA || s.Policy.Kinds["story"] != "sto" {
		t.Fatalf("applied policy: %+v", s.Policy)
	}
	if it := s.Items[plain]; it.Station != "backlog" || it.Workflow != "delivery" {
		t.Fatalf("not placed: %+v", it)
	}
	if it := s.Items[named]; it.Station != "" {
		t.Fatalf("story naming an undeclared workflow placed: %+v", it)
	}
	if it := s.Items[landed]; !it.Done || it.Revision != "abc1234" || it.Station != "" {
		t.Fatalf("landed bootstrap story: %+v", it)
	}
	if it := s.Items[stranger]; it.Station != "" {
		t.Fatalf("story of an undeclared member placed: %+v", it)
	}
	var ops []string
	for _, e := range s.Events {
		ops = append(ops, e.Operation)
		if e.Operation == "policy.apply" && (e.Subject != revA || e.ActorKind != ledger.KindPerson) {
			t.Fatalf("apply event: %+v", e)
		}
	}
	if got := strings.Join(ops[2:], ","); got != "story.new,story.new,story.new,story.done,story.new,policy.apply,item.place" {
		t.Fatalf("events: %s", got)
	}

	// Once a policy is applied, story new places at once.
	if r, err := f.NewStory("bob", StoryFile{Title: "after"}); err != nil || r.Item.Station != "backlog" {
		t.Fatalf("story new after apply: %+v %v", r.Item, err)
	}
	if _, err := f.NewStory("bob", StoryFile{Title: "ghost member", Member: "ghost"}); err == nil {
		t.Fatal("story for a member the applied policy lacks")
	}
	if _, err := f.NewStory("bob", StoryFile{Title: "ghost workflow", Workflow: "ghost"}); err == nil {
		t.Fatal("story naming an undeclared workflow")
	}
	if _, err := f.ApplyPolicy("bob", source(process(storyFlow("delivery", "sto")), revA, nil)); !errors.Is(err, ErrPolicyUnchanged) {
		t.Fatalf("re-apply: %v", err)
	}
	// Two workflows of one kind: the story must name one or its member's default.
	two := process(storyFlow("delivery", "sto"), storyFlow("docs", "sto"))
	if _, err := f.ApplyPolicy("bob", source(two, revB, nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.NewStory("bob", StoryFile{Title: "ambiguous"}); err == nil || !strings.Contains(err.Error(), "several workflows") {
		t.Fatalf("ambiguous workflow: %v", err)
	}
	if r, err := f.NewStory("bob", StoryFile{Title: "docs", Workflow: "docs"}); err != nil || r.Item.Workflow != "docs" {
		t.Fatalf("named workflow: %+v %v", r.Item, err)
	}
	// Removing a station items stand on, or re-prefixing a kind with items, is a migration.
	moved := process(storyFlow("delivery", "sto"))
	st := moved.Workflows["delivery"]
	st.Start, st.Stations = "todo", map[string]kernel.Station{"todo": {Terminal: true}}
	moved.Workflows["delivery"] = st
	if _, err := f.ApplyPolicy("bob", source(moved, revC, nil)); err == nil || !strings.Contains(err.Error(), "migration") {
		t.Fatalf("station removed under items: %v", err)
	}
	if _, err := f.ApplyPolicy("bob", source(process(storyFlow("delivery", "tsk"), storyFlow("docs", "tsk")), revC, nil)); err == nil || !strings.Contains(err.Error(), "migration") {
		t.Fatalf("prefix changed under items: %v", err)
	}
}

func TestApplyRefusedOnceASubstrateWorkflowApplies(t *testing.T) {
	f := ownedLedger(t)
	kaikaku := kernel.Flow{Name: "substrate", Kind: "process", Prefix: "prc", Version: 1, Start: "change",
		Stations: map[string]kernel.Station{"change": {Next: "apply"}, "apply": {Action: "apply", Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", source(process(storyFlow("delivery", "sto"), kaikaku), revA, nil)); err != nil {
		t.Fatal(err)
	}
	_, err := f.ApplyPolicy("bob", source(process(storyFlow("delivery", "sto")), revB, nil))
	if !errors.Is(err, ErrPolicyWriter) || !strings.Contains(err.Error(), `"substrate"`) {
		t.Fatalf("second apply: %v", err)
	}
}

func TestApplyChecksKindsAndPerson(t *testing.T) {
	f := ownedLedger(t)
	for name, p := range map[string]kernel.Process{
		"long prefix":   process(storyFlow("delivery", "story")),
		"two prefixes":  process(storyFlow("delivery", "sto"), storyFlow("docs", "doc")),
		"shared prefix": process(storyFlow("delivery", "sto"), kernel.Flow{Name: "goal", Kind: "goal", Prefix: "sto", Version: 1}),
		"request":       process(kernel.Flow{Name: "ask", Kind: "request", Prefix: "ask", Version: 1}),
	} {
		if _, err := f.ApplyPolicy("bob", source(p, revA, nil)); err == nil {
			t.Errorf("%s: applied", name)
		}
	}
	if _, err := f.ApplyPolicy("bob", source(process(), "main", nil)); err == nil {
		t.Fatal("applied an unresolved revision")
	}
	if err := f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"owner", "intake"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ApplyPolicy("claude", source(process(), revA, nil)); err == nil || !strings.Contains(err.Error(), "agent") {
		t.Fatalf("an agent applied policy: %v", err)
	}
	// A policy kind's own prefix mints its IDs.
	if _, err := f.ApplyPolicy("bob", source(process(storyFlow("delivery", "usr")), revA, nil)); err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("claude", StoryFile{Title: "agent intake"})
	if err != nil || !strings.HasPrefix(r.ID, "usr_") {
		t.Fatalf("policy prefix: %q %v", r.ID, err)
	}
}

func TestAddPrincipal(t *testing.T) {
	f := ownedLedger(t)
	if err := f.AddPrincipal("bob", "agent:claude", kernel.Principal{Roles: []string{"intake", "developer"}}); err != nil {
		t.Fatal(err)
	}
	for name, try := range map[string]func() error{
		"agent grants": func() error {
			return f.AddPrincipal("agent:claude", "eve", kernel.Principal{Person: true, Roles: []string{"owner"}})
		},
		"reserved name": func() error { return f.AddPrincipal("bob", "bootstrap", kernel.Principal{Roles: []string{"intake"}}) },
		"no roles":      func() error { return f.AddPrincipal("bob", "x", kernel.Principal{}) },
		"agent os user": func() error {
			return f.AddPrincipal("bob", "x", kernel.Principal{Roles: []string{"intake"}, OSUser: "x"})
		},
		"shared os user": func() error {
			return f.AddPrincipal("bob", "x", kernel.Principal{Person: true, Roles: []string{"intake"}, OSUser: "bob"})
		},
		"last owner": func() error {
			return f.AddPrincipal("bob", "bob", kernel.Principal{Person: true, Roles: []string{"operator"}})
		},
	} {
		if err := try(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := f.AddPrincipal("bob", "alice", kernel.Principal{Person: true, Roles: []string{"owner"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "bob", kernel.Principal{Person: true, Roles: []string{"operator"}, OSUser: "bob"}); err != nil {
		t.Fatalf("an owner left while another remains: %v", err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	last := s.Events[len(s.Events)-1]
	if last.Operation != "principal.add" || last.Subject != "bob" || !strings.Contains(last.Evidence, `"replaced":true`) {
		t.Fatalf("event: %+v", last)
	}
}

// Reserved actor names are Satelle itself, even when a principal shares one.
func TestReservedActorsAreSatelle(t *testing.T) {
	s := &State{Authority: kernel.Authority{"bootstrap": {Person: true}, "adoption": {}, "satelle": {}, "bob": {Person: true}}}
	for _, name := range ReservedActors {
		if got := s.actorKind(name); got != ledger.KindSatelle {
			t.Errorf("%s classified %s", name, got)
		}
	}
	if s.actorKind("bob") != ledger.KindPerson {
		t.Fatal("bob is a person")
	}
}

func TestCreateMintsHubID(t *testing.T) {
	f, err := Create(testutil.TempDir(t), DefaultConfig("press", testutil.TempDir(t)), DefaultAuthority())
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil || !strings.HasPrefix(s.HubID, "hub_") {
		t.Fatalf("hub ID %q %v", s.HubID, err)
	}
}

func TestStoryFileRaisedOnce(t *testing.T) {
	f := ownedLedger(t)
	st, err := ParseStory([]byte(storyText))
	if err != nil {
		t.Fatal(err)
	}
	st.Source = "stories/lease.md"
	r, err := f.NewStory("bob", st)
	if err != nil {
		t.Fatal(err)
	}
	if r.Item.Source != "stories/lease.md" || r.Item.SourceDigest != st.Digest() {
		t.Fatalf("source not recorded: %+v", r.Item)
	}
	written, err := WithID([]byte(strings.ReplaceAll(storyText, "\n", "\r\n")), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	again, err := ParseStory(written)
	if err != nil || again.ID != r.ID || again.Digest() != st.Digest() || !strings.HasSuffix(string(written), "Not a field.\r\n") {
		t.Fatalf("written back: %+v %v", again, err)
	}
	again.Source = "elsewhere.md"
	for name, dup := range map[string]StoryFile{
		"same id":      again,
		"same path":    {Title: "changed", Source: "stories/lease.md"},
		"same content": func() StoryFile { c := st; c.Source = "copy.md"; return c }(),
	} {
		if _, err := f.NewStory("bob", dup); err == nil || !strings.Contains(err.Error(), "already raised") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A fresh ledger raises the tracked file under the ID it carries.
	other := ownedLedger(t)
	if r2, err := other.NewStory("bob", again); err != nil || r2.ID != r.ID {
		t.Fatalf("id carried to a new ledger: %+v %v", r2, err)
	}
	if _, err := WithID([]byte("no front matter"), r.ID); err == nil {
		t.Fatal("wrote an id into a file without front matter")
	}
}

func TestBootstrapDoneIsTheOwners(t *testing.T) {
	f := ownedLedger(t)
	if err := f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"intake"}}); err != nil {
		t.Fatal(err)
	}
	done := StoryFile{Title: "merged earlier", Origin: OriginBootstrap, State: StateDone, Revision: "0123abcd"}
	if _, err := f.NewStory("claude", done); err == nil || !strings.Contains(err.Error(), "agent") {
		t.Fatalf("an agent recorded landed work: %v", err)
	}
	r, err := f.NewStory("claude", StoryFile{Title: "bootstrap", Origin: OriginBootstrap})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := f.NewStory("bob", StoryFile{Title: "new work"})
	if err != nil {
		t.Fatal(err)
	}
	for name, try := range map[string]func() error{
		"agent":        func() error { return f.RecordDone("claude", r.ID, "0123abcd") },
		"bad revision": func() error { return f.RecordDone("bob", r.ID, "HEAD") },
		"not boot":     func() error { return f.RecordDone("bob", plain.ID, "0123abcd") },
		"missing":      func() error { return f.RecordDone("bob", "sto_00000000", "0123abcd") },
	} {
		if err := try(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := f.RecordDone("bob", r.ID, "0123abcd"); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordDone("bob", r.ID, "0123abcd"); err == nil {
		t.Fatal("recorded done twice")
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	last := s.Events[len(s.Events)-1]
	if last.Operation != "story.done" || last.Actor != "bob" || !strings.Contains(last.Evidence, `"recorded_by":"owner"`) || !s.Items[r.ID].Done {
		t.Fatalf("done event: %+v", last)
	}
	for _, bad := range []string{
		"+++\ntitle = \"x\"\nstate = \"done\"\nrevision = \"abc1234\"\n+++\n",
		"+++\ntitle = \"x\"\norigin = \"bootstrap\"\nstate = \"done\"\n+++\n",
		"+++\ntitle = \"x\"\norigin = \"bootstrap\"\nstate = \"running\"\nrevision = \"abc1234\"\n+++\n",
		"+++\ntitle = \"x\"\nrevision = \"abc1234\"\n+++\n",
		"+++\ntitle = \"x\"\norigin = \"bootstrap\"\nstate = \"done\"\nrevision = \"main\"\n+++\n",
		"+++\nid = \"story-1\"\ntitle = \"x\"\n+++\n",
	} {
		if _, err := ParseStory([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
