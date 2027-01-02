package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/docs"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestInitWritesTwoFilesAndLeavesNoWorkflow(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	dir := filepath.Join(w.stage, "fresh")
	w.must(os.Mkdir(dir, 0o755))
	w.factory = dir
	w.refused("run git init first", "init")
	w.git(dir, "init", "--quiet")
	w.ok("init")
	if got := w.git(dir, "status", "--porcelain", "--untracked-files=all", "--", ".satelle"); got != "?? .satelle/.gitignore\n?? .satelle/satelle.toml" {
		t.Fatalf("init wrote:\n%s", got)
	}
	w.refused("is already here", "init")
	w.refused("no commit to apply", "apply")
	w.commit(dir, "Start")
	w.refused("workflow", "apply")
	w.write(filepath.Join(w.stage, "s.toml"), "title = \"a story\"\ntext = \"some text\"\n")
	w.refused("nothing is applied yet", "story", "new", filepath.Join(w.stage, "s.toml"))
	w.refused("nothing is applied yet", "status")
	if got := w.ok("story", "ls"); got != "" {
		t.Fatalf("there are stories: %s", got)
	}
	w.write(w.path("workflows/small.toml"), "name = \"small\"\nstart = \"first\"\n[steps.first]\nperson = \"owner\"\npass = \"last\"\n[steps.last]\nend = true\n[[workflows.rule]]\nworkflow = \"small\"\n")
	w.commit(dir, "A workflow")
	w.ok("apply")
	if s := w.status(); s.Stories.Max != engine.Dynamic {
		t.Errorf("without a number of its own the machine has max_stories %d", s.Stories.Max)
	}
}

const withoutWords = "note: gate editor: it asks editor and has no question, yes and no: satelle status shows the text of the change instead\n" +
	"note: gate owner: it asks owner and has no question, yes and no: satelle status shows the text of the change instead\n"

const withoutFor = "note: delivery.toml: workflow delivery, step blocked is parked and has no for: a story there is listed under Actions as waiting for a person. for can be person, orchestrator or hold\n" +
	"note: release.toml: workflow release, step blocked is parked and has no for: a story there is listed under Actions as waiting for a person. for can be person, orchestrator or hold\n" +
	"note: substrate.toml: workflow substrate, step blocked is parked and has no for: a story there is listed under Actions as waiting for a person. for can be person, orchestrator or hold\n"

const withoutSkill = "note: satelle.toml: session.skill is not set, so the brief has no words of the factory\n"

func lacksHooks(dir, program, file string, hooks ...string) (notes string) {
	for _, hook := range hooks {
		notes += "note: " + filepath.Join(dir, file) + ": the hook " + hook + " of " + program + " is missing: satelle install hooks, run in that checkout, puts it there\n"
	}
	return notes
}

func withoutHooks(dir string) string {
	return lacksHooks(dir, "agy", ".agents/hooks.json", "brief", "owns") + lacksHooks(dir, "claude", ".claude/settings.json", "brief", "owns", "stop") + withoutSkill
}

func withoutAnyHook(dir string) string {
	return strings.TrimSuffix(withoutHooks(dir), withoutSkill) + lacksHooks(dir, "grok", ".grok/hooks/satelle.json", "owns") +
		lacksHooks(dir, "pi", ".pi/extensions/satelle-owns.ts", "owns") + lacksHooks(dir, "pi", piFile, "brief") + withoutSkill
}

