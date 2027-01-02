package offers_test

import (
	"encoding/json"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"hash/crc32"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/engine"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func recorded(t *testing.T) (fields map[string]json.RawMessage) {
	t.Helper()
	text, err := os.ReadFile("testdata/offer.json")
	must(t, err)
	must(t, json.Unmarshal(text, &fields))
	return fields
}

func with(t *testing.T, fields map[string]json.RawMessage) offers.Received {
	t.Helper()
	text, err := json.Marshal(fields)
	must(t, err)
	return offertest.Of(string(text))
}

func values(o offers.Offer) map[string]any {
	all := map[string]any{}
	for v, i := reflect.ValueOf(o), 0; i < v.NumField(); i++ {
		name, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("json"), ",")
		all[name] = v.Field(i).Interface()
	}
	return all
}

func onlyWithout(t *testing.T, what, field string, whole, now map[string]any) {
	t.Helper()
	for name, value := range now {
		switch {
		case name == field && !reflect.ValueOf(value).IsZero():
			t.Errorf("%s: %s is read as %+v", what, name, value)
		case name != field && !reflect.DeepEqual(value, whole[name]):
			t.Errorf("%s: %s is read as %+v, and not as %+v", what, name, value, whole[name])
		}
	}
}

func fill(t *testing.T, path string, v reflect.Value) {
	n := int64(crc32.ChecksumIEEE([]byte(path)) % 90000)
	switch v.Interface().(type) {
	case time.Time:
		v.Set(reflect.ValueOf(time.Date(2026, 12, 31, 10, 0, int(n), 0, time.UTC)))
		return
	case engine.Action:
		v.Set(reflect.ValueOf(engine.Action{Kind: engine.KindAgent, Workflow: path + ".Workflow", Step: path + ".Step", Visit: 1, Attempt: 2, Agent: path + ".Agent", Worker: path + ".Worker"}))
		return
	case engine.Result:
		v.Set(reflect.ValueOf(engine.Result{Gate: path + ".Gate", Part: 1, Visit: 2, Attempt: 3, Revision: path + ".Revision", Report: engine.Report{Verdict: engine.Passed, Reason: path + ".Reason"}}))
		return
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString(path)
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64:
		v.SetInt(n)
	case reflect.Uint64:
		v.SetUint(uint64(n))
	case reflect.Float64:
		v.SetFloat(float64(n) + 0.5)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(t, path, v.Elem())
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(t, path, v.Index(0))
	case reflect.Map:
		key, value := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fill(t, path+" key", key)
		fill(t, path, value)
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(key, value)
	case reflect.Struct:
		for i := range v.NumField() {
			if field := v.Type().Field(i); field.Tag.Get("json") != "-" {
				name := path + "." + field.Name
				if path == "" {
					name = field.Name
				}
				fill(t, name, v.Field(i))
			}
		}
	default:
		t.Fatalf("%s has the kind %s, which the test cannot fill", path, v.Kind())
	}
}

func TestAMachineSendsTheSameOfferAsBefore(t *testing.T) {
	t.Parallel()
	var o offers.Offer
	fill(t, "", reflect.ValueOf(&o).Elem())
	sent, err := offers.Write(o)
	must(t, err)
	var now map[string]any
	must(t, json.Unmarshal([]byte(offertest.Text(sent)), &now))
	before := recorded(t)
	for name, text := range before {
		var was any
		must(t, json.Unmarshal(text, &was))
		if !reflect.DeepEqual(now[name], was) {
			t.Errorf("%s is sent as %v, and was sent as %v", name, now[name], was)
		}
	}
	for name := range now {
		if before[name] == nil {
			t.Errorf("%s is sent, and was not before", name)
		}
	}
}

func TestAFieldThatIsNotThereLeavesTheOthers(t *testing.T) {
	t.Parallel()
	whole := values(with(t, recorded(t)).Said())
	for name, value := range whole {
		if reflect.ValueOf(value).IsZero() {
			t.Errorf("%s is not read", name)
		}
		fields := recorded(t)
		delete(fields, name)
		fields["weather"] = json.RawMessage(`{"rain":[1,2]}`)
		r := with(t, fields)
		onlyWithout(t, "without "+name, name, whole, values(r.Said()))
		if faults := r.Faults(); len(faults) != 0 {
			t.Errorf("without %s these are faults: %v", name, faults)
		}
	}
}

