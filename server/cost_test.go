package server_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/ledgerpg"
	"github.com/orbelle/satelle/v2/server/metrics"
)

const costBudgetFile = "testdata/cost-budget.json"

const costWrittenSlack = 64

var recordCostBudget = flag.Bool("record-cost-budget", false, "write the measured cost of every hub route and command op to "+costBudgetFile)

type routeCost struct {
	Status     int    `json:"status"`
	Statements uint64 `json:"statements"`
	Written    uint64 `json:"written"`
}

type costBudget struct {
	About  string               `json:"about"`
	Routes map[string]routeCost `json:"routes"`
}

type costRun struct {
	*leaseEnv
	measured    map[string]routeCost
	quiet       uint64
	driverEpoch uint64
	epoch       uint64
	agent       string
}

type costGroup func(*costRun)

var costShapes []func(*kernel.Process)

func shapeCostProcess(shape func(*kernel.Process)) bool {
	costShapes = append(costShapes, shape)
	return true
}

var costProcess *kernel.Process

var costLateShapes []func(*kernel.Process)

func shapeLateCostProcess(shape func(*kernel.Process)) bool {
	costLateShapes = append(costLateShapes, shape)
	return true
}

var _ = shapeCostProcess(func(p *kernel.Process) {
	costProcess = p
	self := p.Members["self"]
	self.DefaultWorkflow = "delivery"
	p.Members["self"] = self
})

