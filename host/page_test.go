package host_test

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
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestThePageNamesEveryKeyAndEveryVariable(t *testing.T) {
	page := testutil.SubstratePage(t)
	var machines struct {
		MaxStories any `toml:"max_stories"`
		HeavyGates any `toml:"heavy_gates"`
		Type       any `toml:"machine_type"`
		RunMemory  any `toml:"run_memory"`
		Machines   map[string]factory.Named
	}
	var agents struct{ Agents map[string]factory.Agent }
	var tools struct{ Tools map[string]factory.Tool }
	names := slices.Concat(testutil.Keys(factory.Config{}), testutil.Keys(machines), testutil.Keys(agents), testutil.Keys(tools))
	for _, known := range []string{"machine.pressure", "machine.load", "machine_type", "machines.NAME.machine_type", "people.NAME", "secrets.NAME.command", "machines.NAME.can_run", "agents.NAME.sign_in", "repositories.NAME.url", "tools.NAME.version", "tools.NAME.url", "tools.NAME.sha256", "tools.NAME.bin", "tools.NAME.check", "tools.NAME.secrets"} {
		if !slices.Contains(names, known) {
			t.Errorf("%s is not among the keys that were found: %v", known, names)
		}
	}
	given := regexp.MustCompile(`"(SATELLE[A-Z_]*)=|moveEnv\+"([A-Z]+)=`)
	for _, file := range []string{"work/runner.go", "../engine/run.go"} {
		found := given.FindAllStringSubmatch(hosttest.Read(t, ".", file), -1)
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
	if missing := testutil.Undocumented(page, names); len(missing) != 0 {
		t.Errorf("the page does not name %v", missing)
	}
	for section, of := range map[string]any{factory.ConfigFile: factory.Config{}, factory.MachinesFile: machines, factory.AgentsFile: agents, factory.ToolsFile: tools} {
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
	for _, field := range reflect.VisibleFields(reflect.TypeFor[factory.Story]()) {
		keys = append(keys, cmp.Or(field.Tag.Get("toml"), strings.ToLower(field.Name)))
	}
	file := filepath.Join(t.TempDir(), "story.toml")
	for _, key := range keys {
		value := `"x"`
		if key == "tags" {
			value = `["x"]`
		}
		hosttest.Write(t, file, key+" = "+value+"\n")
		if err := factory.Decode(file, new(factory.Story)); err != nil {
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
	at := func(name string) string { return filepath.Join(root, factory.Folder, name) }
	hosttest.Write(t, at(factory.ConfigFile), "name = \"trial\"\n[machine]\n"+blocks[0][1])
	hosttest.Write(t, at("workflows/one.toml"), "name = \"one\"\nstart = \"code\"\n[steps.code]\ncommand = \"gh-token\"\npass = \"approval\"\n[steps.done]\nend = true\n"+blocks[1][1])
	hosttest.Write(t, at("scripts/gh-token"), "#!/bin/sh\necho token\n")
	hosttest.Write(t, at("scripts/pr-ask"), blocks[2][1])
	hosttest.Write(t, at("scripts/pr-answer"), blocks[3][1])
	for _, name := range []string{"gh-token", "pr-ask", "pr-answer"} {
		hosttest.Must(t, os.Chmod(at("scripts/"+name), 0o755))
	}
	if notes, err := factory.Check(root); err != nil || len(notes) != 0 {
		t.Fatalf("%v %v", notes, err)
	}

	stage := t.TempDir()
	origin, work := filepath.Join(stage, "origin"), filepath.Join(stage, "work")
	hosttest.Must(t, os.Mkdir(work, 0o755))
	hosttest.Git(t, stage, "init", "--quiet", "--bare", origin)
	hosttest.Git(t, work, "init", "--quiet")
	hosttest.Git(t, work, "commit", "--quiet", "--allow-empty", "-m", "Start")
	hosttest.Git(t, work, "remote", "add", "origin", origin)
	revision := hosttest.Git(t, work, "rev-parse", "HEAD")
	hosttest.Write(t, filepath.Join(stage, "bin/gh"), `#!/bin/sh
[ ! -e "$HUB/down" ] || exit 1
case "$1 $2" in
"pr list") cat "$HUB/open" 2> /dev/null || true ;;
"pr create") echo "$*" >> "$HUB/created"; echo 7 > "$HUB/open" ;;
"api --paginate") [ "$3" = "repos/{owner}/{repo}/pulls/7/reviews" ] && cat "$HUB/reviews" 2> /dev/null || true ;;
*) exit 1 ;;
esac
`)
	hosttest.Must(t, os.Chmod(filepath.Join(stage, "bin/gh"), 0o755))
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
	if got := hosttest.Git(t, origin, "rev-parse", "refs/heads/satelle/sto_1"); got != revision {
		t.Fatalf("the branch holds %s", got)
	}
	if got := hosttest.Read(t, stage, "created"); strings.Count(got, "\n") != 1 || !strings.Contains(got, "--base main --head satelle/sto_1 --title A story") {
		t.Fatalf("opened: %s", got)
	}
	run("pr-answer", 75, "nobody has reviewed pull request 7 yet")
	hosttest.Write(t, filepath.Join(stage, "reviews"), "APPROVED\nCHANGES_REQUESTED\n")
	run("pr-answer", 1, "changes are requested on pull request 7")
	hosttest.Write(t, filepath.Join(stage, "reviews"), "CHANGES_REQUESTED\nAPPROVED\n")
	run("pr-answer", 0, "pull request 7 is approved")
	hosttest.Write(t, filepath.Join(stage, "down"), "")
	run("pr-answer", 75, "")
	run("pr-ask", 75, "")
	hosttest.Must(t, os.Remove(filepath.Join(stage, "down")))
	hosttest.Write(t, filepath.Join(stage, "open"), "")
	run("pr-answer", 1, "the pull request is not open")
}

func TestTheExampleOfAStoryThatAppliesWorksAsThePageSays(t *testing.T) {
	testutil.Beside(t)
	_, section, _ := strings.Cut(testutil.SubstratePage(t), "\n## Only a story applies the substrate\n")
	section, _, _ = strings.Cut(section, "\n## ")
	blocks := regexp.MustCompile("(?s)```[a-z]+\n(.*?)```").FindAllStringSubmatch(section, -1)
	if len(blocks) != 5 {
		t.Fatalf("the example has %d parts", len(blocks))
	}
	root := t.TempDir()
	at := func(name string) string { return filepath.Join(root, factory.Folder, name) }
	hosttest.Write(t, at(factory.ConfigFile), "name = \"trial\"\n[machine]\n"+blocks[0][1])
	hosttest.Write(t, at("workflows/substrate.toml"), blocks[1][1])
	hosttest.Write(t, at(factory.AgentsFile), "[agents.coder]\nprogram = \"claude\"\nmodel = \"one\"\nfamily = \"claude\"\nlimit = \"1h\"\n[agents.reviewer]\nprogram = \"grok\"\nmodel = \"two\"\nfamily = \"grok\"\nlimit = \"1h\"\n")
	for _, name := range []string{"substrate", "substrate-review"} {
		hosttest.Write(t, at("skills/"+name+".md"), name+"\n")
	}
	for name, text := range map[string]string{"refresh": blocks[2][1], "land": blocks[3][1], "apply": blocks[4][1], "gh-token": "#!/bin/sh\n", "pr-ask": "#!/bin/sh\n", "pr-answer": "#!/bin/sh\n"} {
		hosttest.Write(t, at("scripts/"+name), text)
		hosttest.Must(t, os.Chmod(at("scripts/"+name), 0o755))
	}
	if notes, err := factory.Check(root); err != nil || len(notes) != 0 {
		t.Fatalf("AC8: %v %v", notes, err)
	}

	stage := t.TempDir()
	origin, work, other := filepath.Join(stage, "origin"), filepath.Join(stage, "work"), filepath.Join(stage, "other")
	hosttest.Git(t, stage, "init", "--quiet", "--bare", origin)
	hosttest.Git(t, stage, "clone", "--quiet", origin, other)
	commit := func(dir, name string) string {
		hosttest.Write(t, filepath.Join(dir, name), name+"\n")
		hosttest.Git(t, dir, "add", "--all")
		hosttest.Git(t, dir, "commit", "--quiet", "-m", name)
		return hosttest.Git(t, dir, "rev-parse", "HEAD")
	}
	commit(other, "start")
	hosttest.Git(t, other, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	hosttest.Git(t, stage, "clone", "--quiet", origin, work)
	run := func(script string, want int, said string) {
		t.Helper()
		cmd := exec.Command(at("scripts/" + script))
		cmd.Dir = work
		cmd.Env = append(os.Environ(), "SATELLE=/bin/echo", "SATELLE_BASE=main", "SATELLE_REVISION="+hosttest.Git(t, work, "rev-parse", "HEAD"))
		out, _ := cmd.CombinedOutput()
		if got := cmd.ProcessState.ExitCode(); got != want || !strings.Contains(string(out), said) {
			t.Fatalf("AC8: %s ended with %d and not %d, and said %s", script, got, want, out)
		}
	}
	landed := func() string { return hosttest.Git(t, origin, "rev-parse", "refs/heads/main") }
	mine := commit(work, "mine")
	theirs := commit(other, "theirs")
	hosttest.Git(t, other, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	run("land", 1, "main has moved on")
	if landed() != theirs {
		t.Fatal("AC8: land pushed over what others landed")
	}
	run("refresh", 0, "")
	run("land", 0, "")
	head := hosttest.Git(t, work, "rev-parse", "HEAD")
	if landed() != head || head == mine {
		t.Fatalf("AC8: %s is landed and not %s", landed(), head)
	}
	run("land", 0, "is already on main")
	run("apply", 0, "apply")
	hosttest.Write(t, filepath.Join(work, "mine"), "one\n")
	commit(work, "again")
	hosttest.Git(t, other, "pull", "--quiet", "--no-rebase", "origin", "main")
	hosttest.Write(t, filepath.Join(other, "mine"), "two\n")
	commit(other, "against")
	hosttest.Git(t, other, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	run("refresh", 75, "main does not merge into the story")
	if left := hosttest.Git(t, work, "status", "--porcelain"); left != "" {
		t.Errorf("AC8: refresh leaves %s", left)
	}
	hosttest.Must(t, os.Rename(origin, origin+".gone"))
	run("refresh", 75, "")
	run("land", 75, "")
}

func machinesPage(t *testing.T) string { return hosttest.Read(t, "../docs", "MACHINES.md") }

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
	for _, section := range []string{factory.ConfigFile, factory.MachinesFile, factory.AgentsFile, factory.ToolsFile, "The workflow files"} {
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
	for _, name := range []string{"max_stories", "machine_type", "parallel.limit", "steps.NAME.limit", "gates.NAME.limit"} {
		if !slices.Contains(named, name) {
			t.Errorf("%s is not among the settings that were found: %q", name, named)
		}
	}
	if gone := unknown(page); len(gone) != 0 {
		t.Errorf("the page names %q, which cannot be set", gone)
	}
	sample := "Set `machine.colour`, `machine.items` or `machines.nut.dynamic`.\n\n```sh\nsatelle setting remotes.box.paint=1 machine_type=server \"x\"\n```\n"
	if gone := unknown(sample); !slices.Equal(gone, []string{"remotes.NAME.paint", "machine.colour", "machine.items", "machines.NAME.dynamic"}) {
		t.Errorf("of a page with four settings that cannot be set, these are reported: %q", gone)
	}

	own := filepath.Join(t.TempDir(), "machine.toml")
	hosttest.Write(t, own, blocksOf(page, "toml")[0])
	var limits factory.OwnLimits
	if err := factory.Decode(own, &limits); err != nil || limits.Items < 1 || limits.Load == nil {
		t.Errorf("the example of machine.toml gives %+v: %v", limits, err)
	}
}
