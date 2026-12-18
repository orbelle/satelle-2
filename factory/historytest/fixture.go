package historytest

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/replica/replicadb"
)

const (
	revA = "1111111111111111111111111111111111111111"
	revB = "2222222222222222222222222222222222222222"
	revC = "3333333333333333333333333333333333333333"
	revD = "4444444444444444444444444444444444444444"
	revE = "5555555555555555555555555555555555555555"
)

var Agents = []string{"claude", "codex", "gemini", "mistral"}

type Fixture struct {
	Factory *factory.Factory
	Now     time.Time

	Done, Cancelled, Leased, Active string
	Cleaned, Landed                 string
	CleanedStories, LandedStories   []string

	Request, Presented, Returned, Candidate string
	Carried                                 []string
	ReturnedEpoch                           uint64
}

func Process() kernel.Process {
	story := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
		"code":     {Role: "developer", Task: "code", Worktree: true, Next: "approved"},
		"approved": {Wait: "candidate", Next: "done"},
		"done":     {Terminal: true}}}
	train := kernel.Flow{Name: "ship", Kind: "candidate", Prefix: "cnd", Version: 1, Start: "gather", Stations: map[string]kernel.Station{
		"gather": {Action: "select", Select: kernel.Selection{Kind: "story", Station: "approved", Max: 2}, Next: "merge"},
		"merge":  {Action: "merge", Extract: "code", Next: "land"},
		"land":   {Action: "land", Command: "land", Failure: "merge", Rounds: 1, Next: "done"},
		"done":   {Terminal: true}}}
	checked := kernel.Flow{Name: "checked", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
		"code":     {Role: "developer", Task: "code", Worktree: true, Next: "unit"},
		"unit":     {Gates: []string{"unit"}, Failure: "code", Rounds: 3, Next: "approved"},
		"approved": {Wait: "candidate", Next: "done"},
		"done":     {Terminal: true}}}
	probe := kernel.Flow{Name: "probe", Kind: "candidate", Prefix: "cnd", Version: 1, Start: "gather", Stations: map[string]kernel.Station{
		"gather": {Action: "select", Select: kernel.Selection{Kind: "story", Station: "approved", Max: 2}, Next: "merge"},
		"merge":  {Action: "merge", Extract: "code", Next: "check"},
		"check":  {Gates: []string{"unit"}, Failure: "merge", Rounds: 3, Next: "land"},
		"land":   {Action: "land", Command: "land", Failure: "merge", Rounds: 1, Next: "done"},
		"done":   {Terminal: true}}}
	p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": story, "ship": train, "checked": checked, "probe": probe}}
	p.Gates = map[string]kernel.Gate{"unit": {Kind: "check", Command: "test", Mode: kernel.Enforce}}
	p.Members = map[string]kernel.Member{"self": {DefaultWorkflow: "delivery", Commands: map[string]string{"land": "true", "test": "true"}}}
	p.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{"paid-service": {Mode: "decision", Role: "operator", Version: 1}}
	p.Screening.OpenCap = 2
	p.Screening.Rounds = 2
	p.Screening.Roster = "screener"
	p.Screening.Forward = []string{"price", "authority", "person"}
	return p
}

