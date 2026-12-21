package hub

import (
	"bytes"
	"go/ast"
	"go/token"
	"go/types"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

var targetWords = []string{"station", "state", "to", "target", "next", "return", "route", "status", "stage"}

var notTransitions = map[string]string{
	`"story.new" Command.Story.State`:                                   "a bootstrap story recorded done by the owner: factory/intake.go, a person's act (SPEC 4.4)",
	`factory.OpStoryRevise Command.Story.State`:                         "intake refuses a revision naming a state: only story.new records a bootstrap story done",
	`factory.OpClaim Command.Station`:                                   "a claim filter: it selects among claimable items and moves nothing",
	`OpDispatchedRunState Act.State`:                                    "session.state: a process's lifecycle, not the item's state",
	`OpDispatchedLaunch Act.Run.State`:                                  "the launched session's lifecycle, not the item's state",
	`factory.OpPush Command.To`:                                         "the revision pushed, not a station",
	`factory.OpPushed Command.To`:                                       "the revision confirmed on the remote, not a station",
	`"push.diverged" Command.To`:                                        "the remote's revision, not a station",
	`OpDriverUpdated Act.Updated.To`:                                    "the build the driver updated to, not a station",
	`factory.OpStoryImport Command.Imports.Status`:                      "a 1.x story's recorded status, imported by the owner (story.import, a person's act, 17.4.7): history brought in, not a move the importer chooses",
	`OpImprovementFinding Act.Improvement.Reply.Proposal.Cost.Station`:  "the station a kaizen cost names, cited in the finding",
	`OpVerdict Act.Station`:                                             "the station the verdict concerns: the item must be at it, else the hub refuses",
	`OpDriverHold Act.Station`:                                          "the station the hold concerns: the item must be at it, else the hub refuses",
	`OpInfrastructureHold Act.Station`:                                  "the station the hold concerns: the item must be at it, else the hub refuses",
	`OpDriverWait Act.Station`:                                          "the station the wait concerns: the item must be at it, else the hub refuses",
	`OpDriverWaitQuota Act.Station`:                                     "the station the wait concerns: the item must be at it, else the hub refuses",
	`OpLaunchHold Act.Station`:                                          "the station the hold concerns: the item must be at it, else the hub refuses",
	`OpProbeUnavailable Act.Station`:                                    "the station an unavailable agent was probed for, recorded on the event",
	`OpLapseUnavailable Act.Station`:                                    "read only by the probe sharing its case; a lapse settles the lease's own station",
	`OpRecovered Act.Station`:                                           "the station a recovered agent was probed for, recorded on the event",
	`OpGateResults Act.Pre.Station`:                                     "the station the results were read at: the item must be at it, else the hub refuses",
	`OpGateAdvance Act.Pre.Station`:                                     "the station the item was read at: the item must be at it, else the hub refuses",
	`OpGateReviews Act.Pre.Station`:                                     "the station the reviews were read at: the item must be at it, else the hub refuses",
	`OpRebase Act.Pre.Station`:                                          "the station the rebase was read at: the item must be at it, else the hub refuses",
	`OpRebaseConflict Act.Pre.Station`:                                  "the station the rebase was read at: the item must be at it, else the hub refuses",
	`OpStationLand Act.Pre.Station`:                                     "the station the land was read at: the item must be at it, else the hub refuses",
	`OpStationLand Act.Land.Station`:                                    "the land station the item must be at, else the hub refuses",
	`OpReconcile Act.Pre.Station`:                                       "the station the item was read at: the item must be at it, else the hub refuses",
	`OpRebase Act.Rebase.Station`:                                       "the rebase station the item must be at, else the hub refuses",
	`OpRebaseConflict Act.Conflict.Station`:                             "the rebase station the item must be at, else the hub refuses",
	`OpReconcile Act.Reconcile.Station`:                                 "the station the item must be at, else the hub refuses",
	`OpReconcile Act.Reconcile.Prior.Workflows.Stations.Next`:           "a station's declared next in the earlier policy, checked against the applied record and compared",
	`OpReconcile Act.Reconcile.Prior.Workflows.Stations.Select.Station`: "a train's selection filter in the earlier policy, checked against the applied record and compared",
}

func commandMethods(t *testing.T) map[string]*ast.FuncDecl {
	t.Helper()
	out := map[string]*ast.FuncDecl{}
	for _, path := range []string{"protocol.go", "driver.go"} {
		for _, d := range parsed(t, path).Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv != nil && types.ExprString(fn.Recv.List[0].Type) == "Command" {
				out[fn.Name.Name] = fn
			}
		}
	}
	return out
}