func TestAFieldThatCannotBeReadCostsOnlyItself(t *testing.T) {
	t.Parallel()
	whole := values(with(t, recorded(t)).Said())
	forms := map[reflect.Kind][]string{
		reflect.String: {`5`, `true`, `[]`, `{}`},
		reflect.Int:    {`"5"`, `1.5`, `true`, `[]`, `{}`},
		reflect.Uint64: {`"5"`, `1.5`, `-5`, `true`, `[]`, `{}`},
		reflect.Bool:   {`"true"`, `5`, `[]`, `{}`},
		reflect.Slice:  {`"a"`, `5`, `true`, `{}`, `["a",{"a":[]},5]`},
		reflect.Map:    {`"a"`, `5`, `true`, `[]`, `{"a":"b","c":{"d":5}}`},
		reflect.Struct: {`"a"`, `5`, `true`, `[]`},
	}
	for name, value := range whole {
		kind := reflect.TypeOf(value).Kind()
		if kind == reflect.Pointer {
			kind = reflect.Struct
		}
		for _, form := range forms[kind] {
			fields := recorded(t)
			fields[name] = json.RawMessage(form)
			r := with(t, fields)
			onlyWithout(t, name+" as "+form, name, whole, values(r.Said()))
			if faults := r.Faults(); len(faults) != 1 || faults[0].Field != name || faults[0].Err == nil {
				t.Errorf("with %s as %s the faults are %v", name, form, faults)
			}
		}
	}
	fields := recorded(t)
	fields["load"], fields["notes"], fields["pressed"] = json.RawMessage(`{"number":2,"most":"three"}`), json.RawMessage(`5`), json.RawMessage(`{}`)
	r := with(t, fields)
	if said := r.Said(); said.Load != nil || said.Notes != nil || said.Items != whole["items"] {
		t.Errorf("with three that cannot be read, load is %+v, notes are %+v and items are %d", said.Load, said.Notes, said.Items)
	}
	named := func(faults []offers.Fault) (names []string) {
		for _, f := range faults {
			names = append(names, f.Field)
		}
		return names
	}
	if all, work := named(r.Faults()), named(r.Unsure()); !slices.Equal(all, []string{"load", "notes", "pressed"}) || !slices.Equal(work, []string{"load"}) {
		t.Errorf("with three that cannot be read, %v are faults, and work rests on %v", all, work)
	}
	for text, want := range map[string]int{`[]`: 1, `"a"`: 1, `5`: 1, `null`: 0, `{}`: 0, ``: 0} {
		r := offertest.Of(text)
		if faults := r.Faults(); len(faults) != want || want == 1 && faults[0].Field != "" || !reflect.ValueOf(r.Said()).IsZero() {
			t.Errorf("%q is read as %+v with the faults %v", text, r.Said(), faults)
		}
	}
}

func TestAMachineThatStartsSendsWhatItLastSaid(t *testing.T) {
	t.Parallel()
	const runs = `{"version":"2","commit":"","build":""}`
	for last, want := range map[string]string{
		`{"items":2,"stops":true,"prepares":{"done":1,"all":2},"drains":["sto_1"],"notes":5,"weather":{"rain":9007199254740993}}`: `{"drains":["sto_2"],"items":2,"making":true,"notes":5,"runs":` + runs + `,"weather":{"rain":9007199254740993}}`,
		`null`: `{"drains":["sto_2"],"making":true,"runs":` + runs + `}`,
		`[]`:   `{"drains":["sto_2"],"making":true,"runs":` + runs + `}`,
		``:     `{"drains":["sto_2"],"making":true,"runs":` + runs + `}`,
	} {
		now, err := offertest.Of(last).Starting(&offers.Program{Version: "2"}, []string{"sto_2"})
		if text := offertest.Text(now); err != nil || text != want {
			t.Errorf("after %q a machine that starts sends %s %v, and not %s", last, text, err, want)
		}
	}
}

func TestAnOfferIsOnlyWrittenAndReadByItsModule(t *testing.T) {
	t.Parallel()
	received := reflect.TypeFor[offers.Received]()
	seen, found := map[reflect.Type]bool{}, 0
	var look func(path string, of reflect.Type)
	look = func(path string, of reflect.Type) {
		switch of.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map:
			look(path, of.Elem())
		case reflect.Struct:
			if seen[of] {
				return
			}
			seen[of] = true
			for i := range of.NumField() {
				field := of.Field(i)
				name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
				if name != "offer" {
					look(path+"."+field.Name, field.Type)
				} else if found++; field.Type != received {
					t.Errorf("%s.%s is a %s, which others can read and write", path, field.Name, field.Type)
				}
			}
		}
	}
	look("Beat", reflect.TypeFor[cloud.Beat]())
	look("Naming", reflect.TypeFor[cloud.Naming]())
	if found != 2 {
		t.Errorf("%d offers are seen in what a machine and the server send, and not 2", found)
	}
	for i := range received.NumField() {
		if field := received.Field(i); field.IsExported() {
			t.Errorf("%s of an offer is open to others", field.Name)
		}
	}
	gives := []string{"MarshalJSON", "Pressed"}
	for _, of := range []reflect.Type{received, reflect.PointerTo(received)} {
		for i := range of.NumMethod() {
			for n := range of.Method(i).Type.NumOut() {
				out := of.Method(i).Type.Out(n)
				text := out.Kind() == reflect.String || out.Kind() == reflect.Slice && out.Elem().Kind() == reflect.Uint8
				if text && !slices.Contains(gives, of.Method(i).Name) {
					t.Errorf("%s gives the text of an offer to others", of.Method(i).Name)
				}
			}
		}
	}
}

const module = "github.com/orbelle/satelle/v2/"

