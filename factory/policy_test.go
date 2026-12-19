package factory

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

const revA = "1111111111111111111111111111111111111111"
const revB = "2222222222222222222222222222222222222222"
const revC = "3333333333333333333333333333333333333333"
const revD = "4444444444444444444444444444444444444444"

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
	return func(auth kernel.Authority, _ string) (kernel.Process, string, error) {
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
		r, err := raiseConfirmed(f, "bob", st)
		if err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	plain := raise(StoryFile{Title: "plain", Origin: OriginBootstrap})
	named := raise(StoryFile{Title: "named", Workflow: "ghost"})
	landed := raise(StoryFile{Title: "landed", Origin: OriginBootstrap, State: StateDone, Revision: "abc1234"})
	stranger := raise(StoryFile{Title: "elsewhere", Member: "other"})

	if _, err := f.ApplyPolicy("nobody", "", source(process(storyFlow("delivery", "sto")), revA, nil)); err == nil {
		t.Fatal("an undeclared principal applied policy")
	}
	var seen kernel.Authority
	rep, err := f.ApplyPolicy("bob", "", source(process(storyFlow("delivery", "sto")), revA, &seen))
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
	if got := strings.Join(ops[3:], ","); got != "story.new,story.confirm,story.new,story.confirm,story.new,story.done,story.new,story.confirm,policy.apply,item.place" {
		t.Fatalf("events: %s", got)
	}

	// Once a policy is applied, story new places at once.
	if r, err := raiseConfirmed(f, "bob", StoryFile{Title: "after"}); err != nil || r.Item.Station != "backlog" {
		t.Fatalf("story new after apply: %+v %v", r.Item, err)
	}
	if _, err := raiseConfirmed(f, "bob", StoryFile{Title: "ghost member", Member: "ghost"}); err == nil {
		t.Fatal("story for a member the applied policy lacks")
	}
	if _, err := raiseConfirmed(f, "bob", StoryFile{Title: "ghost workflow", Workflow: "ghost"}); err == nil {
		t.Fatal("story naming an undeclared workflow")
	}
	if _, err := f.ApplyPolicy("bob", "", source(process(storyFlow("delivery", "sto")), revA, nil)); !errors.Is(err, ErrPolicyUnchanged) {
		t.Fatalf("re-apply: %v", err)
	}
	// Two workflows of one kind: the story must name one or its member's default.
	two := process(storyFlow("delivery", "sto"), storyFlow("docs", "sto"))
	if _, err := f.ApplyPolicy("bob", "", source(two, revB, nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := raiseConfirmed(f, "bob", StoryFile{Title: "ambiguous"}); err == nil || !strings.Contains(err.Error(), "several workflows") {
		t.Fatalf("ambiguous workflow: %v", err)
	}
	if r, err := raiseConfirmed(f, "bob", StoryFile{Title: "docs", Workflow: "docs"}); err != nil || r.Item.Workflow != "docs" {
		t.Fatalf("named workflow: %+v %v", r.Item, err)
	}
	// Removing a station items stand on, or re-prefixing a kind with items, is a migration.
	moved := process(storyFlow("delivery", "sto"))
	st := moved.Workflows["delivery"]
	st.Start, st.Stations = "todo", map[string]kernel.Station{"todo": {Terminal: true}}
	moved.Workflows["delivery"] = st
	if _, err := f.ApplyPolicy("bob", "", source(moved, revC, nil)); err == nil || !strings.Contains(err.Error(), "migration") {
		t.Fatalf("station removed under items: %v", err)
	}
	// Keeping the station but changing the route still needs a higher version.
	// A version increase applies while items stand on stations that still
	// exist. Removing a station is the case that needs a migration map.
	rerouted := process(storyFlow("delivery", "sto"), storyFlow("docs", "sto"))
	st = rerouted.Workflows["delivery"]
	st.Stations = map[string]kernel.Station{"backlog": {Next: "review"}, "review": {Next: "done"}, "done": {Terminal: true}}
	rerouted.Workflows["delivery"] = st
	unchanged := ledgerBytes(t, f)
	if _, err := f.ApplyPolicy("bob", "", source(rerouted, revC, nil)); err == nil || !strings.Contains(err.Error(), "without a version increase") {
		t.Fatalf("changed next at the same version: %v", err)
	}
	if ledgerBytes(t, f) != unchanged {
		t.Fatal("a refused apply changed the ledger")
	}
	st.Version = 2
	rerouted.Workflows["delivery"] = st
	if _, err := f.ApplyPolicy("bob", "", source(rerouted, revC, nil)); err != nil {
		t.Fatalf("a higher version may change a workflow whose in-flight stations still exist: %v", err)
	}
	// The docs item is in flight on backlog, which this candidate keeps.
	docs := rerouted.Workflows["docs"]
	docs.Version, docs.Stations = 2, map[string]kernel.Station{"backlog": {Next: "done", Gates: nil}, "done": {Terminal: true}, "spare": {Terminal: true}}
	widened := process(st, docs)
	if _, err := f.ApplyPolicy("bob", "", source(widened, revD, nil)); err != nil {
		t.Fatalf("docs stations still exist under the item in flight: %v", err)
	}
	if _, err := f.ApplyPolicy("bob", "", source(process(storyFlow("delivery", "tsk"), storyFlow("docs", "tsk")), revC, nil)); err == nil || !strings.Contains(err.Error(), "migration") {
		t.Fatalf("prefix changed under items: %v", err)
	}
}

func ledgerBytes(t *testing.T, f *Factory) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.Dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestReapplyKeepsMembersOfWorkInFlight(t *testing.T) {
	f := ownedLedger(t)
	if _, err := f.ApplyPolicy("bob", "", source(process(storyFlow("delivery", "sto")), revA, nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := raiseConfirmed(f, "bob", StoryFile{Title: "on satelle-2", Member: "satelle-2"}); err != nil {
		t.Fatal(err)
	}
	onlySelf := process(storyFlow("delivery", "sto"))
	delete(onlySelf.Members, "satelle-2")
	before := ledgerBytes(t, f)
	if _, err := f.ApplyPolicy("bob", "", source(onlySelf, revB, nil)); err == nil || !strings.Contains(err.Error(), "no longer declares the member") {
		t.Fatalf("member removed under work in flight: %v", err)
	}
	if ledgerBytes(t, f) != before {
		t.Fatal("a refused apply changed the ledger")
	}
	// A policy with no members declares none: intake is refused.
	none := process(storyFlow("delivery", "sto"))
	none.Members = nil
	g := ownedLedger(t)
	waiting, err := raiseConfirmed(g, "bob", StoryFile{Title: "waiting"})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := g.ApplyPolicy("bob", "", source(none, revA, nil))
	if err != nil || len(rep.Placed) != 0 || len(rep.Unplaced) != 1 || rep.Unplaced[0].Item != waiting.ID {
		t.Fatalf("waiting story of an undeclared member: %+v %v", rep, err)
	}
	if _, err := raiseConfirmed(g, "bob", StoryFile{Title: "new"}); err == nil || !strings.Contains(err.Error(), "not declared") {
		t.Fatalf("story for an undeclared member: %v", err)
	}
}

func TestPlacementPrefersMemberDefaultThenNamedWorkflow(t *testing.T) {
	f := ownedLedger(t)
	p := process(storyFlow("delivery", "sto"), storyFlow("docs", "sto"))
	p.Members["satelle-2"] = kernel.Member{DefaultWorkflow: "docs"}
	if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ member, named, want string }{
		{"satelle-2", "", "docs"}, {"satelle-2", "delivery", "delivery"}, {"self", "docs", "docs"},
	} {
		r, err := raiseConfirmed(f, "bob", StoryFile{Title: c.member + c.named, Member: c.member, Workflow: c.named})
		if err != nil || r.Item.Workflow != c.want || r.Item.Station != "backlog" {
			t.Fatalf("%+v: %+v %v", c, r.Item, err)
		}
	}
}

func TestControlBranchIsTheLedgers(t *testing.T) {
	f := ownedLedger(t)
	var got []string
	load := func(p kernel.Process, rev string) PolicySource {
		return func(_ kernel.Authority, branch string) (kernel.Process, string, error) {
			got = append(got, branch)
			return p, rev, nil
		}
	}
	rep, err := f.ApplyPolicy("bob", "", load(process(storyFlow("delivery", "sto")), revA))
	if err != nil || rep.Branch != DefaultBranch {
		t.Fatalf("first apply: %+v %v", rep, err)
	}
	before := ledgerBytes(t, f)
	if _, err := f.ApplyPolicy("bob", "satelle/setup", load(process(), revB)); err == nil || !strings.Contains(err.Error(), "recorded at the first apply") {
		t.Fatalf("reapply moved the control branch: %v", err)
	}
	if ledgerBytes(t, f) != before {
		t.Fatal("a refused apply changed the ledger")
	}
	if _, err := f.ApplyPolicy("bob", "", load(process(storyFlow("delivery", "sto"), storyFlow("docs", "sto")), revB)); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "main" || got[1] != "main" {
		t.Fatalf("loader saw branches %v", got)
	}
	g := ownedLedger(t)
	if rep, err := g.ApplyPolicy("bob", "trunk", load(process(), revA)); err != nil || rep.Branch != "trunk" {
		t.Fatalf("owner's first-apply branch: %+v %v", rep, err)
	}
	if s, _ := g.Snapshot(); s.Policy.Branch != "trunk" {
		t.Fatalf("branch not recorded: %+v", s.Policy)
	}
	if _, err := g.ApplyPolicy("bob", "", load(process(), revB)); err != nil || got[len(got)-1] != "trunk" {
		t.Fatalf("reapply used %v: %v", got, err)
	}
	if _, err := ownedLedger(t).ApplyPolicy("bob", "-x", load(process(), revA)); err == nil {
		t.Fatal("accepted a flag as a branch")
	}
}

// A finished story keeps its placement as history: its workflow can change
// once it is done, and the ledger reopens.
func TestDoneStoryReleasesItsWorkflow(t *testing.T) {
	f := ownedLedger(t)
	if _, err := f.ApplyPolicy("bob", "", source(process(storyFlow("delivery", "sto")), revA, nil)); err != nil {
		t.Fatal(err)
	}
	r, err := raiseConfirmed(f, "bob", StoryFile{Title: "landed before satelle", Origin: OriginBootstrap})
	if err != nil || r.Item.Station != "backlog" {
		t.Fatalf("placed: %+v %v", r.Item, err)
	}
	renamed := storyFlow("delivery", "sto")
	renamed.Version, renamed.Start = 2, "queue"
	renamed.Stations = map[string]kernel.Station{"queue": {Next: "done"}, "done": {Terminal: true}}
	before := ledgerBytes(t, f)
	if _, err := f.ApplyPolicy("bob", "", source(process(renamed), revB, nil)); err == nil || !strings.Contains(err.Error(), "migration") {
		t.Fatalf("renamed the station of work in flight: %v", err)
	}
	if ledgerBytes(t, f) != before {
		t.Fatal("a refused apply changed the ledger")
	}
	if _, err := f.RecordDone("bob", r.ID, "abc1234"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ApplyPolicy("bob", "", source(process(renamed), revB, nil)); err != nil {
		t.Fatalf("workflow change after the story was done: %v", err)
	}
	reopened, err := Open(f.Dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := reopened.Snapshot()
	if err != nil || !s.Items[r.ID].Done || s.Items[r.ID].Station != "backlog" || s.Policy.Revision != revB {
		t.Fatalf("reopened: %+v %v", s, err)
	}
}

// A member is never placed on a workflow whose commands it does not declare.
func TestPlacementNeedsTheMembersCommands(t *testing.T) {
	tested := storyFlow("delivery", "sto")
	tested.Stations = map[string]kernel.Station{"backlog": {Next: "done", Gates: []string{"unit"}}, "done": {Terminal: true}}
	plain := storyFlow("notes", "sto")
	p := process(tested, plain)
	p.Gates = map[string]kernel.Gate{"unit": {Kind: "check", Command: "test"}}
	p.Members = map[string]kernel.Member{"self": {Commands: map[string]string{"test": "go test ./..."}}, "docs": {}}

	f := ownedLedger(t)
	waiting, err := raiseConfirmed(f, "bob", StoryFile{Title: "docs, sole workflow", Member: "docs"})
	if err != nil {
		t.Fatal(err)
	}
	sole := process(tested)
	sole.Gates, sole.Members = p.Gates, p.Members
	rep, err := f.ApplyPolicy("bob", "", source(sole, revA, nil))
	if err != nil || len(rep.Unplaced) != 1 || rep.Unplaced[0].Item != waiting.ID || !strings.Contains(rep.Unplaced[0].Reason, "command test") {
		t.Fatalf("sole workflow, member without its command: %+v %v", rep, err)
	}
	before := ledgerBytes(t, f)
	if _, err := raiseConfirmed(f, "bob", StoryFile{Title: "docs again", Member: "docs"}); err == nil || !strings.Contains(err.Error(), "cannot run workflow") {
		t.Fatalf("sole-workflow placement: %v", err)
	}
	if _, err := raiseConfirmed(f, "bob", StoryFile{Title: "docs named", Member: "docs", Workflow: "delivery"}); err == nil || !strings.Contains(err.Error(), "cannot run workflow") {
		t.Fatalf("named placement: %v", err)
	}
	if ledgerBytes(t, f) != before {
		t.Fatal("a refused story changed the ledger")
	}
	if _, err := f.ApplyPolicy("bob", "", source(p, revB, nil)); err != nil {
		t.Fatal(err)
	}
	if r, err := raiseConfirmed(f, "bob", StoryFile{Title: "docs on notes", Member: "docs", Workflow: "notes"}); err != nil || r.Item.Workflow != "notes" {
		t.Fatalf("runnable named workflow: %+v %v", r.Item, err)
	}
	// self loses test while one of its stories is on delivery.
	inFlight, err := raiseConfirmed(f, "bob", StoryFile{Title: "self", Workflow: "delivery"})
	if err != nil || inFlight.Item.Workflow != "delivery" {
		t.Fatalf("self on delivery: %+v %v", inFlight.Item, err)
	}
	lost := process(tested, plain)
	lost.Gates = p.Gates
	lost.Members = map[string]kernel.Member{"self": {}, "docs": {}}
	before = ledgerBytes(t, f)
	if _, err := f.ApplyPolicy("bob", "", source(lost, revC, nil)); err == nil || !strings.Contains(err.Error(), "drops the command test") {
		t.Fatalf("dropped a command under work in flight: %v", err)
	}
	if ledgerBytes(t, f) != before {
		t.Fatal("a refused apply changed the ledger")
	}
}

func TestCommissionRefusedAfterApply(t *testing.T) {
	f := ownedLedger(t)
	if _, err := f.ApplyPolicy("bob", "", source(process(), revA, nil)); err != nil {
		t.Fatal(err)
	}
	before := ledgerBytes(t, f)
	if err := f.Commission(DefaultConfig("late", testutil.TempDir(t)), DefaultAuthority()); err == nil || !strings.Contains(err.Error(), "is applied") {
		t.Fatalf("commissioned an applied kernel ledger: %v", err)
	}
	if ledgerBytes(t, f) != before {
		t.Fatal("a refused commission changed the ledger")
	}
	// A valid commissioned v2 snapshot becomes invalid only by holding a policy.
	v2, err := Create(testutil.TempDir(t), DefaultConfig("v2", testutil.TempDir(t)), DefaultAuthority())
	if err != nil {
		t.Fatal(err)
	}
	s, err := v2.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := validateState(s); err != nil {
		t.Fatalf("commissioned snapshot: %v", err)
	}
	s.Policy = &AppliedPolicy{Revision: revA}
	if err := validateState(s); err == nil || !strings.Contains(err.Error(), "cannot hold an applied policy") {
		t.Fatalf("mixed snapshot: %v", err)
	}
}

func TestApplyRefusedOnceASubstrateWorkflowApplies(t *testing.T) {
	f := ownedLedger(t)
	kaikaku := kernel.Flow{Name: "substrate", Kind: "process", Prefix: "prc", Version: 1, Start: "change",
		Stations: map[string]kernel.Station{"change": {Next: "apply"}, "apply": {Action: "apply", Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", source(process(storyFlow("delivery", "sto"), kaikaku), revA, nil)); err != nil {
		t.Fatal(err)
	}
	_, err := f.ApplyPolicy("bob", "", source(process(storyFlow("delivery", "sto")), revB, nil))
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
		"story req":     process(storyFlow("delivery", "req")),
		"task sto":      process(kernel.Flow{Name: "task", Kind: "task", Prefix: "sto", Version: 1}),
	} {
		if _, err := f.ApplyPolicy("bob", "", source(p, revA, nil)); err == nil {
			t.Errorf("%s: applied", name)
		}
	}
	if _, err := f.ApplyPolicy("bob", "", source(process(), "main", nil)); err == nil {
		t.Fatal("applied an unresolved revision")
	}
	if err := f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"owner", "intake"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ApplyPolicy("claude", "", source(process(), revA, nil)); err == nil || !strings.Contains(err.Error(), "agent") {
		t.Fatalf("an agent applied policy: %v", err)
	}
	// A policy kind's own prefix mints its IDs.
	if _, err := f.ApplyPolicy("bob", "", source(process(storyFlow("delivery", "usr")), revA, nil)); err != nil {
		t.Fatal(err)
	}
	r, err := raiseConfirmed(f, "claude", StoryFile{Title: "agent intake"})
	if err != nil || !strings.HasPrefix(r.ID, "usr_") {
		t.Fatalf("policy prefix: %q %v", r.ID, err)
	}
	// Dropping the story workflow would move story back to sto_ under usr_ items.
	task := process(kernel.Flow{Name: "task", Kind: "task", Prefix: "usr", Version: 1})
	if _, err := f.ApplyPolicy("bob", "", source(task, revB, nil)); err == nil || !strings.Contains(err.Error(), "migration") {
		t.Fatalf("story prefix changed under items: %v", err)
	}
	// No kind may take a prefix that items of an undeclared kind carry.
	if err := f.update(func(s *State) error {
		s.Items["gol_00000001"] = &Item{ID: "gol_00000001", Kind: "goal", Fields: map[string]string{}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	objective := process(storyFlow("delivery", "usr"), kernel.Flow{Name: "objective", Kind: "objective", Prefix: "gol", Version: 1})
	if _, err := f.ApplyPolicy("bob", "", source(objective, revB, nil)); err == nil || !strings.Contains(err.Error(), "carries") {
		t.Fatalf("a new kind took a prefix items carry: %v", err)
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
	// An owner turning their own grant into an agent's acted as a person.
	if err := f.AddPrincipal("bob", "carol", kernel.Principal{Person: true, Roles: []string{"owner"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("carol", "carol", kernel.Principal{Roles: []string{"owner"}}); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.Snapshot(); s.Events[len(s.Events)-1].ActorKind != ledger.KindPerson {
		t.Fatalf("self grant attributed to the new kind: %+v", s.Events[len(s.Events)-1])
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

func TestInitRefusesAReservedOwnerName(t *testing.T) {
	for _, name := range ReservedActors {
		if _, err := InitOwned(testutil.TempDir(t), "x", Owner{Name: name, OSUser: name}); err == nil {
			t.Errorf("init as %s", name)
		}
	}
}

func TestNewStoryChecksLikeAFile(t *testing.T) {
	f := ownedLedger(t)
	before := ledgerBytes(t, f)
	for name, st := range map[string]StoryFile{
		"done, no origin":   {Title: "x", State: StateDone, Revision: "abc1234"},
		"done, no revision": {Title: "x", State: StateDone, Origin: OriginBootstrap},
		"other state":       {Title: "x", State: "running"},
		"bad id":            {Title: "x", ID: "sto-1"},
		"bad member":        {Title: "x", Member: "../x"},
		"no title":          {Title: " "},
	} {
		if _, err := raiseConfirmed(f, "bob", st); err == nil {
			t.Errorf("%s: raised", name)
		}
	}
	if ledgerBytes(t, f) != before {
		t.Fatal("a refused story changed the ledger")
	}
	if _, err := ParseStory([]byte("+++\nid = \"\"\ntitle = \"x\"\n+++\n")); err == nil || !errors.Is(err, ErrIDNotMinted) {
		t.Fatalf("empty id: %v", err)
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
	r, err := raiseConfirmed(f, "bob", st)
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
	if err != nil || again.ID != r.ID || again.Digest() != st.Digest() || !strings.HasSuffix(string(written), "Every section is a field.\r\n") {
		t.Fatalf("written back: %+v %v", again, err)
	}
	again.Source = "elsewhere.md"
	for name, dup := range map[string]StoryFile{
		"same id":      again,
		"same path":    {Title: "changed", Source: "stories/lease.md"},
		"same content": func() StoryFile { c := st; c.Source = "copy.md"; return c }(),
	} {
		if _, err := raiseConfirmed(f, "bob", dup); err == nil || !strings.Contains(err.Error(), "already raised") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A ledger that lacks the ID the file carries refuses it: ids are minted.
	other := ownedLedger(t)
	if r2, err := raiseConfirmed(other, "bob", again); !errors.Is(err, ErrIDNotMinted) {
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
	if _, err := raiseConfirmed(f, "claude", done); err == nil || !strings.Contains(err.Error(), "agent") {
		t.Fatalf("an agent recorded landed work: %v", err)
	}
	r, err := raiseConfirmed(f, "claude", StoryFile{Title: "bootstrap", Origin: OriginBootstrap})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := raiseConfirmed(f, "bob", StoryFile{Title: "new work"})
	if err != nil {
		t.Fatal(err)
	}
	for name, try := range map[string]func() error{
		"agent":        func() error { _, err := f.RecordDone("claude", r.ID, "0123abcd"); return err },
		"bad revision": func() error { _, err := f.RecordDone("bob", r.ID, "HEAD"); return err },
		"not boot":     func() error { _, err := f.RecordDone("bob", plain.ID, "0123abcd"); return err },
		"missing":      func() error { _, err := f.RecordDone("bob", "sto_00000000", "0123abcd"); return err },
	} {
		if err := try(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := f.RecordDone("bob", r.ID, "0123abcd"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.RecordDone("bob", r.ID, "0123abcd"); err == nil {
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

func deliveryLine(version int, side bool) kernel.Flow {
	stations := map[string]kernel.Station{
		"backlog": {Next: "done"},
		"done":    {Terminal: true},
	}
	if side {
		stations["backlog"] = kernel.Station{Next: "side"}
		stations["side"] = kernel.Station{Next: "done"}
		stations["other"] = kernel.Station{Next: "done"}
	}
	return kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: version, Start: "backlog", Stations: stations}
}

func mapSide(flow kernel.Flow, from, old, next string) kernel.Flow {
	flow.Migrate.From = map[string]struct{ Stations map[string]string }{
		from: {Stations: map[string]string{old: next}},
	}
	return flow
}

// A removed station with in-flight work stays refused without a migration map
// and moves, fencing the lease, when the candidate maps it. The move is one
// transaction with the policy: one unmapped station refuses the whole apply.
func TestMigrationMapMovesStationsAtomically(t *testing.T) {
	f := ownedLedger(t)
	if _, err := f.ApplyPolicy("bob", "", source(process(deliveryLine(1, true)), revA, nil)); err != nil {
		t.Fatal(err)
	}
	stay, err := raiseConfirmed(f, "bob", StoryFile{Title: "stays on backlog"})
	if err != nil {
		t.Fatal(err)
	}
	move, err := raiseConfirmed(f, "bob", StoryFile{Title: "leaves side"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := raiseConfirmed(f, "bob", StoryFile{Title: "leaves other"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.update(func(s *State) error {
		// A lease and a hold cannot share an item (validateState). The lease
		// proves fencing; the hold, on the other moved item, proves it stays.
		s.Items[move.ID].Station = "side"
		s.touch(move.ID)
		s.touch(other.ID)
		s.Items[move.ID].Epoch = 4
		s.Items[move.ID].Lease = &Lease{Owner: "claude", Epoch: 4, Until: time.Now().Add(time.Hour).UnixMilli()}
		s.Items[other.ID].Station = "other"
		s.Items[other.ID].Hold = &Hold{Station: "other", Obligation: "keep"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// side is gone; other remains, so the only in-flight removal is side.
	noSide := deliveryLine(2, true)
	delete(noSide.Stations, "side")
	noSide.Stations["backlog"] = kernel.Station{Next: "other"}
	before := ledgerBytes(t, f)
	if _, err := f.ApplyPolicy("bob", "", source(process(noSide), revB, nil)); err == nil || !strings.Contains(err.Error(), "migration") {
		t.Fatalf("removed a station with no map: %v", err)
	}
	if ledgerBytes(t, f) != before {
		t.Fatal("a refused apply changed the ledger")
	}
	mapped := mapSide(noSide, "1", "side", "backlog")
	mapped.Version = 1
	if _, err := f.ApplyPolicy("bob", "", source(process(mapped), revB, nil)); err == nil || !strings.Contains(err.Error(), "version") {
		t.Fatalf("changed workflow without a version increase: %v", err)
	}
	if ledgerBytes(t, f) != before {
		t.Fatal("a refused apply changed the ledger")
	}
	// other is removed too and has no map: nothing moves, including side.
	partial := mapSide(deliveryLine(2, false), "1", "side", "backlog")
	if _, err := f.ApplyPolicy("bob", "", source(process(partial), revB, nil)); err == nil || !strings.Contains(err.Error(), "other") || !strings.Contains(err.Error(), "migration") {
		t.Fatalf("one unmapped station: %v", err)
	}
	if ledgerBytes(t, f) != before {
		t.Fatal("a partial map changed the ledger")
	}
	both := mapSide(deliveryLine(2, false), "1", "side", "backlog")
	both.Migrate.From["1"].Stations["other"] = "backlog"
	rep, err := f.ApplyPolicy("bob", "", source(process(both), revB, nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Migrated) != 2 {
		t.Fatalf("migrated: %+v", rep.Migrated)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if s.Items[stay.ID].Station != "backlog" || s.Items[stay.ID].Lease != nil {
		t.Fatalf("story on a station that still exists: %+v", s.Items[stay.ID])
	}
	moved := s.Items[move.ID]
	if moved.Station != "backlog" || moved.Lease != nil || moved.Epoch != 5 || moved.Hold != nil {
		t.Fatalf("migrated item: %+v", moved)
	}
	held := s.Items[other.ID]
	if held.Station != "backlog" || held.Hold == nil || held.Hold.Obligation != "keep" {
		t.Fatalf("other item: %+v", held)
	}
	var mig *Event
	for i := range s.Events {
		if s.Events[i].Operation == "item.migrate" && s.Events[i].Subject == move.ID {
			mig = &s.Events[i]
		}
	}
	if mig == nil || mig.Epoch != 4 || !strings.Contains(mig.Evidence, `"from":"side"`) || !strings.Contains(mig.Evidence, `"fenced_epoch":4`) {
		t.Fatalf("migrate event: %+v", mig)
	}
}

// Once a workflow has an apply station, a person cannot apply. The item
// applies only the revision its land station recorded, under its live lease,
// and then leaves the station.
func TestApplyFromStationIsTheProcessWriter(t *testing.T) {
	f := ownedLedger(t)
	ship := kernel.Flow{Name: "substrate", Kind: "story", Prefix: "sto", Version: 1, Start: "land",
		Stations: map[string]kernel.Station{
			"land":  {Command: "land", Next: "apply"},
			"apply": {Action: "apply", Next: "done"},
			"done":  {Terminal: true},
		}}
	landed := func(flows ...kernel.Flow) kernel.Process {
		p := process(flows...)
		p.Members["self"] = kernel.Member{Commands: map[string]string{"land": "true"}}
		return p
	}
	if _, err := f.ApplyPolicy("bob", "", source(process(storyFlow("delivery", "sto")), revA, nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ApplyPolicy("bob", "", source(landed(storyFlow("delivery", "sto"), ship), revB, nil)); err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "claude", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "ada", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	r, err := raiseConfirmed(f, "bob", StoryFile{Title: "process change", Workflow: "substrate"})
	if err != nil || r.Item.Station != "land" {
		t.Fatalf("placed: %+v %v", r.Item, err)
	}
	plain, err := raiseConfirmed(f, "bob", StoryFile{Title: "ordinary", Workflow: "delivery"})
	if err != nil {
		t.Fatal(err)
	}
	ship.Version = 2
	candidate := landed(storyFlow("delivery", "sto"), ship)
	before := ledgerBytes(t, f)
	if _, err := f.ApplyPolicy("bob", "", source(candidate, revC, nil)); !errors.Is(err, ErrPolicyWriter) {
		t.Fatalf("a person applied after the substrate workflow: %v", err)
	}
	if _, err := f.ApplyFromStation("claude", plain.ID, 1, "", source(candidate, revC, nil)); err == nil || !strings.Contains(err.Error(), "apply") {
		t.Fatalf("apply from a delivery station: %v", err)
	}
	if err := f.update(func(s *State) error {
		it := s.Items[r.ID]
		s.touch(it.ID)
		it.Epoch = 7
		it.Lease = &Lease{Owner: "claude", Epoch: 7, Until: time.Now().Add(time.Hour).UnixMilli()}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordLanding("claude", r.ID, 7, revC); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil || s.Items[r.ID].Station != "apply" || s.Items[r.ID].Lease == nil || s.Items[r.ID].Lease.Epoch != 7 {
		t.Fatalf("after landing: %+v %v", s.Items[r.ID], err)
	}
	before = ledgerBytes(t, f)
	if _, err := f.ApplyFromStation("ada", r.ID, 7, "", source(candidate, revC, nil)); !errors.Is(err, ErrFenced) {
		t.Fatalf("agent without the lease: %v", err)
	}
	if _, err := f.ApplyFromStation("claude", r.ID, 7, "", source(candidate, revD, nil)); err == nil || !strings.Contains(err.Error(), "not that revision") {
		t.Fatalf("apply of another tip: %v", err)
	}
	if ledgerBytes(t, f) != before {
		t.Fatal("a refused apply changed the ledger")
	}
	rep, err := f.ApplyFromStation("claude", r.ID, 7, "", source(candidate, revC, nil))
	if err != nil || rep.Via != r.ID || rep.Revision != revC {
		t.Fatalf("apply from the station: %+v %v", rep, err)
	}
	s, err = f.Snapshot()
	if err != nil || s.Policy.Revision != revC || !s.Items[r.ID].Done || s.Items[r.ID].Station != "done" || s.Items[r.ID].Lease != nil || s.Items[r.ID].Epoch != 8 {
		t.Fatalf("after apply: policy %v item %+v %v", s.Policy, s.Items[r.ID], err)
	}
	found := false
	for _, e := range s.Events {
		if e.Operation == "policy.apply" && e.Subject == revC && strings.Contains(e.Evidence, `"via":"`+r.ID+`"`) && e.Actor == "claude" {
			found = true
		}
	}
	if !found {
		t.Fatal("policy.apply did not name the item")
	}
	if _, err := f.ApplyFromStation("claude", r.ID, 8, "", source(candidate, revC, nil)); err == nil || !strings.Contains(err.Error(), "apply") {
		t.Fatalf("second apply via the same item: %v", err)
	}
	if s, err = f.Snapshot(); err != nil || s.Policy.Revision != revC {
		t.Fatalf("second apply changed the policy: %v", err)
	}
	// Until the driver performs land and apply, the owner does, with no lease.
	// An agent without one is still refused.
	owner, err := raiseConfirmed(f, "bob", StoryFile{Title: "owner lands", Workflow: "substrate"})
	if err != nil || owner.Item.Station != "land" {
		t.Fatalf("owner story: %+v %v", owner.Item, err)
	}
	if err := f.RecordLanding("ada", owner.ID, 0, revD); !errors.Is(err, ErrFenced) {
		t.Fatalf("agent landed with no lease: %v", err)
	}
	if err := f.RecordLanding("bob", owner.ID, 0, revD); err != nil {
		t.Fatal(err)
	}
	s, err = f.Snapshot()
	if err != nil || s.Items[owner.ID].Station != "apply" || s.Items[owner.ID].Lease != nil {
		t.Fatalf("owner landing: %+v %v", s.Items[owner.ID], err)
	}
	if _, err := f.ApplyFromStation("ada", owner.ID, 0, "", source(candidate, revD, nil)); !errors.Is(err, ErrFenced) {
		t.Fatalf("agent applied with no lease: %v", err)
	}
	rep, err = f.ApplyFromStation("bob", owner.ID, 0, "", source(candidate, revD, nil))
	if err != nil || rep.Via != owner.ID || rep.Revision != revD {
		t.Fatalf("owner apply: %+v %v", rep, err)
	}
	s, err = f.Snapshot()
	if err != nil || s.Policy.Revision != revD || !s.Items[owner.ID].Done || s.Items[owner.ID].Lease != nil {
		t.Fatalf("after the owner's apply: policy %v item %+v %v", s.Policy, s.Items[owner.ID], err)
	}
}

// AC1, AC2, AC3: a story that names no workflow is placed by its category
// through the member's [members.<m>.workflows] routes, at story new and at
// policy apply; an unrouted category falls back to the default workflow (and,
// with none, the sole workflow of kind story); a named workflow wins.
func TestPlacementRoutesByCategory(t *testing.T) {
	f := ownedLedger(t)
	waiting, err := raiseConfirmed(f, "bob", StoryFile{Title: "unplaced docs", Member: "satelle-2", Category: "docs"})
	if err != nil {
		t.Fatal(err)
	}
	p := process(storyFlow("delivery", "sto"), storyFlow("docs", "sto"), storyFlow("substrate", "sto"))
	p.Members["satelle-2"] = kernel.Member{DefaultWorkflow: "delivery",
		Workflows: map[string]string{"feature": "delivery", "docs": "docs", "process": "substrate"}}
	rep, err := f.ApplyPolicy("bob", "", source(p, revA, nil))
	// AC1: policy apply places an unplaced story by its category.
	if err != nil || len(rep.Placed) != 1 || rep.Placed[0].Item != waiting.ID || rep.Placed[0].Workflow != "docs" {
		t.Fatalf("apply: %+v %v", rep, err)
	}
	s, _ := f.Snapshot()
	if got := s.Policy.Routes["satelle-2"]; got["docs"] != "docs" || got["process"] != "substrate" || s.Policy.Routes["self"] != nil {
		t.Fatalf("applied routes: %+v", s.Policy.Routes)
	}
	for _, c := range []struct{ name, category, named, want string }{
		{"AC1 routed docs", "docs", "", "docs"},
		{"AC1 routed process", "process", "", "substrate"},
		{"AC2 unrouted category", "fix", "", "delivery"},
		{"AC2 no category", "", "", "delivery"},
		{"AC3 named wins", "docs", "delivery", "delivery"},
		{"AC3 named wins over default", "fix", "substrate", "substrate"},
	} {
		r, err := raiseConfirmed(f, "bob", StoryFile{Title: c.name, Member: "satelle-2", Category: c.category, Workflow: c.named})
		if err != nil || r.Item.Workflow != c.want || r.Item.Station != "backlog" {
			t.Fatalf("%s: %+v %v", c.name, r.Item, err)
		}
	}
	// AC2: with no default_workflow, an unrouted category falls to the sole
	// workflow of kind story; with several, it is refused naming the routes.
	sole := process(storyFlow("delivery", "sto"))
	sole.Members["satelle-2"] = kernel.Member{Workflows: map[string]string{"docs": "delivery"}}
	g := ownedLedger(t)
	if _, err := g.ApplyPolicy("bob", "", source(sole, revA, nil)); err != nil {
		t.Fatal(err)
	}
	if r, err := raiseConfirmed(g, "bob", StoryFile{Title: "sole", Member: "satelle-2", Category: "fix"}); err != nil || r.Item.Workflow != "delivery" {
		t.Fatalf("sole fallback: %+v %v", r.Item, err)
	}
	p.Members["satelle-2"] = kernel.Member{Workflows: map[string]string{"docs": "docs"}}
	if _, err := f.ApplyPolicy("bob", "", source(p, revB, nil)); err != nil {
		t.Fatal(err)
	}
	if r, err := raiseConfirmed(f, "bob", StoryFile{Title: "routed without default", Member: "satelle-2", Category: "docs"}); err != nil || r.Item.Workflow != "docs" {
		t.Fatalf("routed without a default: %+v %v", r.Item, err)
	}
	if _, err := raiseConfirmed(f, "bob", StoryFile{Title: "ambiguous", Member: "satelle-2", Category: "fix"}); err == nil ||
		!strings.Contains(err.Error(), "members.satelle-2.workflows") {
		t.Fatalf("unrouted category among several workflows: %v", err)
	}
}

// A route to a workflow of another kind never places a story there: routing
// applies only when the routed workflow carries the item's kind.
func TestRouteOfAnotherKindFallsThrough(t *testing.T) {
	p := &AppliedPolicy{Members: map[string]string{"m": "delivery"},
		Routes: map[string]map[string]string{"m": {"docs": "issue"}},
		Workflows: map[string]kernel.Flow{"delivery": storyFlow("delivery", "sto"),
			"issue": {Name: "issue", Kind: "batch", Prefix: "iss", Version: 1}}}
	if got, err := p.workflowFor(StoryKind, "m", "docs", ""); err != nil || got != "delivery" {
		t.Fatalf("route of another kind: %q %v", got, err)
	}
}
