package host

import (
	"cmp"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestThePageNamesEveryKeyAndEveryVariable(t *testing.T) {
	page := testutil.SubstratePage(t)
	var machines struct {
		MaxStories any `toml:"max_stories"`
		Type       any `toml:"machine_type"`
		Machines   map[string]Named
	}
	var remotes struct{ Remotes map[string]Rented }
	var agents struct{ Agents map[string]Agent }
	var tools struct{ Tools map[string]Tool }
	names := slices.Concat(testutil.Keys(Config{}), testutil.Keys(machines), testutil.Keys(remotes), testutil.Keys(agents), testutil.Keys(tools))
	for _, known := range []string{"machine.pressure", "machine.load", "machine_type", "machines.NAME.machine_type", "people.NAME", "secrets.NAME.command", "machines.NAME.labels", "remotes.NAME.labels", "remotes.NAME.script_time", "agents.NAME.sign_in", "repositories.NAME.url", "tools.NAME.version", "tools.NAME.url", "tools.NAME.sha256", "tools.NAME.bin", "tools.NAME.check"} {
		if !slices.Contains(names, known) {
			t.Errorf("%s is not among the keys that were found: %v", known, names)
		}
	}
	given := regexp.MustCompile(`"(SATELLE[A-Z_]*)=|moveEnv\+"([A-Z]+)=`)
	for _, file := range []string{"runner.go", "../engine/run.go"} {
		found := given.FindAllStringSubmatch(read(t, ".", file), -1)
		if len(found) < 10 {
			t.Fatalf("%s gives a script only %v", file, found)
		}
		for _, m := range found {
			if m[2] != "" {
				m[1] = "SATELLE_MOVE_" + m[2]
			}
			names = append(names, m[1])
		}
	}
	for _, m := range regexp.MustCompile(`"(SATELLE[A-Z_]*)=`).FindAllStringSubmatch(read(t, ".", "remotes.go"), -1) {
		names = append(names, m[1])
	}
	if missing := testutil.Undocumented(page, names); len(missing) != 0 {
		t.Errorf("the page does not name %v", missing)
	}
	for section, of := range map[string]any{configFile: Config{}, machinesFile: machines, remotesFile: remotes, agentsFile: agents, toolsFile: tools} {
		keys := testutil.Keys(of)
		named := testutil.Documented(page, section)
		if gone := testutil.Without(named, keys); len(named) != len(keys) || len(gone) != 0 {
			t.Errorf("the section on %s names %d keys of %d, and of these the program does not have %v", section, len(named), len(keys), gone)
		}
	}
}

func TestThePageNamesEveryRunningSettingAndNoOther(t *testing.T) {
	var keys []string
	for _, k := range engine.RunningKeys {
		keys = append(keys, k.Name)
	}
	if named := testutil.Documented(testutil.SubstratePage(t), "Running settings"); !slices.Equal(named, keys) {
		t.Errorf("the page names the settings %q, and the program has %q", named, keys)
	}
}

func TestThePageNamesEveryKeyOfAStoryFileAndNoOther(t *testing.T) {
	var keys []string
	for _, field := range reflect.VisibleFields(reflect.TypeFor[Story]()) {
		keys = append(keys, cmp.Or(field.Tag.Get("toml"), strings.ToLower(field.Name)))
	}
	file := filepath.Join(t.TempDir(), "story.toml")
	for _, key := range keys {
		value := `"x"`
		if key == "tags" {
			value = `["x"]`
		}
		write(t, file, key+" = "+value+"\n")
		if err := decode(file, new(Story)); err != nil {
			t.Errorf("a story file does not take %s: %v", key, err)
		}
	}
	const section = "A story file"
	if named := testutil.Documented(testutil.SubstratePage(t), section); !slices.Equal(named, keys) {
		t.Errorf("the page names the keys %q, and a story file has %q", named, keys)
	}
	sample := "\n## " + section + "\n\n| Key | What it says |\n|---|---|\n| `title` | One. |\n| `colour` | Two. |\n\n| Variable | Three |\n|---|---|\n| `four` | Four. |\n\n## Next\n"
	if gone := testutil.Without(testutil.Documented(sample, section), keys); !slices.Equal(gone, []string{"colour"}) {
		t.Errorf("a key that a story file does not have is not reported: %q", gone)
	}
}

func TestTheExampleOfAnApprovalWorksAsThePageSays(t *testing.T) {
	_, example, _ := strings.Cut(testutil.SubstratePage(t), "\n## An approval on a GitHub pull request\n")
	blocks := regexp.MustCompile("(?s)```[a-z]+\n(.*?)```").FindAllStringSubmatch(example, -1)
	if len(blocks) != 4 {
		t.Fatalf("the example has %d parts", len(blocks))
	}
	root := t.TempDir()
	at := func(name string) string { return filepath.Join(root, folder, name) }
	write(t, at(configFile), "name = \"trial\"\n[machine]\n"+blocks[0][1])
	write(t, at("workflows/one.toml"), "name = \"one\"\nstart = \"code\"\n[steps.code]\ncommand = \"gh-token\"\npass = \"approval\"\n[steps.done]\nend = true\n"+blocks[1][1])
	write(t, at("scripts/gh-token"), "#!/bin/sh\necho token\n")
	write(t, at("scripts/pr-ask"), blocks[2][1])
	write(t, at("scripts/pr-answer"), blocks[3][1])
	for _, name := range []string{"gh-token", "pr-ask", "pr-answer"} {
		must(t, os.Chmod(at("scripts/"+name), 0o755))
	}
	if notes, err := Check(root); err != nil || len(notes) != 0 {
		t.Fatalf("%v %v", notes, err)
	}

	stage := t.TempDir()
	origin, work := filepath.Join(stage, "origin"), filepath.Join(stage, "work")
	must(t, os.Mkdir(work, 0o755))
	git(t, stage, "init", "--quiet", "--bare", origin)
	git(t, work, "init", "--quiet")
	git(t, work, "commit", "--quiet", "--allow-empty", "-m", "Start")
	git(t, work, "remote", "add", "origin", origin)
	revision := git(t, work, "rev-parse", "HEAD")
	write(t, filepath.Join(stage, "bin/gh"), `#!/bin/sh
[ ! -e "$HUB/down" ] || exit 1
case "$1 $2" in
"pr list") cat "$HUB/open" 2> /dev/null || true ;;
"pr create") echo "$*" >> "$HUB/created"; echo 7 > "$HUB/open" ;;
"api --paginate") [ "$3" = "repos/{owner}/{repo}/pulls/7/reviews" ] && cat "$HUB/reviews" 2> /dev/null || true ;;
*) exit 1 ;;
esac
`)
	must(t, os.Chmod(filepath.Join(stage, "bin/gh"), 0o755))
	run := func(script string, want int, said string) {
		t.Helper()
		cmd := exec.Command(at("scripts/" + script))
		cmd.Dir = work
		cmd.Env = append(os.Environ(), "PATH="+filepath.Join(stage, "bin")+":"+os.Getenv("PATH"), "HUB="+stage, "SATELLE_REVISION="+revision,
			"SATELLE_BRANCH=satelle/sto_1", "SATELLE_BASE=main", "SATELLE_TITLE=A story", "SATELLE_STORY=story.txt")
		out, _ := cmd.CombinedOutput()
		if got := cmd.ProcessState.ExitCode(); got != want || !strings.Contains(string(out), said) {
			t.Fatalf("%s ended with %d and not %d, and said %s", script, got, want, out)
		}
	}
	run("pr-ask", 0, "")
	run("pr-ask", 0, "")
	if got := git(t, origin, "rev-parse", "refs/heads/satelle/sto_1"); got != revision {
		t.Fatalf("the branch holds %s", got)
	}
	if got := read(t, stage, "created"); strings.Count(got, "\n") != 1 || !strings.Contains(got, "--base main --head satelle/sto_1 --title A story") {
		t.Fatalf("opened: %s", got)
	}
	run("pr-answer", 75, "nobody has reviewed pull request 7 yet")
	write(t, filepath.Join(stage, "reviews"), "APPROVED\nCHANGES_REQUESTED\n")
	run("pr-answer", 1, "changes are requested on pull request 7")
	write(t, filepath.Join(stage, "reviews"), "CHANGES_REQUESTED\nAPPROVED\n")
	run("pr-answer", 0, "pull request 7 is approved")
	write(t, filepath.Join(stage, "down"), "")
	run("pr-answer", 75, "")
	run("pr-ask", 75, "")
	must(t, os.Remove(filepath.Join(stage, "down")))
	write(t, filepath.Join(stage, "open"), "")
	run("pr-answer", 1, "the pull request is not open")
}

func TestTheExampleOfAStoryThatAppliesWorksAsThePageSays(t *testing.T) {
	t.Parallel()
	_, section, _ := strings.Cut(testutil.SubstratePage(t), "\n## Only a story applies the substrate\n")
	section, _, _ = strings.Cut(section, "\n## ")
	blocks := regexp.MustCompile("(?s)```[a-z]+\n(.*?)```").FindAllStringSubmatch(section, -1)
	if len(blocks) != 5 {
		t.Fatalf("the example has %d parts", len(blocks))
	}
	root := t.TempDir()
	at := func(name string) string { return filepath.Join(root, folder, name) }
	write(t, at(configFile), "name = \"trial\"\n[machine]\n"+blocks[0][1])
	write(t, at("workflows/substrate.toml"), blocks[1][1])
	write(t, at(agentsFile), "[agents.coder]\nprogram = \"claude\"\nmodel = \"one\"\nfamily = \"claude\"\nlimit = \"1h\"\n[agents.reviewer]\nprogram = \"grok\"\nmodel = \"two\"\nfamily = \"grok\"\nlimit = \"1h\"\n")
	for _, name := range []string{"substrate", "substrate-review"} {
		write(t, at("skills/"+name+".md"), name+"\n")
	}
	for name, text := range map[string]string{"refresh": blocks[2][1], "land": blocks[3][1], "apply": blocks[4][1], "gh-token": "#!/bin/sh\n", "pr-ask": "#!/bin/sh\n", "pr-answer": "#!/bin/sh\n"} {
		write(t, at("scripts/"+name), text)
		must(t, os.Chmod(at("scripts/"+name), 0o755))
	}
	if notes, err := Check(root); err != nil || len(notes) != 0 {
		t.Fatalf("AC8: %v %v", notes, err)
	}

	stage := t.TempDir()
	origin, work, other := filepath.Join(stage, "origin"), filepath.Join(stage, "work"), filepath.Join(stage, "other")
	git(t, stage, "init", "--quiet", "--bare", origin)
	git(t, stage, "clone", "--quiet", origin, other)
	commit := func(dir, name string) string {
		write(t, filepath.Join(dir, name), name+"\n")
		git(t, dir, "add", "--all")
		git(t, dir, "commit", "--quiet", "-m", name)
		return git(t, dir, "rev-parse", "HEAD")
	}
	commit(other, "start")
	git(t, other, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	git(t, stage, "clone", "--quiet", origin, work)
	run := func(script string, want int, said string) {
		t.Helper()
		cmd := exec.Command(at("scripts/" + script))
		cmd.Dir = work
		cmd.Env = append(os.Environ(), "SATELLE=/bin/echo", "SATELLE_BASE=main", "SATELLE_REVISION="+git(t, work, "rev-parse", "HEAD"))
		out, _ := cmd.CombinedOutput()
		if got := cmd.ProcessState.ExitCode(); got != want || !strings.Contains(string(out), said) {
			t.Fatalf("AC8: %s ended with %d and not %d, and said %s", script, got, want, out)
		}
	}
	landed := func() string { return git(t, origin, "rev-parse", "refs/heads/main") }
	mine := commit(work, "mine")
	theirs := commit(other, "theirs")
	git(t, other, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	run("land", 1, "main has moved on")
	if landed() != theirs {
		t.Fatal("AC8: land pushed over what others landed")
	}
	run("refresh", 0, "")
	run("land", 0, "")
	head := git(t, work, "rev-parse", "HEAD")
	if landed() != head || head == mine {
		t.Fatalf("AC8: %s is landed and not %s", landed(), head)
	}
	run("land", 0, "is already on main")
	run("apply", 0, "apply")
	write(t, filepath.Join(work, "mine"), "one\n")
	commit(work, "again")
	git(t, other, "pull", "--quiet", "--no-rebase", "origin", "main")
	write(t, filepath.Join(other, "mine"), "two\n")
	commit(other, "against")
	git(t, other, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	run("refresh", 75, "main does not merge into the story")
	if left := git(t, work, "status", "--porcelain"); left != "" {
		t.Errorf("AC8: refresh leaves %s", left)
	}
	must(t, os.Rename(origin, origin+".gone"))
	run("refresh", 75, "")
	run("land", 75, "")
}

func machinesPage(t *testing.T) string { return read(t, "../docs", "MACHINES.md") }

func blocksOf(page, language string) (blocks []string) {
	for _, m := range regexp.MustCompile("(?ms)^( *)```"+language+"\n(.*?)^ *```").FindAllStringSubmatch(page, -1) {
		blocks = append(blocks, strings.ReplaceAll("\n"+m[2], "\n"+m[1], "\n")[1:])
	}
	return blocks
}

func settingsNamed(page string) (names []string) {
	setting := regexp.MustCompile(`^(?:max_stories|machine_type|(?:machine|machines|parallel|remotes|steps|gates|agents|tools|repositories)\.[a-z_.A-Z]+)$`)
	named := regexp.MustCompile(`^(machines|remotes|steps|gates|agents|tools|repositories)\.[^.]+`)
	var said []string
	for _, block := range blocksOf(page, "sh") {
		for _, line := range regexp.MustCompile(`(?m)^satelle setting .*$`).FindAllString(block, -1) {
			for _, m := range regexp.MustCompile(` ([a-z][^ =]*)=`).FindAllStringSubmatch(line, -1) {
				said = append(said, m[1])
			}
		}
	}
	prose := regexp.MustCompile("(?ms)^ *```.*?^ *```").ReplaceAllString(page, "")
	for _, m := range regexp.MustCompile("`([^`]+)`").FindAllStringSubmatch(prose, -1) {
		said = append(said, m[1])
	}
	for _, name := range said {
		if setting.MatchString(name) && !strings.HasSuffix(name, ".toml") {
			names = append(names, named.ReplaceAllString(name, "$1.NAME"))
		}
	}
	return names
}

func TestThePageOnMachinesNamesOnlySettingsThatExist(t *testing.T) {
	substrate := testutil.SubstratePage(t)
	var known []string
	for _, section := range []string{configFile, machinesFile, remotesFile, agentsFile, toolsFile, "The workflow files"} {
		known = append(known, testutil.Documented(substrate, section)...)
	}
	known = slices.DeleteFunc(known, func(key string) bool {
		return strings.Contains(substrate, "\n| `"+key+"` | Taken over once") || strings.Contains(substrate, "\n| `"+key+"` | Without effect")
	})
	for _, key := range engine.RunningKeys {
		known = append(known, key.Name)
	}
	unknown := func(page string) []string {
		return slices.DeleteFunc(settingsNamed(page), func(name string) bool {
			return slices.ContainsFunc(known, func(key string) bool { return key == name || strings.HasPrefix(key, name+".") })
		})
	}
	page := machinesPage(t)
	named := settingsNamed(page)
	for _, name := range []string{"max_stories", "machine_type", "parallel.limit", "remotes.NAME.limit", "steps.NAME.labels", "gates.NAME.limit"} {
		if !slices.Contains(named, name) {
			t.Errorf("%s is not among the settings that were found: %q", name, named)
		}
	}
	if gone := unknown(page); len(gone) != 0 {
		t.Errorf("the page names %q, which cannot be set", gone)
	}
	sample := "Set `machine.colour`, `machine.items` or `machines.nuc.dynamic`.\n\n```sh\nsatelle setting remotes.box.paint=1 machine_type=dedicated \"x\"\n```\n"
	if gone := unknown(sample); !slices.Equal(gone, []string{"remotes.NAME.paint", "machine.colour", "machine.items", "machines.NAME.dynamic"}) {
		t.Errorf("of a page with four settings that cannot be set, these are reported: %q", gone)
	}

	own := filepath.Join(t.TempDir(), "machine.toml")
	write(t, own, blocksOf(page, "toml")[0])
	var limits ownLimits
	if err := decode(own, &limits); err != nil || limits.Items < 1 || limits.Load == nil {
		t.Errorf("the example of machine.toml gives %+v: %v", limits, err)
	}
}

func TestTheExampleOfARemoteOverSSHStartsOneWorkerAndEndsIt(t *testing.T) {
	page := machinesPage(t)
	_, example, _ := strings.Cut(page, "\n## What a remote is\n")
	tables, scripts := blocksOf(example, "toml"), blocksOf(example, "sh")
	if len(tables) != 1 || len(scripts) != 4 {
		t.Fatalf("the example has %d tables and %d scripts", len(tables), len(scripts))
	}
	root := t.TempDir()
	at := func(name string) string { return filepath.Join(root, folder, name) }
	write(t, at(configFile), "name = \"trial\"\n")
	write(t, at(remotesFile), tables[0])
	write(t, at("workflows/one.toml"), "name = \"one\"\nstart = \"build\"\n[steps.build]\ncommand = \"build\"\nlabels = [\"heavy\"]\npass = \"done\"\n[steps.done]\nend = true\n")
	for name, text := range map[string]string{"build": "#!/bin/sh\n", "box-start": scripts[0], "box-check": scripts[1], "box-stop": scripts[2]} {
		write(t, at("scripts/"+name), text)
		must(t, os.Chmod(at("scripts/"+name), 0o755))
	}
	if notes, err := Check(root); err != nil || len(notes) != 0 {
		t.Fatalf("%v %v", notes, err)
	}

	stage := t.TempDir()
	box, bin := filepath.Join(stage, "box"), filepath.Join(stage, "bin")
	must(t, os.Mkdir(box, 0o755))
	write(t, filepath.Join(bin, "ssh"), `#!/bin/sh
[ ! -e "$STAGE/down" ] || exit 255
[ "$1" = box ] || exit 1
echo "$2" >> "$STAGE/asked"
cd "$STAGE/box"
unset SATELLE_AGENT_SIGNIN_PASS SATELLE_REMOTE SATELLE_SERVER SATELLE_FACTORY_URL
HOME=$STAGE/box exec sh -c "$2"
`)
	write(t, filepath.Join(bin, "satelle"), `#!/bin/sh
read -r pass
{ echo "$*"; env; } > "$STAGE/given"
echo "$pass" >> "$STAGE/passes"
exec sleep 600
`)
	for _, name := range []string{"ssh", "satelle"} {
		must(t, os.Chmod(filepath.Join(bin, name), 0o755))
	}
	run := func(script string, want int) {
		t.Helper()
		cmd := exec.Command(at("scripts/" + script))
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "STAGE="+stage, "SATELLE_REMOTE=rem1", "SATELLE_SERVER=https://satelle.example",
			"SATELLE_FACTORY_URL=https://git.example.com/team/factory.git")
		if script == "box-start" {
			cmd.Env = append(cmd.Env, "SATELLE_AGENT_SIGNIN_PASS=pass-of-rem1")
		}
		out, _ := cmd.CombinedOutput()
		if got := cmd.ProcessState.ExitCode(); got != want {
			t.Fatalf("%s ended with %d and not %d, and said %s", script, got, want, out)
		}
	}
	worker := filepath.Join(box, "satelle/rem1")
	t.Cleanup(func() {
		if data, err := os.ReadFile(filepath.Join(worker, "pid")); err == nil {
			_ = exec.Command("kill", "-9", strings.TrimSpace(string(data))).Run()
		}
	})

	run("box-stop", 0)
	run("box-check", 1)
	run("box-start", 0)
	passes := filepath.Join(stage, "passes")
	testutil.Await(t, "the worker has read its pass", func() bool {
		data, err := os.ReadFile(passes)
		return err == nil && strings.HasSuffix(string(data), "\n")
	}, func() string {
		data, _ := os.ReadFile(filepath.Join(worker, "log"))
		return string(data)
	})
	pid := read(t, worker, "pid")
	run("box-check", 0)
	run("box-start", 0)
	if again := read(t, worker, "pid"); again != pid || read(t, stage, "passes") != "pass-of-rem1\n" {
		t.Errorf("a second start made the worker %s beside %s", again, pid)
	}
	given := read(t, stage, "given")
	for _, want := range []string{"worker --start", "SATELLE_REMOTE=rem1", "SATELLE_SERVER=https://satelle.example", "SATELLE_FACTORY_URL=https://git.example.com/team/factory.git", "SATELLE_FACTORY=" + filepath.Join(worker, "factory")} {
		if !strings.Contains("\n"+given, "\n"+want+"\n") {
			t.Errorf("the worker was not given %s:\n%s", want, given)
		}
	}
	if strings.Contains(given+read(t, stage, "asked"), "pass-of-rem1") {
		t.Error("the pass is in an argument or in the environment of the worker")
	}

	write(t, filepath.Join(stage, "down"), "")
	run("box-check", 75)
	run("box-stop", 75)
	must(t, os.Remove(filepath.Join(stage, "down")))
	run("box-check", 0)
	run("box-stop", 0)
	if exec.Command("kill", "-0", strings.TrimSpace(pid)).Run() == nil {
		t.Errorf("the worker %s still runs after its stop", pid)
	}
	if _, err := os.Stat(worker); !os.IsNotExist(err) {
		t.Errorf("the folder of the worker is still there: %v", err)
	}
	run("box-check", 1)
	run("box-stop", 0)
}
