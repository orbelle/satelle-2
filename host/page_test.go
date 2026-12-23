package host

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAC7ThePageNamesEveryKeyAndEveryVariable(t *testing.T) {
	page := testutil.SubstratePage(t)
	var agents struct{ Agents map[string]Agent }
	var tools struct{ Tools map[string]Tool }
	names := slices.Concat(testutil.Keys(Config{}), testutil.Keys(agents), testutil.Keys(tools))
	for _, known := range []string{"machine.pressure.io", "machine.load.pressure.io", "people.NAME", "secrets.NAME.command", "agents.NAME.sign_in", "repositories.NAME.url", "tools.NAME.version", "tools.NAME.url", "tools.NAME.sha256", "tools.NAME.bin", "tools.NAME.check"} {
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
}

func TestAC7TheExampleOfAnApprovalWorksAsThePageSays(t *testing.T) {
	_, example, _ := strings.Cut(testutil.SubstratePage(t), "\n## An approval on a GitHub pull request\n")
	blocks := regexp.MustCompile("(?s)```[a-z]+\n(.*?)```").FindAllStringSubmatch(example, -1)
	if len(blocks) != 4 {
		t.Fatalf("the example has %d parts", len(blocks))
	}
	root := t.TempDir()
	at := func(name string) string { return filepath.Join(root, folder, name) }
	write(t, at(configFile), "name = \"trial\"\n[machine]\nitems = 1\n"+blocks[0][1])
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
