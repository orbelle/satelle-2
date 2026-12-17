package factory

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

var writeRoots = []string{"Factory.update", "Factory.locked", "Factory.logReady", "createState", "createIn"}

func receiverType(fn *ast.FuncDecl) (string, string) {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return "", ""
	}
	field := fn.Recv.List[0]
	t := field.Type
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	id, ok := t.(*ast.Ident)
	if !ok {
		return "", ""
	}
	name := ""
	if len(field.Names) > 0 {
		name = field.Names[0].Name
	}
	return id.Name, name
}

func factoryWriteMethods(t *testing.T) []string {
	t.Helper()
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	calls := map[string]map[string]bool{}
	exported := map[string]bool{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			recvType, recv := receiverType(fn)
			key := fn.Name.Name
			if recvType != "" {
				key = recvType + "." + fn.Name.Name
			}
			if recvType == "Factory" && fn.Name.IsExported() {
				exported[key] = true
			}
			out := map[string]bool{}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch fun := call.Fun.(type) {
				case *ast.Ident:
					out[fun.Name] = true
				case *ast.SelectorExpr:
					if x, ok := fun.X.(*ast.Ident); ok && recv != "" && x.Name == recv {
						out[recvType+"."+fun.Sel.Name] = true
					}
				}
				return true
			})
			calls[key] = out
		}
	}
	writes := map[string]bool{}
	for _, root := range writeRoots {
		writes[root] = true
	}
	for changed := true; changed; {
		changed = false
		for fn, callees := range calls {
			if writes[fn] {
				continue
			}
			for callee := range callees {
				if writes[callee] {
					writes[fn], changed = true, true
					break
				}
			}
		}
	}
	var out []string
	for fn := range exported {
		if writes[fn] {
			out = append(out, strings.TrimPrefix(fn, "Factory."))
		}
	}
	slices.Sort(out)
	return out
}