func usedFields(node ast.Node, methods map[string]*ast.FuncDecl, seen map[string]bool, out map[string]bool) {
	ast.Inspect(node, func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.CallExpr:
			if sel, ok := e.Fun.(*ast.SelectorExpr); ok && types.ExprString(sel.X) == "c" {
				name := sel.Sel.Name
				if fn := methods[name]; fn != nil && name != "applyDriver" && name != "act" && !seen[name] {
					seen[name] = true
					usedFields(fn.Body, methods, seen, out)
				}
			}
		case *ast.SelectorExpr:
			switch types.ExprString(e.X) {
			case "c":
				out["Command."+e.Sel.Name] = true
			case "a":
				out["Act."+e.Sel.Name] = true
			}
		}
		return true
	})
}

func opsNamed(conds []ast.Expr) []string {
	var ops []string
	for _, cond := range conds {
		ast.Inspect(cond, func(n ast.Node) bool {
			if b, ok := n.(*ast.BinaryExpr); ok && b.Op == token.EQL && types.ExprString(b.X) == "c.Op" {
				ops = append(ops, types.ExprString(b.Y))
			}
			return true
		})
	}
	return ops
}

func operationFields(t *testing.T) map[string][]string {
	t.Helper()
	methods := commandMethods(t)
	out := map[string][]string{}
	add := func(ops []string, node ast.Node) {
		fields := map[string]bool{}
		usedFields(node, methods, map[string]bool{}, fields)
		for _, op := range ops {
			for f := range fields {
				if !slices.Contains(out[op], f) {
					out[op] = append(out[op], f)
				}
			}
		}
	}
	for _, name := range []string{"Apply", "applyDriver"} {
		fn := methods[name]
		if fn == nil {
			t.Fatalf("no Command.%s", name)
		}
		for _, stmt := range fn.Body.List {
			sw, ok := stmt.(*ast.SwitchStmt)
			if !ok || types.ExprString(sw.Tag) != "c.Op" {
				continue
			}
			for _, clause := range sw.Body.List {
				cc := clause.(*ast.CaseClause)
				var ops []string
				for _, e := range cc.List {
					ops = append(ops, types.ExprString(e))
				}
				for _, s := range cc.Body {
					inner, ok := s.(*ast.SwitchStmt)
					if !ok || inner.Tag != nil {
						add(ops, s)
						continue
					}
					for _, ic := range inner.Body.List {
						icc := ic.(*ast.CaseClause)
						named := opsNamed(icc.List)
						if len(named) == 0 {
							named = ops
						}
						for _, s := range icc.List {
							add(named, s)
						}
						for _, s := range icc.Body {
							add(named, s)
						}
					}
				}
				if len(ops) > 0 {
					for _, op := range ops {
						if _, ok := out[op]; !ok {
							out[op] = nil
						}
					}
				}
			}
		}
	}
	for _, d := range parsed(t, "server.go").Decls {
		ast.Inspect(d, func(n ast.Node) bool {
			if is, ok := n.(*ast.IfStmt); ok {
				if named := opsNamed([]ast.Expr{is.Cond}); len(named) > 0 {
					add(named, is.Body)
				}
			}
			return true
		})
	}
	return out
}

func constValues(t *testing.T) map[string]string {
	t.Helper()
	values, aliases := map[string]string{}, map[string]string{}
	for pkg, dir := range map[string]string{"": ".", "factory.": "../factory"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range files {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			for _, d := range parsed(t, path).Decls {
				g, ok := d.(*ast.GenDecl)
				if !ok || g.Tok != token.CONST {
					continue
				}
				for _, spec := range g.Specs {
					vs := spec.(*ast.ValueSpec)
					for i, name := range vs.Names {
						if i >= len(vs.Values) {
							continue
						}
						switch e := vs.Values[i].(type) {
						case *ast.BasicLit:
							if v, err := strconv.Unquote(e.Value); err == nil && e.Kind == token.STRING {
								values[pkg+name.Name] = v
							}
						case *ast.Ident:
							aliases[pkg+name.Name] = pkg + e.Name
						case *ast.SelectorExpr:
							aliases[pkg+name.Name] = types.ExprString(e)
						}
					}
				}
			}
		}
	}
	for name, target := range aliases {
		if v, ok := values[target]; ok {
			values[name] = v
		}
	}
	return values
}