func leaseDatabase(t *testing.T) (string, []string) {
	t.Helper()
	u := pgtest.Schema(t)
	db, err := ledgerpg.Open(t.Context(), u, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f, err := factory.InitOwnedIn(db.Store(""), "test", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	f.Dir = t.TempDir()
	if err := f.AddPrincipal("bob", "carol", kernel.Principal{Person: true, Roles: []string{"reviewer"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "worker", kernel.Principal{Roles: []string{"worker"}}); err != nil {
		t.Fatal(err)
	}
	return u, leaseFactory(t, f, costShapes...)
}

func (r *costRun) send(method, path, bearer string, body []byte) (int, []byte) {
	r.t.Helper()
	req, err := http.NewRequest(method, r.ts.URL+path, bytes.NewReader(body))
	if err != nil {
		r.t.Fatal(err)
	}
	req.Header.Set("Satelle-Protocol", strconv.Itoa(hub.Protocol))
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp := r.do(req)
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, raw
}

func (r *costRun) cost(method, path, bearer string, body []byte) (int, []byte, routeCost) {
	r.t.Helper()
	req, _ := http.NewRequest(method, r.ts.URL+path, nil)
	route := metrics.Route(req)
	before := r.srv.Metrics.Cost(route)
	status, raw := r.send(method, path, bearer, body)
	waitFor(r.t, func() bool { return r.srv.Metrics.Cost(route).Requests > before.Requests })
	after := r.srv.Metrics.Cost(route)
	if after.Requests != before.Requests+1 {
		r.t.Fatalf("%s %s: %d requests on route %s, want 1", method, path, after.Requests-before.Requests, route)
	}
	return status, raw, routeCost{Status: status, Statements: after.Statements - before.Statements, Written: after.Written - before.Written}
}

func (r *costRun) settle() {
	r.t.Helper()
	for range 200 {
		if _, _, c := r.cost("GET", "/v1/whoami", r.person, nil); c.Statements <= r.quiet {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.t.Fatalf("the hub did not settle: GET /v1/whoami never came back to %d statements", r.quiet)
}

func (r *costRun) measure(name, method, path, bearer string, body []byte) (int, []byte) {
	r.t.Helper()
	if _, dup := r.measured[name]; dup {
		r.t.Fatalf("%s measured twice", name)
	}
	r.settle()
	status, raw, c := r.cost(method, path, bearer, body)
	r.measured[name] = c
	return status, raw
}

func (r *costRun) get(name, path, bearer string) int {
	r.t.Helper()
	status, _ := r.measure(name, "GET", path, bearer, nil)
	return status
}

func (r *costRun) command(bearer string, c hub.Command) (int, hub.Reply) {
	r.t.Helper()
	body, err := json.Marshal(c)
	if err != nil {
		r.t.Fatal(err)
	}
	status, raw := r.measure("POST /v1/command "+c.Op, "POST", "/v1/command", bearer, body)
	var rep hub.Reply
	_ = json.Unmarshal(raw, &rep)
	switch {
	case status != 200:
		r.t.Errorf("AC1: %s answered %d: %s", c.Op, status, rep.Error)
	case rep.Result != nil && rep.Result.Refused != nil:
		r.t.Errorf("AC1: %s was refused: %s", c.Op, rep.Result.Refused.Why)
	}
	return status, rep
}

func (r *costRun) setup(bearer string, c hub.Command) hub.Reply {
	r.t.Helper()
	status, rep := r.leaseEnv.command(bearer, c)
	if status != 200 {
		r.t.Fatalf("setup %s: %d %s", c.Op, status, rep.Error)
	}
	return rep
}

func (r *costRun) story(title string) string {
	r.t.Helper()
	return r.storyOn("delivery", title)
}

func (r *costRun) storyOn(workflow, title string) string {
	r.t.Helper()
	rep := r.setup(r.person, hub.Command{Op: "story.new", Story: &factory.StoryFile{Title: title, Workflow: workflow, Body: "## Intent\nA story the cost scenario drives."}})
	id := rep.Result.Item.ID
	r.setup(r.person, hub.Command{Op: factory.OpStoryConfirm, Item: id})
	return id
}

var costGroups = []costGroup{(*costRun).leaseOps, (*costRun).gateOps, (*costRun).driverOps, (*costRun).trainOps, (*costRun).storyOps, (*costRun).orchestratorOps}

func (r *costRun) applyProcess(proc kernel.Process, revision string) {
	r.t.Helper()
	if _, err := r.srv.Factory.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, revision, nil }); err != nil {
		r.t.Fatalf("policy apply %s: %v", revision, err)
	}
}

func (r *costRun) grantOf(principal string) string {
	r.t.Helper()
	status, raw := r.send("GET", "/v1/grants", r.person, nil)
	var rep hub.Reply
	if err := json.Unmarshal(raw, &rep); status != 200 || err != nil {
		r.t.Fatalf("list grants: %d %s", status, raw)
	}
	for _, g := range rep.Grants {
		if g.Principal == principal {
			return g.ID
		}
	}
	r.t.Fatalf("no grant of %s in %s", principal, raw)
	return ""
}

func measuredOnce(t *testing.T, m *metrics.Metrics, route string, act func() error) routeCost {
	t.Helper()
	before := m.Cost(route)
	err := act()
	waitFor(t, func() bool { return m.Cost(route).Requests > before.Requests })
	after := m.Cost(route)
	if after.Requests != before.Requests+1 {
		t.Fatalf("%d requests on route %s, want 1", after.Requests-before.Requests, route)
	}
	if err != nil {
		t.Errorf("AC1: %s: %v", route, err)
	}
	return routeCost{Status: statusOf(err), Statements: after.Statements - before.Statements, Written: after.Written - before.Written}
}

func seedHub(t *testing.T) (*env, string) {
	t.Helper()
	e := newEnv(t, emptyVolume(t), withDatabase(pgtest.Schema(t), func(c *server.Config) { c.LedgerAudit = "0" }))
	t.Cleanup(func() { e.srv.Close() })
	token, _ := blankHub(t, e)
	return e, token
}

func seedRouteCosts(t *testing.T) map[string]routeCost {
	t.Helper()
	out := map[string]routeCost{}
	e, token := seedHub(t)
	out["POST /v1/seed/replace-blank"] = measuredOnce(t, e.srv.Metrics, "POST /v1/seed", func() error {
		local, backup := localLedger(t)
		_, err := e.client(token).SeedWith(t.Context(), local, "bob", hub.SeedOptions{SignIn: true, ReplaceBlank: true, Backup: backup})
		return err
	})
	e, token = seedHub(t)
	strayStory(t, e, token)
	out["POST /v1/seed/replace-unseeded"] = measuredOnce(t, e.srv.Metrics, "POST /v1/seed", func() error {
		_, _, err := seedUnseeded(t, e, token)
		return err
	})
	return out
}

func runCostScenario(t *testing.T, adjust func(*costRun), groups []costGroup) *costRun {
	t.Helper()
	u, ids := leaseDatabase(t)
	e := newEnv(t, emptyVolume(t), withDatabase(u, func(c *server.Config) { c.LedgerAudit = "0" }))
	t.Cleanup(func() { e.srv.Close() })
	r := &costRun{leaseEnv: leaseEnvOn(t, e, ids), measured: map[string]routeCost{}}
	r.srv.Factory.EventClock = r.srv.Factory.Clock
	r.srv.Ledger.SetExpiryClock(r.srv.Factory.Clock)
	if adjust != nil {
		adjust(r)
	}
	r.quiet = ^uint64(0)
	for range 5 {
		_, _, c := r.cost("GET", "/v1/whoami", r.person, nil)
		r.quiet = min(r.quiet, c.Statements)
	}
	x, y := r.x, r.y

	r.get("GET /v1/hub", hub.InfoPath, "")
	r.get("GET /v1/hub (signed in)", hub.InfoPath, r.person)
	r.get("GET /v1/whoami", "/v1/whoami", r.person)
	r.get("GET /v1/snapshot", "/v1/snapshot", r.person)
	head, err := r.srv.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	r.get("GET /v1/items/{id}", fmt.Sprintf("%s%s?at=%d", hub.ItemsPath, x, head.Sequence), r.person)
	r.get("GET /v1/observations", hub.ObservationsPath, r.person)
	r.get("GET /v1/grants", "/v1/grants", r.person)
	r.get("GET /v1/info", server.InfoPath, "")
	r.get("GET /v1/members", "/v1/members", r.person)
	invite, _ := json.Marshal(hub.InviteRequest{Principal: "ada", Kind: "person", Roles: []string{"reviewer"}})
	status, raw := r.measure("POST /v1/invitations", "POST", "/v1/invitations", r.person, invite)
	var invited hub.Reply
	if err := json.Unmarshal(raw, &invited); status != 200 || err != nil || invited.Invitation == nil {
		t.Fatalf("invite ada: %d %s", status, raw)
	}
	if _, _, err := r.inviteLogin(ada, invited.Invitation.Code); err != nil {
		t.Fatalf("ada redeems the invitation: %v", err)
	}
	if status, raw := r.measure("DELETE /v1/members/{principal}", "DELETE", "/v1/members/ada", r.person, nil); status != 200 {
		t.Fatalf("remove ada: %d %s", status, raw)
	}
	r.measure("DELETE /v1/grants/{id}", "DELETE", "/v1/grants/"+r.grantOf("driver2"), r.person, nil)
	r.get("GET /v1/events", "/v1/events?after=0", r.person)
	r.get("GET /v1/events?wait", fmt.Sprintf("/v1/events?after=%d&wait=1s", head.Sequence), r.person)
	blob := []byte("the hub records every act as an event")
	sum := sha256.Sum256(blob)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	r.measure("PUT /v1/blobs/{digest}", "PUT", "/v1/blobs/"+digest, r.person, blob)
	r.get("GET /v1/blobs/{digest}", "/v1/blobs/"+digest, r.person)

	var rep hub.Reply
	status, rep = r.command(r.driver, hub.Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "nuc-driver", Version: "test"}})
	if status != 200 || rep.Result == nil || rep.Result.DriverLease == nil {
		t.Fatalf("driver.claim: %d %s", status, rep.Error)
	}
	driverEpoch := rep.Result.DriverLease.Epoch
	r.command(r.driver, hub.Command{Op: factory.OpDriverRenew, Epoch: driverEpoch, Driver: &factory.DriverClaim{Host: "nuc-driver", Version: "test"}})
	parallel := 20
	r.command(r.driver, hub.Command{Op: factory.OpDriverReport, Epoch: driverEpoch, Driver: &factory.DriverClaim{Host: "nuc-driver", Version: "test", Ready: true, MaxParallel: &parallel}})
	status, rep = r.command(r.driver, hub.Command{Op: factory.OpClaim, Item: x, For: "claude", DriverEpoch: driverEpoch})
	if status != 200 || rep.Result == nil || rep.Result.Item == nil || rep.Result.Item.Lease == nil {
		t.Fatalf("claim: %d %s", status, rep.Error)
	}
	epoch := rep.Result.Item.Lease.Epoch
	agent := r.mint("claude", x, epoch)
	r.get("GET /v1/snapshot (lease credential)", "/v1/snapshot", agent)
	r.get("GET /v1/items/{id} (lease credential)", fmt.Sprintf("%s%s?at=%d", hub.ItemsPath, x, head.Sequence), agent)
	r.command(agent, hub.Command{Op: factory.OpRenew, Item: x, Epoch: epoch})
	r.command(agent, hub.Command{Op: "lease.check", Item: x, Epoch: epoch})
	r.command(r.driver, hub.Command{Op: factory.OpWorktree, Item: x, Epoch: epoch, DriverEpoch: driverEpoch, Branch: "story/" + x, Revision: strings.Repeat("a", 40)})
	at := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	seen := func(id string) factory.Observation {
		return factory.Observation{ID: id, Op: factory.OpHookRun, Item: x, Epoch: epoch, At: at, Evidence: json.RawMessage(`{"hook":"pre_bash","command":"go test ./..."}`)}
	}
	r.command(agent, hub.Command{Op: "observe", Item: x, Epoch: epoch, Observation: &[]factory.Observation{seen("obs-1")}[0]})
	r.command(agent, hub.Command{Op: hub.OpObserveBatch, Item: x, Epoch: epoch, Observations: []factory.LateObservation{{Observation: seen("obs-2")}}})
	r.command(r.person, hub.Command{Op: "story.new", Story: &factory.StoryFile{Title: "measured", Body: "## Intent\nA story raised while the cost is measured."}})
	r.command(r.person, hub.Command{Op: factory.OpStoryTag, Item: y, Add: []string{"measured"}})
	r.command(r.person, hub.Command{Op: factory.OpPrioritySet, Tag: "measured", Level: "urgent"})
	r.command(r.person, hub.Command{Op: factory.OpPriorityClear, Tag: "measured"})
	r.command(r.person, hub.Command{Op: factory.OpPark, Item: y, Evidence: "parked while the cost is measured"})
	r.command(r.person, hub.Command{Op: factory.OpUnpark, Item: y, Evidence: "unparked while the cost is measured"})
	r.command(r.person, hub.Command{Op: "replica.diverged", Evidence: `{"local":{"hub":"hub_1","head":{"seq":7,"hash":"sha256:0"}},"remote":{"hub":"hub_1","head":{"seq":9,"hash":"sha256:1"}},"archive":"/var/lib/satelle/diverged-7","outbox":"sha256:2"}`})

	r.driverEpoch, r.epoch, r.agent = driverEpoch, epoch, agent
	for _, group := range groups {
		group(r)
	}
	r.command(r.driver, hub.Command{Op: factory.OpRelease, Item: x, Epoch: epoch, DriverEpoch: driverEpoch})
	r.command(r.driver, hub.Command{Op: factory.OpDriverRelease, Epoch: driverEpoch, Driver: &factory.DriverClaim{Host: "nuc-driver", Version: "test"}})
	settled, err := r.srv.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	seeded := hub.At(settled)
	r.command(r.person, hub.Command{Op: hub.OpHubRetire, Seeded: &seeded, Host: "nuc-restore"})
	return r
}

func loadCostBudget(t *testing.T) costBudget {
	t.Helper()
	raw, err := os.ReadFile(costBudgetFile)
	if err != nil {
		t.Fatalf("AC1: %v: record it with go test ./server -run '^TestAC1EveryHubRouteAndCommandOpStaysWithinItsPostgresBudget$' -record-cost-budget", err)
	}
	var b costBudget
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatalf("AC1: %s: %v", costBudgetFile, err)
	}
	return b
}

func overBudget(budget costBudget, measured map[string]routeCost) []string {
	var breaches []string
	names := slices.Sorted(func(yield func(string) bool) {
		for name := range measured {
			if !yield(name) {
				return
			}
		}
	})
	for _, name := range names {
		got := measured[name]
		want, ok := budget.Routes[name]
		switch {
		case !ok:
			breaches = append(breaches, fmt.Sprintf("%s has no budget (measured %d statements, %d bytes written)", name, got.Statements, got.Written))
		case got.Status != want.Status:
			breaches = append(breaches, fmt.Sprintf("%s answered %d, its budget was recorded answering %d", name, got.Status, want.Status))
		case got.Statements > want.Statements:
			breaches = append(breaches, fmt.Sprintf("%s sent %d Postgres statements, over its budget of %d", name, got.Statements, want.Statements))
		case got.Written > want.Written:
			breaches = append(breaches, fmt.Sprintf("%s wrote %d bytes, over its budget of %d", name, got.Written, want.Written))
		}
	}
	for name := range budget.Routes {
		if _, ok := measured[name]; !ok {
			breaches = append(breaches, fmt.Sprintf("%s has a budget but was not measured", name))
		}
	}
	sort.Strings(breaches)
	return breaches
}

func TestAC1EveryHubRouteAndCommandOpStaysWithinItsPostgresBudget(t *testing.T) {
	r := runCostScenario(t, nil, costGroups)
	maps.Copy(r.measured, seedRouteCosts(t))
	maps.Copy(r.measured, stationLandCost(t))
	for _, op := range hub.Accepted() {
		if _, ok := r.measured["POST /v1/command "+op]; !ok {
			t.Errorf("AC1: command op %s was not measured", op)
		}
	}
	if *recordCostBudget && !t.Failed() {
		b := costBudget{About: "The Postgres statements and the argument bytes of the INSERT, UPDATE, DELETE, MERGE and COPY statements of one request on each hub route and command op, from TestAC1EveryHubRouteAndCommandOpStaysWithinItsPostgresBudget on a hub whose ledger is in Postgres; status is the answer the scenario gets. written carries " + strconv.Itoa(costWrittenSlack) + " bytes over the recorded run, for timestamps whose trailing zeros are trimmed. Record it again with -record-cost-budget only when a story accepts a higher cost.", Routes: map[string]routeCost{}}
		for name, c := range r.measured {
			if c.Written > 0 {
				c.Written += costWrittenSlack
			}
			b.Routes[name] = c
		}
		out, err := json.MarshalIndent(b, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(costBudgetFile, append(out, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("recorded %d budgets in %s", len(b.Routes), costBudgetFile)
		return
	}
	for _, breach := range overBudget(loadCostBudget(t), r.measured) {
		t.Errorf("AC1: %s", breach)
	}
}

func TestAC4TheBudgetFailsWithTwoPointTwoPointOneNinetyFoursPerRequestExpiryRead(t *testing.T) {
	r := runCostScenario(t, func(r *costRun) {
		var reads atomic.Int64
		r.srv.Ledger.SetExpiryClock(func() time.Time { return time.Unix(0, 0).Add(time.Duration(reads.Add(1)) * time.Hour) })
	}, costGroups)
	breaches := overBudget(loadCostBudget(t), r.measured)
	var statements []string
	for _, b := range breaches {
		if strings.Contains(b, "Postgres statements, over its budget") {
			statements = append(statements, b)
		}
	}
	for _, b := range statements {
		t.Logf("AC4: %s", b)
	}
	if len(statements) == 0 {
		t.Fatalf("AC4: with the lease expiries read from Postgres on every request, as 2.2.194 did, no route went over its statement budget: %v", breaches)
	}
	for _, name := range []string{"GET /v1/snapshot (lease credential)", "POST /v1/command " + factory.OpClaim} {
		found := false
		for _, b := range statements {
			found = found || strings.HasPrefix(b, name+" sent ")
		}
		if !found {
			t.Errorf("AC4: %s did not go over its statement budget with the per-request expiry read: %v", name, statements)
		}
	}
}