func Build(t testing.TB, dir string) Fixture {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	f, err := factory.InitOwned(dir, "history", factory.Owner{Name: "bob", OSUser: "bob", Origin: factory.Origin{Host: "nuc", Session: "s-init"}})
	must(err)
	f.Origin = factory.Origin{Host: "nuc", Session: "s-fixture"}
	now := time.Now().UTC()
	f.Clock = func() time.Time { return now }
	f.EventClock = f.Clock
	x := Fixture{Factory: f}
	must(f.AddPrincipal("bob", "dev", kernel.Principal{Roles: []string{"developer"}}))
	must(f.AddPrincipal("bob", "m1", kernel.Principal{Roles: []string{factory.DriverRole}}))
	for _, agent := range Agents {
		must(f.AddPrincipal("bob", "agent:"+agent, kernel.Principal{Roles: []string{"developer"}}))
	}
	_, err = f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return Process(), revA, nil })
	must(err)

	raise := func(st factory.StoryFile) string {
		t.Helper()
		r, err := f.NewStory("bob", st)
		must(err)
		_, err = f.ConfirmStory("bob", r.ID)
		must(err)
		return r.ID
	}
	approved := func(title, rev string) string {
		t.Helper()
		id := raise(factory.StoryFile{Title: title, Category: "feature", Tags: []string{"landed"}, Body: "## Intent\ns\n"})
		it, err := f.Claim("dev", factory.Claim{Item: id})
		must(err)
		n := it.Lease.Epoch
		must(f.RecordWorktree("dev", id, n, "story/"+id, revB))
		must(f.Push("dev", id, n, "", rev))
		must(f.PushConfirmed("dev", id, n, rev))
		_, err = f.Present("dev", id, n, rev)
		must(err)
		s, err := f.Snapshot()
		must(err)
		must(f.AdvanceUngated(s, id))
		return id
	}
	land := func(stories []string, merged, landed string) string {
		t.Helper()
		c, err := f.OpenTrain("m1", "ship", "self", factory.TrainStep{Step: factory.StepSelect, Stories: stories})
		must(err)
		n := c.Lease.Epoch
		must(f.RecordTrain("m1", c.ID, n, factory.TrainStep{Step: factory.StepMerged, Base: revA, Revision: merged, Stories: stories}))
		must(f.RecordTrain("m1", c.ID, n, factory.TrainStep{Step: factory.StepLanded, Revision: landed}))
		return c.ID
	}

	x.CleanedStories = []string{approved("first landed", revC), approved("second landed", revD)}
	x.Cleaned = land(x.CleanedStories, revB, revB)
	must(f.TrainCleaned("m1", x.Cleaned))
	x.LandedStories = []string{approved("third landed", revE)}
	x.Landed = land(x.LandedStories, revC, revC)

	x.Done = raise(factory.StoryFile{Title: "bootstrap done", Origin: factory.OriginBootstrap, Category: "chore", Tags: []string{"old"}})
	_, err = f.RecordDone("bob", x.Done, "abc1234")
	must(err)

	x.Cancelled = raise(factory.StoryFile{Title: "cancelled", Category: "feature", Tags: []string{"gone"}, Body: "## Intent\nc\n"})
	c, err := f.Claim("dev", factory.Claim{Item: x.Cancelled, Selection: `{"chosen":"gemini","principal":"dev"}`})
	must(err)
	_, err = f.Observe(factory.OpWouldRefuse, x.Cancelled, map[string]string{"rule": "outside"}, false)
	must(err)
	must(f.Release("dev", x.Cancelled, c.Lease.Epoch))
	must(f.CancelStory("bob", x.Cancelled, "superseded", ""))

	_, err = f.Observe(factory.OpSessionSeen, "s-other", map[string]string{"harness": "claude"}, true)
	must(err)
	x.Active = raise(factory.StoryFile{Title: "active", Category: "bug", Tags: []string{"live"}, Body: "## Intent\na\n"})
	now = now.Add(factory.AnchorAge + time.Minute)
	_, err = f.Observe(factory.OpSessionSeen, "s-third", map[string]string{"harness": "claude"}, true)
	must(err)

	x.Leased = raise(factory.StoryFile{Title: "leased", Category: "feature", Tags: []string{"live", "surface:cli"}, Body: "## Intent\nl\n"})
	_, err = f.Claim("dev", factory.Claim{Item: x.Leased, Selection: `{"chosen":"claude","principal":"dev","fallback":true,"instead_of":"codex","spend":"paid"}`})
	must(err)
	_, err = f.Observe(factory.OpWouldRefuse, x.Leased, map[string]string{"rule": "gate"}, false)
	must(err)
	_, err = f.Observe(factory.OpWouldRefuse, x.Leased, map[string]string{"harness": "claude", "rule": "outside"}, false)
	must(err)

	_, err = f.RecordUnavailable(x.Done, "", factory.Unavailable{Agent: "codex", Cause: kernel.CauseQuota,
		Reset: now.Add(time.Hour).Format(time.RFC3339), Role: "judge"}, kernel.Unavailability{})
	must(err)
	_, err = f.RecordUnavailable(x.Cancelled, "", factory.Unavailable{Agent: "gemini", Cause: kernel.CauseQuota,
		Reset: now.Add(-2 * time.Hour).Format(time.RFC3339), Role: "judge"}, kernel.Unavailability{})
	must(err)
	_, err = f.RecordUnavailable(x.Cancelled, "", factory.Unavailable{Agent: "mistral", Cause: kernel.CauseRateLimit,
		Reset: now.Add(-time.Hour).Format(time.RFC3339), Role: "judge"}, kernel.Unavailability{})
	must(err)
	_, err = f.RecordRecovered(x.Done, "", factory.Recovered{Agent: "gemini"})
	must(err)
	must(f.RecordEscape("bob", factory.Escape{Scope: "item:" + x.Active, Reason: "open", Until: now.Add(time.Hour).Format(time.RFC3339)}))
	must(f.RecordEscape("bob", factory.Escape{Scope: "item:" + x.Leased, Reason: "closed", Until: now.Add(-time.Minute).Format(time.RFC3339)}))
	x.Now = now
	return x
}