func TestCheckJudgesTheFolderAsItIsAndChangesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	before := w.ok("log")
	w.env = append(w.env, "CLAUDECODE=1", "SATELLE_ITEM=sto_1", "SATELLE_GATE=validate", "SATELLE_SESSION=s")
	if got := w.ok("check"); got != withoutWords+withoutFor+withoutAnyHook(w.factory)+w.factory+" can be applied" {
		t.Errorf("check says %q", got)
	}
	w.edit("workflows/factory.toml", "[gates.vet]", "[principles.simple]\ntext = \"Keep it simple.\"\n\n[gates.vet]")
	if got := w.ok("check"); got != withoutWords+"note: principle simple: no step or gate lists it\n"+withoutFor+withoutAnyHook(w.factory)+w.factory+" can be applied" {
		t.Errorf("with a principle that nothing lists check says %q", got)
	}
	w.edit("workflows/delivery.toml", "[steps.plan]", "[steps.plan]\nprinciples = [\"simpel\"]")
	w.refused(`workflow delivery, step plan names principle "simpel", which does not exist`, "check")
	w.edit("workflows/delivery.toml", "simpel", "simple")
	w.edit("workflows/delivery.toml", `command = "pr"`, `command = "gone"`)
	w.refused(`step pr names script "gone"`, "check")
	w.refused(`step pr names script "gone"`, "check", w.factory)
	w.refused("satelle.toml", "check", w.stage)
	w.refused("satelle COMMAND", "check", w.stage, w.stage)
	w.edit("workflows/delivery.toml", `command = "gone"`, `command = "pr"`)
	w.edit("workflows/delivery.toml", "park = true", "park = true\nfor = \"person\"")
	if got := w.ok("check"); !strings.Contains(got, "note: workflow delivery, step blocked: its items wait for a person and it has no answers: nobody can answer them on their page, and satelle move decides\n") || !strings.HasSuffix(got, w.factory+" can be applied") {
		t.Errorf("with a step that asks a person and has no answers check says %q", got)
	}
	if after := w.ok("log"); after != before {
		t.Errorf("check changed the ledger from\n%s\nto\n%s", before, after)
	}
}

func TestCheckFailsForAnOpenItemAndSaysWhenItCannotLook(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("A story", "a text")
	for _, name := range []string{"agents.toml", "workflows/delivery.toml", "workflows/substrate.toml"} {
		data, err := os.ReadFile(w.path(name))
		w.must(err)
		w.write(w.path(name), strings.NewReplacer(`agent = "coder"`, `agent = "builder"`, "[agents.coder]", "[agents.builder]").Replace(string(data)))
	}
	want := "satelle: " + id + " has not ended and still uses agent coder, which agents.toml no longer holds"
	before := w.ok("log")
	if out, err := w.run("check"); err == nil || out != withoutWords+withoutFor+withoutAnyHook(w.factory)+want {
		t.Errorf("AC1: check says %q, %v", out, err)
	}
	if after := w.ok("log"); after != before {
		t.Errorf("AC1: check changed the ledger to\n%s", after)
	}
	alone := filepath.Join(w.stage, "alone")
	w.must(os.Mkdir(alone, 0o755))
	w.must(exec.Command("cp", "-R", w.path(""), alone).Run())
	w.must(os.RemoveAll(filepath.Join(alone, ".satelle", "runtime")))
	if out := w.ok("check", alone); out != withoutWords+withoutFor+withoutAnyHook(alone)+"note: no ledger is here, so it was not checked whether an open item still uses what this change takes away\n"+alone+" can be applied" {
		t.Errorf("AC1: without a ledger check says %q", out)
	}
}

func TestTheProgramCarriesNoWorkflowSkillOrExampleButOnThePagesThatHelpPrints(t *testing.T) {
	t.Parallel()
	binary, err := os.ReadFile(program)
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"factory": page(t, "docs/FACTORY.md"), "start": docs.Start} {
		before, after, found := bytes.Cut(binary, []byte(text))
		if !found {
			t.Fatalf("the program does not hold the page that satelle help %s prints", name)
		}
		binary = slices.Concat(before, after)
	}
	for _, name := range []string{"release", "delivery", "article", "substrate"} {
		data, err := os.ReadFile("../../engine/testdata/factory/" + name + ".toml")
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(binary, data[:60]) {
			t.Errorf("the program holds the workflow %s", name)
		}
	}
	for _, shape := range []string{`\[steps\.[a-z]`, `\[gates\.[a-z]`, `\[queues\.[a-z]`, `\[\[route\]\]`, `\[\[workflows\.rule\]\]`, `\[agents\.[a-z]`} {
		if found := regexp.MustCompile(shape).Find(binary); found != nil {
			t.Errorf("the program holds %q, which is part of a workflow", found)
		}
	}
	out, err := exec.Command("go", "list", "-deps", "-f", `{{if .Module}}{{if eq .Module.Path "github.com/orbelle/satelle/v2"}}{{.ImportPath}} {{.EmbedFiles}}{{end}}{{end}}`, ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	const root = "github.com/orbelle/satelle/v2/"
	want := []string{"github.com/orbelle/satelle/v2 [docs/FACTORY.md]", root + "cloud []", root + "cloud/client []", root + "cloud/offers []", root + "cloud/query []", root + "cmd/satelle []", root + "docs [START.md]", root + "engine []", root + "host []", root + "host/placing []", root + "internal/whole []", root + "ledger []", root + "staff []"}
	got := strings.Split(strings.TrimSpace(string(out)), "\n")
	if slices.Sort(got); !slices.Equal(got, want) {
		t.Errorf("the program is built from %v, and what it embeds is in the brackets", got)
	}
}

