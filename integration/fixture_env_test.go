package integration

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

var hostEnvironUnchanged = map[string]bool{"env_test.go TestMain": true, "env_test.go clearSatelleEnv": true}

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
	f := newHostFixture(t)
	root := commandRoot(t)
	planted := plantHost(t)
	plantSatelleVariables(t, planted)
	envBin, err := exec.LookPath("env")
	if err != nil {
		t.Fatal(err)
	}
	isolated := []string{"PATH", "HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "TMPDIR", "GOTMPDIR"}
	fixture := slices.Concat([]string{gate.LockDirEnv, "GORACE", testutil.ReapEnv}, slices.Sorted(maps.Keys(fixtureIdentity)), slices.Sorted(maps.Keys(fixtureGitConfig)))
	c := &cli{t: t, bin: envBin, env: []string{gate.LockDirEnv + "=" + t.TempDir(), "SATELLE_ACTOR=named"}}
	f.bin = envBin
	byCommand := map[string]string{
		"fixtureCommand": func() string {
			out, err := fixtureCommand(t, envBin).Output()
			if err != nil {
				t.Fatal(err)
			}
			return string(out)
		}(),
		"cli.run":  c.run(root, true, ""),
		"cli.exec": func() string { _, out, _ := c.exec(root, "", []string{"NAMED_BY_THE_TEST=1"}); return out }(),
		"hostFixture.satelle": func() string {
			_, out := f.satelle(root)
			return out
		}(),
	}
	named := map[string][]string{
		"fixtureCommand":      nil,
		"cli.run":             {"SATELLE_ACTOR"},
		"cli.exec":            {"SATELLE_ACTOR", "NAMED_BY_THE_TEST"},
		"hostFixture.satelle": {"GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM", "DISPLAY", "WAYLAND_DISPLAY", "BROWSER", "SSH_AUTH_SOCK", "GIT_SSH_COMMAND", "GIT_ASKPASS", "SSH_ASKPASS", "TERM"},
	}
	for name, out := range byCommand {
		env := environOf(t, out)
		want := slices.Sorted(slices.Values(slices.Concat(isolated, fixture, named[name])))
		if got := slices.Sorted(maps.Keys(env)); !slices.Equal(got, want) {
			t.Errorf("AC1: %s ran with %v, want exactly %v", name, got, want)
		}
		for _, k := range isolated[1:] {
			if !strings.HasPrefix(env[k], root+string(filepath.Separator)) {
				t.Errorf("AC1: %s ran with %s=%s, outside the test's root %s", name, k, env[k], root)
			}
		}
		if strings.Contains(out, planted) || strings.Contains(out, "planted-host") {
			t.Errorf("AC1: %s ran with the host's environment:\n%s", name, out)
		}
	}
}

func TestAC2APlantedHostNamesNoPathOutsideTheTestsRoot(t *testing.T) {
	planted := plantHost(t)
	f := newHostFixture(t)
	f.substrateHost()
	checkout := f.freshHost("nuc")
	plantSatelleVariables(t, planted)
	f.env = append(f.env, "CLAUDECODE=1")
	outputs := map[string]string{"factory setup": f.expect(0, checkout, "factory", "setup")}
	report, err := json.Marshal(f.doctorJSON(checkout, 0))
	if err != nil {
		t.Fatal(err)
	}
	outputs["doctor --json"] = string(report)
	outputs["status"] = f.expect(0, checkout, "status")
	_, outputs["service status"] = f.satelle(checkout, "service", "status")
	c := &cli{t: t, bin: f.bin, env: []string{gate.LockDirEnv + "=" + filepath.Join(f.root, "slots")}}
	repo := filepath.Join(f.root, "blank")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	f.git(repo, "init", "-q", "-b", "main")
	outputs["init"] = c.expect(0, repo, "init")
	_, out, errOut := c.exec(repo, "", nil, "doctor")
	outputs["doctor"] = out + errOut
	for name, text := range outputs {
		if strings.Contains(text, planted) || strings.Contains(text, "planted-host") {
			t.Errorf("AC2: satelle %s names the planted host:\n%s", name, text)
		}
		for _, m := range absPath.FindAllStringSubmatch(text, -1) {
			if !strings.HasPrefix(m[1], f.root+"/") && m[1] != f.bin {
				t.Errorf("AC2: satelle %s names %q, outside the test's root %s:\n%s", name, m[1], f.root, text)
			}
		}
	}
}