func walkedOperations(t *testing.T, ops map[string][]string) map[string]bool {
	t.Helper()
	values := constValues(t)
	walked := map[string]bool{}
	for op := range ops {
		if v, err := strconv.Unquote(op); err == nil {
			walked[v] = true
		} else if v, ok := values[op]; ok {
			walked[v] = true
		} else {
			t.Fatalf("operation %s does not resolve to a name", op)
		}
	}
	return walked
}

func fieldType(path string) reflect.Type {
	root, name, _ := strings.Cut(path, ".")
	var t reflect.Type
	switch root {
	case "Command":
		t = reflect.TypeOf(Command{})
	case "Act":
		t = reflect.TypeOf(Act{})
	}
	if f, ok := t.FieldByName(name); ok {
		return f.Type
	}
	return nil
}

func targetFields(path string, t reflect.Type, depth int, visiting map[reflect.Type]bool, out *[]string) {
	for t != nil && (t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map) {
		t = t.Elem()
	}
	if t == nil || t.Kind() != reflect.Struct || depth > 8 || visiting[t] {
		return
	}
	visiting[t] = true
	defer delete(visiting, t)
	for i := range t.NumField() {
		f := t.Field(i)
		tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if !f.IsExported() || tag == "-" {
			continue
		}
		name := strings.ToLower(f.Name)
		if tag != "" {
			name = strings.ToLower(tag)
		}
		sub := path + "." + f.Name
		if f.Anonymous {
			sub = path
		}
		if slices.Contains(targetWords, name) || slices.Contains(targetWords, strings.ToLower(f.Name)) {
			*out = append(*out, sub)
		}
		targetFields(sub, f.Type, depth+1, visiting, out)
	}
}

func TestTransitionsAC6NoOperationTakesATargetStationOrStateForAnItem(t *testing.T) {
	ops := operationFields(t)
	walked := walkedOperations(t, ops)
	for _, op := range slices.Concat(Commands, DriverOps) {
		if !walked[op] {
			t.Errorf("AC6: operation %s is listed but its request fields were not walked", op)
		}
	}
	if !walked["policy.apply"] {
		t.Error("AC6: policy.apply, dispatched by the server, was not walked")
	}
	used := map[string]bool{}
	var found []string
	for op, fields := range ops {
		for _, field := range fields {
			var targets []string
			if root := strings.Count(field, "."); root == 1 {
				name := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(field, "Command."), "Act."))
				if slices.Contains(targetWords, name) {
					targets = append(targets, field)
				}
			}
			targetFields(field, fieldType(field), 0, map[reflect.Type]bool{}, &targets)
			for _, target := range targets {
				key := op + " " + target
				if _, ok := notTransitions[key]; ok {
					used[key] = true
					continue
				}
				found = append(found, key)
			}
		}
	}
	sort.Strings(found)
	for _, key := range found {
		t.Errorf("AC6: operation %s takes %s, which names a station or state", strings.Fields(key)[0], strings.Fields(key)[1])
	}
	for key := range notTransitions {
		if !used[key] {
			t.Errorf("AC6: %s is allowed (%s) but no operation reads it", key, notTransitions[key])
		}
	}
}