func TestDoctorNamesEachFaultWithItsRepairAndChangesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.install()
	before := w.snapshot()
	var found []host.Finding
	w.json(&found, "doctor")
	for _, name := range []string{"git", "ledger", "applied", "satelle.toml", "agents.toml", "workflows", "repository child", "repository factory",
		"service", "agent coder in child", "agent planner in factory", "agent reviewer in child", "agent writer in factory"} {
		if !slices.ContainsFunc(found, func(f host.Finding) bool { return f.What == name && f.Works }) {
			t.Errorf("doctor does not say that %s works: %+v", name, found)
		}
	}
	if slices.ContainsFunc(found, func(f host.Finding) bool { return strings.HasPrefix(f.What, "tool") }) {
		t.Errorf("doctor names a tool of a factory without a list: %+v", found)
	}
	if after := w.snapshot(); after != before {
		t.Errorf("doctor changed the factory from\n%s\nto\n%s", before, after)
	}
}

func TestDoctorNamesTheHooksThatCheckNamesAndPassesUntilTheyAreInstalled(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.install()
	w.write(filepath.Join(w.factory, ".grok/hooks/satelle.json"), `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"satelle hook gate"}]}]}}`)
	same := func() (notes []string) {
		t.Helper()
		for line := range strings.Lines(w.ok("check")) {
			if strings.Contains(line, "install hooks") {
				notes = append(notes, strings.TrimSuffix(strings.TrimPrefix(line, "note: "), "\n"))
			}
		}
		var found []host.Finding
		w.json(&found, "doctor")
		var inJSON, inText []string
		for _, f := range found {
			if f.What == "hooks" {
				inJSON = append(inJSON, f.Note)
			}
		}
		for line := range strings.Lines(w.ok("doctor")) {
			if note, is := strings.CutPrefix(line, "ok     hooks: "); is {
				inText = append(inText, strings.TrimSpace(note))
			}
		}
		if !slices.Equal(inJSON, notes) || !slices.Equal(inText, notes) {
			t.Errorf("check names %q, and doctor %q with --json and %q without", notes, inJSON, inText)
		}
		return notes
	}
	if notes := same(); len(notes) != 9 {
		t.Errorf("before they are installed it names %q", notes)
	}
	w.ok("install", "hooks")
	if notes := same(); len(notes) != 0 {
		t.Errorf("after they were installed it names %q", notes)
	}
}

func (w *world) snapshot() string {
	w.t.Helper()
	files := w.git(w.stage, "hash-object", w.path("runtime/ledger.db"))
	out, err := exec.Command("sh", "-c", `cd "$1" && find factory child -type f ! -name 'ledger.db-*' ! -name 'state.db*' ! -name state.lock ! -path '*/runtime/remade/*' ! -path '*/runtime/left/*' -exec cksum {} + | sort -k3`, "sh", filepath.Dir(w.stage)).Output()
	w.must(err)
	return files + string(out)
}

