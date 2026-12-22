package integration

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

var hostEnvironUnchanged = map[string]bool{"env_test.go TestMain": true}

var commandBuilders = map[string]bool{"env_test.go fixtureCommand": true, "env_test.go toolchainCommand": true}

func isCommandCall(n ast.Node, execNames map[string]bool) (*ast.CallExpr, bool) {
	call, ok := n.(*ast.CallExpr)
	if !ok {
		return nil, false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || (sel.Sel.Name != "Command" && sel.Sel.Name != "CommandContext") {
		return nil, false
	}
	id, ok := sel.X.(*ast.Ident)
	return call, ok && execNames[id.Name]
}

func withinOneFunction(body ast.Node, visit func(ast.Node)) {
	ast.Inspect(body, func(n ast.Node) bool {
		if n == nil {
			return false
		}
		visit(n)
		_, nested := n.(*ast.FuncLit)
		return !nested || n == body
	})
}

func commandsWithoutEnv(fset *token.FileSet, body ast.Node, execNames map[string]bool) []string {
	withEnv := map[string]bool{}
	withinOneFunction(body, func(n ast.Node) {
		if as, ok := n.(*ast.AssignStmt); ok {
			for _, lhs := range as.Lhs {
				if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "Env" {
					if id, ok := sel.X.(*ast.Ident); ok {
						withEnv[id.Name] = true
					}
				}
			}
		}
	})
	var bare []string
	assigned := map[*ast.CallExpr]bool{}
	withinOneFunction(body, func(n ast.Node) {
		if lit, ok := n.(*ast.FuncLit); ok && lit != body {
			bare = append(bare, commandsWithoutEnv(fset, lit.Body, execNames)...)
			return
		}
		if as, ok := n.(*ast.AssignStmt); ok && len(as.Lhs) == 1 && len(as.Rhs) == 1 {
			if call, ok := isCommandCall(as.Rhs[0], execNames); ok {
				assigned[call] = true
				if id, ok := as.Lhs[0].(*ast.Ident); ok && withEnv[id.Name] {
					return
				}
				bare = append(bare, position(fset, call.Pos()))
			}
		}
		if call, ok := isCommandCall(n, execNames); ok && !assigned[call] {
			bare = append(bare, position(fset, call.Pos()))
		}
	})
	return bare
}

func position(fset *token.FileSet, pos token.Pos) string {
	p := fset.Position(pos)
	return filepath.Base(p.Filename) + ":" + strconv.Itoa(p.Line)
}

func hostEnvironUses(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var uses []string
	for _, name := range files {
		file, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		packages := map[string]bool{}
		execNames := map[string]bool{}
		for _, imp := range file.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if p != "os" && p != "syscall" && p != "os/exec" {
				continue
			}
			local := path.Base(p)
			if imp.Name != nil {
				local = imp.Name.Name
			}
			if p == "os/exec" {
				execNames[local] = true
			} else {
				packages[local] = true
			}
		}
		for _, decl := range file.Decls {
			fn, isFunc := decl.(*ast.FuncDecl)
			if isFunc && fn.Body != nil && !(fn.Recv == nil && commandBuilders[filepath.Base(name)+" "+fn.Name.Name]) {
				uses = append(uses, commandsWithoutEnv(fset, fn.Body, execNames)...)
			}
			if isFunc && fn.Recv == nil && hostEnvironUnchanged[filepath.Base(name)+" "+fn.Name.Name] {
				continue
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Environ" {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); ok && packages[id.Name] {
					uses = append(uses, position(fset, sel.Pos()))
				}
				return true
			})
		}
	}
	return uses
}

func TestAC3TheEnvironCheckFailsOnACommandBuiltFromOrInheritingTheHostEnvironment(t *testing.T) {
	t.Parallel()
	dir := testutil.TempDir(t)
	writeFile(t, filepath.Join(dir, "run_test.go"), `package integration

import (
	"context"
	"os"
	run "os/exec"
	sys "syscall"
)

func start(bin string) {
	cmd := run.Command(bin)
	cmd.Env = append(os.Environ(), "HOME=/x")
	other := run.Command(bin)
	other.Env = sys.Environ()
	_, _ = cmd, other
}

func TestMain() {
	_ = os.Environ
}

func inherits(bin string) {
	bare := run.Command(bin)
	_ = bare.Run()
	_ = run.CommandContext(context.Background(), bin).Run()
	built := run.Command(bin)
	built.Env = []string{"HOME=/x"}
	go func() {
		_ = run.Command(bin).Run()
		bare := run.Command(bin)
		_ = bare.Run()
	}()
	_ = built.Run()
}
`)
	writeFile(t, filepath.Join(dir, "env_test.go"), `package integration

import (
	"os"
	"os/exec"
)

func TestMain() {
	for range os.Environ() {
	}
}

func fixtureCommand(name string) *exec.Cmd {
	return exec.Command(name)
}
`)
	want := []string{"run_test.go:12", "run_test.go:14", "run_test.go:19", "run_test.go:23", "run_test.go:25", "run_test.go:29", "run_test.go:30"}
	if got := hostEnvironUses(t, dir); !slices.Equal(got, want) {
		t.Fatalf("the check found %v, want %v", got, want)
	}
}