func joinedCheckout(t *testing.T, how string) (*Factory, []byte) {
	t.Helper()
	dir := filepath.Join(testutil.TempDir(t), "runtime")
	f, err := InitOwned(dir, "app", Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ApplyPolicy("bob", "", source(process(), revA, nil)); err != nil {
		t.Fatal(err)
	}
	switch how {
	case "replica":
		if err := os.Mkdir(filepath.Join(dir, "replica"), 0700); err != nil {
			t.Fatal(err)
		}
	case "hub.local.toml":
		if err := os.WriteFile(filepath.Join(filepath.Dir(dir), "hub.local.toml"), []byte("Hub = 'https://hub.example'\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	return f, before
}

var (
	hex64     = strings.Repeat("ab", 32)
	commit    = strings.Repeat("c", 40)
	writeArgs = map[string][]any{
		"AcceptAdvisory":       {"bob", "X01@satelle.toml:flow", "known"},
		"AddPrincipal":         {"bob", "worker", kernel.Principal{Roles: []string{"developer"}}},
		"Answer":               {"bob", "req_00000000", "yes", ""},
		"ApplyFromStation":     {"bob", "sto_00000000", uint64(1), "", source(process(), revA, nil)},
		"Bind":                 {"sto_00000000", uint64(1), "session"},
		"ChangeToken":          {"bob", Token{ID: hex64, Principal: "bob"}, false},
		"Classify":             {"bob", uint64(1), "tp"},
		"ClassifyObservation":  {"bob", "obs", "fp"},
		"CloseStory":           {"bob", "sto_00000000", commit, "landed"},
		"NewStory":             {"bob", StoryFile{Title: "forged"}},
		"Observe":              {OpWouldRefuse, "sto_00000000", map[string]string{"why": "x"}, false},
		"RecordDone":           {"bob", "sto_00000000", commit},
		"RecordEscape":         {"bob", Escape{Scope: "all", Reason: "x", Until: "2099-01-01T00:00:00Z"}},
		"RecordFault":          {"bob", "sto_00000000", FaultReport{Gate: "unit"}},
		"RecordLanding":        {"bob", "sto_00000000", uint64(1), commit},
		"RecordRebase":         {(*State)(nil), "sto_00000000", Rebase{Revision: commit, Base: commit, Main: commit}},
		"RecordRebaseConflict": {(*State)(nil), "sto_00000000", RebaseConflict{Output: "sha256:" + hex64}},
		"RecordVerdict":        {"sto_00000000", "review", Verdict{Result: "wait"}},
		"RolledBack":           {"bob", Upgrade{To: hex64}},
		"Upgraded":             {"bob", Upgrade{To: hex64}},
	}
)

func callWrite(m reflect.Value, args []any) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	in := make([]reflect.Value, m.Type().NumIn())
	for i := range in {
		in[i] = reflect.Zero(m.Type().In(i))
		if i < len(args) {
			in[i] = reflect.ValueOf(args[i])
		}
	}
	out := m.Call(in)
	if len(out) == 0 {
		return errors.New("returns no error")
	}
	last := out[len(out)-1]
	if last.IsNil() {
		return nil
	}
	return last.Interface().(error)
}

func TestAC2JoinedReplicaRefusesEveryFactoryWrite(t *testing.T) {
	methods := factoryWriteMethods(t)
	if len(methods) < 50 || !slices.Contains(methods, "NewStory") || !slices.Contains(methods, "RecordChecks") || !slices.Contains(methods, "Present") {
		t.Fatalf("AC2: the write methods found in the source look incomplete: %v", methods)
	}
	for name := range writeArgs {
		if !slices.Contains(methods, name) {
			t.Errorf("AC2: %s is no longer a write method; drop its arguments", name)
		}
	}
	for _, how := range []string{"replica", "hub.local.toml"} {
		f, before := joinedCheckout(t, how)
		for _, name := range methods {
			m := reflect.ValueOf(f).MethodByName(name)
			if !m.IsValid() {
				t.Errorf("AC2: %s: no method %s", how, name)
				continue
			}
			if err := callWrite(m, writeArgs[name]); !errors.Is(err, ErrJoinedReplica) {
				t.Errorf("AC2: %s: %s on a joined checkout: %v, want ErrJoinedReplica", how, name, err)
			}
			after, err := os.ReadFile(filepath.Join(f.Dir, "state.json"))
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("AC2: %s: %s changed the local ledger: %v", how, name, err)
			}
		}
	}
}

func TestAC2JoinedReplicaRefusesANewLocalLedger(t *testing.T) {
	for _, how := range []string{"replica", "hub.local.toml"} {
		dir := filepath.Join(testutil.TempDir(t), "runtime")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if how == "replica" {
			if err := os.Mkdir(filepath.Join(dir, "replica"), 0700); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(filepath.Join(filepath.Dir(dir), "hub.local.toml"), []byte("Hub = 'https://hub.example'\n"), 0600); err != nil {
			t.Fatal(err)
		}
		creates := map[string]func() error{
			"Init":      func() error { _, err := Init(dir); return err },
			"InitOwned": func() error { _, err := InitOwned(dir, "app", Owner{Name: "bob"}); return err },
		}
		for name, create := range creates {
			if err := create(); !errors.Is(err, ErrJoinedReplica) {
				t.Errorf("AC2: %s: %s on a joined checkout: %v", how, name, err)
			}
			if _, err := os.Stat(filepath.Join(dir, "state.json")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("AC2: %s: %s wrote a local ledger beside the replica", how, name)
			}
		}
	}
}

func TestAC2UnjoinedLocalLedgerStillWrites(t *testing.T) {
	dir := filepath.Join(testutil.TempDir(t), "runtime")
	if err := os.WriteFile(filepath.Join(filepath.Dir(dir), "hub.local.toml"), []byte("Hub = ''\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := InitOwned(dir, "app", Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ApplyPolicy("bob", "", source(process(), revA, nil)); err != nil {
		t.Fatalf("AC2: a local hub with no hub named is its own hub: %v", err)
	}
}