func TestDoctorNamesABrokenRepositoryBranchAndAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.edit("satelle.toml", `path = "../child"`, `path = "../nowhere"`)
	w.edit("satelle.toml", "path = \".\"\nbranch = \"main\"", "path = \".\"\nbranch = \"trunk\"")
	w.commit(w.factory, "Break it")
	out, err := w.run("doctor")
	if err == nil || !strings.Contains(out, "fault  applied: the committed .satelle differs from what is applied") || !strings.Contains(out, "fix: satelle apply") {
		t.Fatalf("%v\n%s", err, out)
	}
	w.ok("apply")
	w.write(filepath.Join(w.stage, "bin/claude"), "#!/bin/sh\necho 'please sign in' >&2\nexit 1\n")
	w.must(os.Chmod(filepath.Join(w.stage, "bin/claude"), 0o755))
	for _, name := range []string{"systemctl", "loginctl", "launchctl", "defaults"} {
		real, err := filepath.Abs("testdata/bin/" + name)
		w.must(err)
		w.must(os.Symlink(real, filepath.Join(w.stage, "bin", name)))
	}
	w.env = append(w.env, "PATH="+filepath.Join(w.stage, "bin")+":"+testutil.SystemPath(), "GIT_CONFIG_GLOBAL=/dev/null")
	w.git(w.child, "branch", "other")
	out, _ = w.run("doctor")
	for _, text := range []string{"fault  repository child: ", "fix: git clone URL ", "fault  repository factory: it has no branch trunk", " branch trunk",
		"fault  git user.name: ", "git config --global user.name VALUE"} {
		if !strings.Contains(out, text) {
			t.Errorf("doctor does not say %q:\n%s", text, out)
		}
	}
	w.edit("satelle.toml", `path = "../nowhere"`, `path = "../child"`)
	w.git(w.factory, "-c", "user.name=x", "-c", "user.email=x@example.com", "commit", "--quiet", "-am", "Mend one")
	w.ok("apply")
	out, _ = w.run("doctor")
	for _, text := range []string{"fault  agent coder in child: failing: cannot: claude ended with exit status 1: please sign in\n       fix: claude auth login",
		"fault  agent reviewer in child: failing: grok is not on PATH\n       fix: curl -fsSL https://x.ai/cli/install.sh | bash"} {
		if !strings.Contains(out, text) {
			t.Errorf("doctor does not say %q:\n%s", text, out)
		}
	}
	w.must(os.WriteFile(w.path("runtime/ledger.db"), []byte("this is no ledger, and it is long enough to look at"), 0o644))
	os.Remove(w.path("runtime/ledger.db-wal"))
	if out, _ = w.run("doctor"); !strings.Contains(out, "fault  ledger: ") {
		t.Errorf("doctor does not see a broken ledger:\n%s", out)
	}
}

func TestEveryListIsAlsoJSONAndUnknownCommandsAreRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.install()
	id := w.story("Part one", part("one", "2", "2"))
	for _, args := range [][]string{{"story", "ls"}, {"story", "show", id}, {"status"}, {"log"}, {"log", id}, {"doctor"}} {
		cmd := w.command(append(args, "--json")...)
		out, err := cmd.Output()
		if err != nil || !json.Valid(out) {
			t.Errorf("%v: %v\n%s", args, err, out)
		}
	}
	for _, args := range [][]string{nil, {"story"}, {"story", "rm", id}, {"run"}, {"apply", "now"}, {"answer", id, "owner", "maybe", "so"}, {"answer", id, "owner", "yes"}, {"move", id}} {
		out, err := w.run(args...)
		if err == nil || !strings.Contains(out, "satelle COMMAND") {
			t.Errorf("%v was not refused: %s", args, out)
		}
	}
	if out := w.ok("status"); !strings.Contains(out, "serve is not running") || !strings.Contains(out, id) {
		t.Errorf("status does not say that nothing works:\n%s", out)
	}
	w.refused("no route", "move", id, "nowhere")
	file := filepath.Join(w.stage, "s.toml")
	w.write(file, "title = \"x\"\ncolour = \"red\"\n")
	w.refused("s.toml: unknown key colour", "story", "new", file)
	w.write(file, "title = \"x\"\nrepository = \"moon\"\n")
	w.refused(`repository "moon" is not in satelle.toml`, "story", "new", file)
	w.write(file, "text = \"x\"\n")
	w.refused("title is missing", "story", "new", file)
	if n := w.logsAll(); n == 0 {
		t.Error("the ledger of a story has no events")
	}
	w.grow(func(g *grown, _ *engine.Book) {
		evidence := "{\"Reason\":\"<a> & \u2028 \\\"said\\\" é\\nmore\"}"
		g.events = ledger.Append(g.events, ledger.Event{At: "2026-01-02T03:04:05Z", Actor: "satelle", ActorKind: ledger.KindSatelle, Operation: "host.checked", Evidence: evidence})
	})
	w.logsAll()
	w.must(os.RemoveAll(w.path("runtime")))
	if n := w.logsAll(); n != 0 {
		t.Errorf("the ledger without events has %d", n)
	}
}

func (w *world) logsAll() int {
	w.t.Helper()
	got, err := w.command("log", "--json").Output()
	w.must(err)
	store, err := host.OpenStore(w.path("runtime/ledger.db"))
	w.must(err)
	defer store.Close()
	events, err := store.Read(0)
	w.must(err)
	var want bytes.Buffer
	w.must(call{out: &want}.encode(entries(events)))
	if !bytes.Equal(got, want.Bytes()) {
		w.t.Errorf("log --json of %d events printed:\n%s\nand not:\n%s", len(events), got, want.Bytes())
	}
	got, err = w.command("log").Output()
	w.must(err)
	want.Reset()
	list := entries(events)
	call{out: &want}.entries(list, othersIn(list, nil))
	if !bytes.Equal(got, want.Bytes()) {
		w.t.Errorf("log of %d events printed:\n%s\nand not:\n%s", len(events), got, want.Bytes())
	}
	return len(events)
}