func holdsAnOffer(of types.Type, within ...types.Type) bool {
	if slices.Contains(within, of) {
		return false
	}
	within = append(slices.Clip(within), of)
	switch of := types.Unalias(of).(type) {
	case *types.Pointer:
		return holdsAnOffer(of.Elem(), within...)
	case *types.Slice:
		return holdsAnOffer(of.Elem(), within...)
	case *types.Array:
		return holdsAnOffer(of.Elem(), within...)
	case *types.Map:
		return holdsAnOffer(of.Elem(), within...)
	case *types.Named:
		if in := of.Obj().Pkg(); in != nil {
			switch in.Path() + "." + of.Obj().Name() {
			case module + "cloud/offers.Offer", module + "cloud/offers.Received":
				return true
			case module + "cloud.Host", module + "cloud.Beat":
				return false
			}
		}
		if is, ok := of.Underlying().(*types.Struct); ok {
			return holdsAnOffer(is, within...)
		}
	case *types.Struct:
		for field := range of.Fields() {
			if (field.Exported() || field.Embedded()) && holdsAnOffer(field.Type(), within...) {
				return true
			}
		}
	}
	return false
}

func takesAny(of types.Type) bool {
	is, ok := of.Underlying().(*types.Interface)
	return ok && is.Empty()
}

func handsOver(call *ast.CallExpr, info *types.Info) bool {
	takes, ok := types.Unalias(info.TypeOf(call.Fun)).Underlying().(*types.Signature)
	if !ok {
		return len(call.Args) == 1 && takesAny(info.TypeOf(call)) && holdsAnOffer(info.TypeOf(call.Args[0]))
	}
	for i, arg := range call.Args {
		last := takes.Params().Len() - 1
		if last < 0 {
			return false
		}
		param := takes.Params().At(min(i, last)).Type()
		if list, ok := param.(*types.Slice); ok && takes.Variadic() && i >= last && !call.Ellipsis.IsValid() {
			param = list.Elem()
		}
		if takesAny(param) && holdsAnOffer(info.TypeOf(arg)) {
			return true
		}
	}
	return false
}

func TestNoOtherCodeEncodesOrDecodesAnOffer(t *testing.T) {
	t.Parallel()
	carriers := map[string]int{
		"cloud/cloud.go Told":              1,
		"cloud/cloud.go list":              1,
		"cloud/store/prime.go beats":       1,
		"cloud/store/prime.go begin":       1,
		"cloud/store/prime.go eachServing": 1,
	}
	type listed struct {
		ImportPath, Dir, Export string
		GoFiles, Deps           []string
	}
	list := exec.Command("go", "list", "-export", "-deps", "-json=ImportPath,Dir,Export,GoFiles,Deps", module+"...")
	list.Stderr = os.Stderr
	out, err := list.Output()
	must(t, err)
	packages := map[string]listed{}
	for d := json.NewDecoder(strings.NewReader(string(out))); d.More(); {
		var p listed
		must(t, d.Decode(&p))
		packages[p.ImportPath] = p
	}
	files := token.NewFileSet()
	imports := importer.ForCompiler(files, "gc", func(path string) (io.ReadCloser, error) { return os.Open(packages[path].Export) })
	found := map[string][]string{}
	for path, p := range packages {
		if !slices.Contains(p.Deps, module+"cloud/offers") || path == module+"cloud/offers/offertest" {
			continue
		}
		var parsed []*ast.File
		entries, err := os.ReadDir(p.Dir)
		must(t, err)
		for _, entry := range entries {
			if !slices.Contains(p.GoFiles, entry.Name()) {
				continue
			}
			file, err := parser.ParseFile(files, filepath.Join(p.Dir, entry.Name()), nil, 0)
			must(t, err)
			parsed = append(parsed, file)
		}
		info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}, Defs: map[*ast.Ident]types.Object{}}
		_, err = (&types.Config{Importer: imports}).Check(path, files, parsed, info)
		must(t, err)
		for _, file := range parsed {
			for _, decl := range file.Decls {
				in := "outside a function"
				if f, ok := decl.(*ast.FuncDecl); ok {
					in = f.Name.Name
				}
				ast.Inspect(decl, func(n ast.Node) bool {
					hit := false
					switch n := n.(type) {
					case *ast.CallExpr:
						hit = handsOver(n, info)
					case *ast.SelectorExpr:
						hit = (n.Sel.Name == "MarshalJSON" || n.Sel.Name == "UnmarshalJSON") && holdsAnOffer(info.TypeOf(n.X))
					}
					if hit {
						at := files.Position(n.Pos())
						place := strings.TrimPrefix(path, module) + "/" + filepath.Base(at.Filename) + " " + in
						found[place] = append(found[place], at.String())
					}
					return true
				})
			}
		}
	}
	for _, place := range slices.Sorted(maps.Keys(found)) {
		if at := found[place]; len(at) != carriers[place] {
			t.Errorf("%s hands an offer to what can encode or decode it %d times, and may do so %d times: %v", place, len(at), carriers[place], at)
		}
	}
	for place := range carriers {
		if found[place] == nil {
			t.Errorf("%s no longer carries an offer", place)
		}
	}
}