func Snapshot(t testing.TB, x Fixture) (full, reduced *factory.State) {
	t.Helper()
	s, err := x.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s, Replica(t, s)
}

func Replica(t testing.TB, s *factory.State) *factory.State {
	t.Helper()
	path := filepath.Join(t.TempDir(), replicadb.File)
	held := factory.Reduce(factory.Resealed(s, factory.SealVersion))
	if _, err := replicadb.Create(path, replicadb.Meta{Hub: s.HubID, URL: "https://hub.example", Principal: "bob", Protocol: 2, Checked: time.Now()}, held); err != nil {
		t.Fatal(err)
	}
	db, err := replicadb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, loaded, err := db.Load()
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

const gateDigest = "sha256:0000000000000000000000000000000000000000000000000000000000000000"

func Extend(t testing.TB, x *Fixture) {
	t.Helper()
	f := x.Factory
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	snap := func() *factory.State {
		t.Helper()
		s, err := f.Snapshot()
		must(err)
		return s
	}
	check := func(id, result, rev, base string) {
		t.Helper()
		s := snap()
		must(f.RecordChecks(s, id, []factory.CheckResult{{Gate: "unit", Kind: "check", Mode: kernel.Enforce, Result: result,
			Revision: rev, Base: base, Policy: s.Policy.Revision, GateDigest: gateDigest, Command: "test", Output: gateDigest}}))
	}
	r, err := f.Ask("bob", factory.AskFile{Kind: "decision", Policy: "paid-service", Question: "Pay for the lookup?", Why: "spend",
		Options: []factory.AndonOption{{ID: "pay", Label: "Pay", Consequence: "USD 40"}, {ID: "stop", Label: "Stop", Consequence: "unmet"}}})
	must(err)
	x.Request = r.ID

	present := func(title string) (string, uint64) {
		t.Helper()
		r, err := f.NewStory("bob", factory.StoryFile{Title: title, Workflow: "checked", Category: "feature", Tags: []string{"checked"}, Body: "## Intent\nc\n"})
		must(err)
		_, err = f.ConfirmStory("bob", r.ID)
		must(err)
		it, err := f.Claim("dev", factory.Claim{Item: r.ID})
		must(err)
		n := it.Lease.Epoch
		must(f.RecordWorktree("dev", r.ID, n, "story/"+r.ID, revA))
		must(f.Push("dev", r.ID, n, "", revD))
		must(f.PushConfirmed("dev", r.ID, n, revD))
		_, err = f.Present("dev", r.ID, n, revD)
		must(err)
		must(f.AdvanceUngated(snap(), r.ID))
		return r.ID, n
	}
	x.Presented, _ = present("presented")
	x.Returned, _ = present("returned")
	check(x.Returned, "reject", revD, revA)
	it, err := f.Claim("dev", factory.Claim{Item: x.Returned})
	must(err)
	x.ReturnedEpoch = it.Lease.Epoch
	must(f.RecordLaunch(x.Returned, x.ReturnedEpoch, factory.Run{Session: "s-returned", Launcher: "process"},
		map[string]string{"agent": "gemini", "session": "s-returned"}))
	_, err = f.Lapse(x.Returned, x.ReturnedEpoch, factory.LapseEnded, 3, nil)
	must(err)

	carried, _ := present("carried")
	check(carried, "pass", revD, revA)
	x.Carried = []string{carried}
	c, err := f.OpenTrain("m1", "probe", "self", factory.TrainStep{Step: factory.StepSelect, Stories: x.Carried})
	must(err)
	x.Candidate = c.ID
	must(f.RecordTrain("m1", c.ID, c.Lease.Epoch, factory.TrainStep{Step: factory.StepMerged, Base: revA, Revision: revE, Stories: x.Carried}))
	must(f.Release("m1", c.ID, c.Lease.Epoch))
	check(c.ID, "reject", revE, revA)
}