func TestShowAndLogOfAnUnknownItemSayThatThereIsNone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for _, args := range [][]string{{"story", "show", "sto_none"}, {"log", "sto_none"}} {
		w.refused("there is no item sto_none", args...)
		w.refused("there is no item sto_none", append(args, "--json")...)
	}
}

func TestOnlyOneServeRunsAndItStopsCleanlyInTheMiddleOfWork(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Part slow", part("slow", "2", "2")+"\npause 2")
	w.serve()
	w.until("an agent works", func() bool {
		s := w.status()
		return s.Serving && len(s.Runs) == 1 && s.Runs[0].What == "the work of the step"
	})
	w.refused("serve already runs", "serve")
	w.stop()
	if s := w.status(); len(s.Runs) != 0 || s.Serving {
		t.Fatalf("something still runs: %+v", s.Runs)
	}
	if n := len(w.entries(id, "lapsed")); n != 1 {
		t.Fatalf("%d attempts were given back", n)
	}
	if left, _ := filepath.Glob(w.path("runtime/running/*")); len(left) != 0 {
		t.Fatalf("these still run: %v", left)
	}
	w.serve()
	w.at("done", id)
	w.stop()
}

func TestTwoProcessesWriteAtOnceAndNoStoryIsLost(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	file := filepath.Join(w.stage, "s.toml")
	w.write(file, "title = \"a story\"\ntext = \"a text\"\n")
	var all sync.WaitGroup
	for range 12 {
		all.Go(func() {
			if out, err := w.run("story", "new", file); err != nil {
				t.Errorf("%v: %s", err, out)
			}
		})
	}
	all.Wait()
	if n := len(w.items()); n != 12 {
		t.Fatalf("there are %d stories of 12", n)
	}
}

func TestAReleaseSaysItsVersionCommitAndKindAnywhere(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	released, next := filepath.Join(dir, "released"), filepath.Join(dir, "next")
	for path, flags := range map[string]string{released: release.LDFlags("2.9.2", "0123abcd"), next: release.LDFlags("2.9.3", "4567cdef")} {
		if out, err := exec.Command("go", "build", "-ldflags", flags, "-o", path, ".").CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	for path, want := range map[string]string{released: "satelle 2.9.2 commit 0123abcd release\n", next: "satelle 2.9.3 commit 4567cdef release\n", program: "satelle dev dev\n"} {
		cmd := exec.Command(path, "version")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil || string(out) != want {
			t.Errorf("version says %q, %v, not %q", out, err, want)
		}
	}
	if out, err := exec.Command(released, "version", "--takes").Output(); err != nil || string(out) != "1 2\n" {
		t.Errorf("version --takes says %q, %v", out, err)
	}
	for _, args := range [][]string{{"version", "more"}, {"version", "--state", "more"}} {
		if err := exec.Command(released, args...).Run(); err == nil {
			t.Errorf("%q is not refused", args)
		}
	}
	w := newWorld(t)
	w.program = released
	w.ok("status")
	kept, says := w.keptForm(), w.ok("version", "--state")
	if kept == "" || kept != says {
		t.Errorf("state.db has the form %q, and version --state says %q", kept, says)
	}
	if w.program = program; w.ok("version", "--state") == says {
		t.Error("a build that is no release has the form of a release")
	}
	w.program = next
	if other := w.ok("version", "--state"); other != says {
		t.Errorf("a release with another version and commit has the form %q, and not %q", other, says)
	}
	made := func() int {
		lines, err := os.ReadDir(w.path("runtime/remade"))
		w.must(err)
		return len(lines)
	}
	before := made()
	w.ok("status")
	if after := made(); after != before {
		t.Errorf("the next release made the state again: %d lines say so, and before it %d", after, before)
	}
}

func TestAnAgentThatDoesAStepNeitherSignsTheMachineInNorOut(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.refused("https", "login", "http://server.example")
	w.refused("run satelle login URL", "logout")
	w.refused("satelle COMMAND", "login")
	w.env = append(w.env, "SATELLE_ITEM=sto_1", "SATELLE_SESSION=s")
	for _, args := range [][]string{{"login", "https://server.example"}, {"logout"}, {"join"}} {
		w.refused(args[0]+" is refused: this is an agent's session", args...)
	}
}