func TestTransitionsAC2AskFaultAndPresentNamingATargetAreRefusedAsMalformed(t *testing.T) {
	x := newDriverHub(t)
	before := x.item()
	ask := factory.AskFile{Kind: "decision", Policy: "paid-service", Question: "pay?", Item: x.id}
	for _, c := range []Command{
		{Op: "request.ask", Ask: &ask, To: "done"},
		{Op: "request.ask", Ask: &ask, Station: "done"},
		{Op: "fault.record", Item: x.id, Gate: "scope", To: "done"},
		{Op: "fault.record", Item: x.id, Gate: "scope", Act: &Act{State: "held"}},
		{Op: factory.OpPresent, Item: x.id, Epoch: 1, Revision: strings.Repeat("b", 40), Station: "done"},
		{Op: factory.OpReturn, Item: x.id, Evidence: "why", To: "code"},
		{Op: factory.OpResume, Item: x.id, Evidence: "why", To: "code"},
	} {
		status, _, err := x.send("b", c)
		if status != http.StatusBadRequest || err == nil || !strings.Contains(err.Error(), "carries no target") {
			t.Errorf("%s naming a target: %d %v", c.Op, status, err)
		}
		if _, err := c.Apply(*x.f, "bob"); err == nil || !strings.Contains(err.Error(), ErrMalformed.Error()) {
			t.Errorf("%s naming a target, applied directly: %v", c.Op, err)
		}
	}
	for _, body := range []string{
		`{"op":"fault.record","item":"` + x.id + `","gate":"scope","state":"done"}`,
		`{"op":"request.ask","ask":{"Kind":"decision","Policy":"paid-service","Question":"pay?","State":"done"}}`,
	} {
		req, err := http.NewRequest(http.MethodPost, x.srv.URL+"/v1/command", bytes.NewBufferString(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer b")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("a body naming a state: %d", resp.StatusCode)
		}
	}
	if !factory.SameItem(before, x.item()) {
		t.Fatalf("a refused command changed the item: %+v", x.item())
	}
}

func TestTransitionsAC5TheHubRefusesResultsReadAtAnotherStation(t *testing.T) {
	x := newDriverHub(t)
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"test": {Name: "test", Kind: "story", Prefix: "sto", Version: 2, Start: "code", Mode: kernel.Enforce,
		Stations: map[string]kernel.Station{
			"code": {Role: "developer", Agent: "agent", Worktree: true, Gates: []string{"scope"}, Failure: "code", Rounds: 2, Next: "done"},
			"done": {Terminal: true}}}}}
	proc.Name, proc.Members = "test", map[string]kernel.Member{"self": {Commands: map[string]string{"scope": "true"}}}
	proc.Gates = map[string]kernel.Gate{"scope": {Kind: "check", Command: "scope", Mode: kernel.Enforce}}
	policy := strings.Repeat("c", 40)
	if _, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, policy, nil }); err != nil {
		t.Fatal(err)
	}
	base, tip := strings.Repeat("d", 40), strings.Repeat("e", 40)
	it, err := x.f.Claim("driver", factory.Claim{Item: x.id, For: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	n := it.Lease.Epoch
	if err := x.f.RecordWorktree("driver", x.id, n, "story/"+x.id, base); err != nil {
		t.Fatal(err)
	}
	if err := x.f.Push("agent", x.id, n, "", tip); err != nil {
		t.Fatal(err)
	}
	if err := x.f.PushConfirmed("agent", x.id, n, tip); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Present("agent", x.id, n, tip); err != nil {
		t.Fatal(err)
	}
	s, err := x.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	digest, err := x.f.PutBlob([]byte("g"))
	if err != nil {
		t.Fatal(err)
	}
	output, err := x.f.PutBlob([]byte("o"))
	if err != nil {
		t.Fatal(err)
	}
	result := factory.CheckResult{Gate: "scope", Kind: "check", Mode: kernel.Enforce, Result: "pass", Revision: tip, Base: base, Policy: policy,
		GateDigest: digest, Output: output}
	elsewhere := factory.PreconditionOf(s, x.id)
	elsewhere.Station = "done"
	here := factory.PreconditionOf(s, x.id)
	before := x.item()
	for name, c := range map[string]Command{
		"another station": {Op: OpGateResults, Item: x.id, Epoch: n, Act: &Act{Results: []factory.CheckResult{result}, Pre: &elsewhere}},
		"no results":      {Op: OpGateResults, Item: x.id, Epoch: n, Act: &Act{Pre: &here}},
	} {
		if status, _, err := x.send("d", c); status != http.StatusConflict {
			t.Errorf("%s: %d %v", name, status, err)
		}
		if !factory.SameItem(before, x.item()) {
			t.Fatalf("%s changed the item: %+v", name, x.item())
		}
	}
	if status, _, err := x.send("d", Command{Op: OpGateResults, Item: x.id, Epoch: n, Act: &Act{Results: []factory.CheckResult{result}, Pre: &here}}); status != http.StatusOK {
		t.Fatalf("results read at the item's station: %d %v", status, err)
	}
	if st := x.item().Station; st != "done" {
		t.Fatalf("passing results left the item at %s", st)
	}
}