func TestAC3NoCommandOfTheIntegrationPackageIsBuiltFromTheHostEnvironment(t *testing.T) {
	t.Parallel()
	if uses := hostEnvironUses(t, "."); len(uses) != 0 {
		t.Fatalf("a command is built from or inherits the host environment at %v: build it with fixtureCommand or commandEnv, or toolchainCommand for the Go toolchain", uses)
	}
}

func plantHost(t *testing.T) string {
	t.Helper()
	planted := filepath.Join(testutil.TempDir(t), "planted-host")
	home := filepath.Join(planted, "home")
	other := filepath.Join(planted, "factories", "other-factory")
	writeFile(t, filepath.Join(other, ".satelle", "satelle.toml"), "name = \"other\"\nmode = \"enforce\"\n")
	writeFile(t, filepath.Join(home, ".config", "satelle", "hubs.toml"),
		"[[hub]]\nresource = \"https://planted-host.invalid/v1\"\nprincipal = \"planted\"\nkind = \"person\"\naccess_token = \"planted-host-token\"\nexpires = 2099-01-01T00:00:00Z\n")
	writeFile(t, filepath.Join(home, ".config", "satelle", "service", "other.env"), "SATELLE_CONTROL="+other+"\n")
	writeFile(t, filepath.Join(home, ".config", "systemd", "user", "satelle-serve-other.service"),
		"[Service]\nWorkingDirectory="+other+"\nExecStart="+filepath.Join(other, "satelle")+" serve\n")
	writeFile(t, filepath.Join(home, ".satelle", "factories", "other", "config.toml"), "root = \""+other+"\"\n")
	writeFile(t, filepath.Join(home, ".claude", "settings.json"), "{\"env\":{\"SATELLE_CONTROL\":\""+other+"\"}}\n")
	for _, dir := range []string{"tmp", "run"} {
		if err := os.MkdirAll(filepath.Join(planted, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range map[string]string{
		"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config"), "XDG_STATE_HOME": filepath.Join(home, ".local", "state"),
		"XDG_DATA_HOME": filepath.Join(home, ".local", "share"), "XDG_CACHE_HOME": filepath.Join(home, ".cache"),
		"XDG_RUNTIME_DIR": filepath.Join(planted, "run"), "DBUS_SESSION_BUS_ADDRESS": "unix:path=" + filepath.Join(planted, "run", "bus"),
		"TMPDIR": filepath.Join(planted, "tmp"), "GOTMPDIR": filepath.Join(planted, "tmp"),
		"PLANTED_HOST_VARIABLE": planted,
	} {
		t.Setenv(k, v)
	}
	return planted
}

func plantSatelleVariables(t *testing.T, planted string) {
	t.Helper()
	other := filepath.Join(planted, "factories", "other-factory")
	for k, v := range map[string]string{
		"SATELLE_HOME": filepath.Join(planted, "home", ".satelle"), "SATELLE_CONTROL": other, "SATELLE_ITEM": "sto_deadbeef",
		"SATELLE_EPOCH": "7", "SATELLE_SESSION": "planted-host-session", "SATELLE_BIN": filepath.Join(other, "satelle"),
		"SATELLE_TOKEN_FILE": filepath.Join(other, "token"), "SATELLE_POLICY": other, "SATELLE_AGENT": "planted-host-agent",
		"SATELLE_HUB": "https://planted-host.invalid", "SATELLE_BASE": other,
	} {
		t.Setenv(k, v)
	}
}

func environOf(t *testing.T, out string) map[string]string {
	t.Helper()
	env := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("not an environment line: %q in\n%s", line, out)
		}
		env[k] = v
	}
	return env
}

func TestAC1EveryFixtureRunsItsCommandWithAnEnvironmentBuiltFromNothing(t *testing.T) {
	root := commandRoot(t)
	planted := plantHost(t)
	plantSatelleVariables(t, planted)
	raw, err := fixtureCommand(t, "env").Output()
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	env := environOf(t, out)
	isolated := []string{"PATH", "HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "TMPDIR", "GOTMPDIR"}
	want := slices.Sorted(slices.Values(slices.Concat(isolated, []string{testutil.ReapEnv},
		slices.Sorted(maps.Keys(fixtureIdentity)), slices.Sorted(maps.Keys(fixtureGitConfig)))))
	if got := slices.Sorted(maps.Keys(env)); !slices.Equal(got, want) {
		t.Errorf("AC1: fixtureCommand ran with %v, want exactly %v", got, want)
	}
	for _, k := range isolated[1:] {
		if !strings.HasPrefix(env[k], root+string(filepath.Separator)) {
			t.Errorf("AC1: fixtureCommand ran with %s=%s, outside the test's root %s", k, env[k], root)
		}
	}
	if strings.Contains(out, "planted-host") {
		t.Errorf("AC1: fixtureCommand ran with the host's environment:\n%s", out)
	}
}
