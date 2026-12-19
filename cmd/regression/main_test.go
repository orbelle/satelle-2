package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const fakeGH = `#!/bin/sh
printf '%s\n' "$*" >> "$GH_FIXTURE/calls"
prev=
for a in "$@"; do
	if [ "$prev" = "--body-file" ]; then cat "$a" > "$GH_FIXTURE/body"; fi
	prev=$a
done
case "$1 $2" in
"issue list") cat "$GH_FIXTURE/issues" ;;
"issue create") echo "https://github.com/orbelle/satelle-2/issues/9" ;;
"api "*) cat "$GH_FIXTURE/runs" ;;
esac
`

type ghFixture struct {
	dir string
}

func newGH(t *testing.T, issues, runs string) ghFixture {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(fakeGH), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"issues": issues, "runs": runs} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GH_FIXTURE", dir)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return ghFixture{dir: dir}
}

func (g ghFixture) calls() []string {
	raw, _ := os.ReadFile(filepath.Join(g.dir, "calls"))
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

func (g ghFixture) body() string {
	raw, _ := os.ReadFile(filepath.Join(g.dir, "body"))
	return string(raw)
}

func git(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

type history struct {
	lastPass, head string
}

func newHistory(t *testing.T) history {
	t.Helper()
	t.Chdir(t.TempDir())
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com",
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1",
	} {
		t.Setenv(k, v)
	}
	git(t, "init", "-q", "-b", "main")
	git(t, "commit", "-q", "--allow-empty", "-m", "base")
	h := history{lastPass: git(t, "rev-parse", "HEAD")}
	for _, story := range []string{"sto_aaaa", "sto_bbbb"} {
		git(t, "checkout", "-q", "-b", "story/"+story)
		git(t, "commit", "-q", "--allow-empty", "-m", "work on "+story)
		git(t, "checkout", "-q", "main")
		git(t, "merge", "-q", "--no-ff", "-m", "Merge "+story+": a landing", "story/"+story)
	}
	git(t, "commit", "-q", "--allow-empty", "-m", "a direct commit")
	h.head = git(t, "rev-parse", "HEAD")
	return h
}

const failingResults = `{"Action":"run","Package":"example.com/m/a","Test":"TestGood"}
{"Action":"pass","Package":"example.com/m/a","Test":"TestGood"}
{"Action":"fail","Package":"example.com/m/a","Test":"TestBroken/sub"}
{"Action":"fail","Package":"example.com/m/a","Test":"TestBroken"}
{"Action":"fail","Package":"example.com/m/a"}
not json at all
{"Action":"fail","Package":"example.com/m/b"}
{"Action":"pass","Package":"example.com/m/c"}
`

func writeResults(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "results.json")
	if err := os.WriteFile(path, []byte(failingResults), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func runCmd(t *testing.T, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := run(args, &stdout, &stderr); code != 0 {
		t.Fatalf("regression %s: exit %d: %s", strings.Join(args, " "), code, stderr.String())
	}
	return stdout.String()
}

func TestAC2FailuresListsFailingTestsAndPackagesThatFailedOutsideATest(t *testing.T) {
	got, err := Failures(strings.NewReader(failingResults))
	if err != nil {
		t.Fatal(err)
	}
	want := []Failure{
		{Package: "example.com/m/a", Test: "TestBroken"},
		{Package: "example.com/m/a", Test: "TestBroken/sub"},
		{Package: "example.com/m/b"},
	}
	if len(got) != len(want) {
		t.Fatalf("AC2: failures %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("AC2: failure %d is %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestAC2FailingRunOpensTheIssueWithFailuresLastPassAndMerges(t *testing.T) {
	h := newHistory(t)
	gh := newGH(t, `[{"number":3,"title":"Something else"}]`, `{"workflow_runs":[{"head_sha":"`+h.lastPass+`","conclusion":"success"}]}`)
	out := runCmd(t, "report", "-commit", h.head, "-vet", "success", "-race", "success", "-test", "failure", "-results", writeResults(t), "-run-url", "https://example.com/run/1")
	if !strings.Contains(out, "opened") {
		t.Errorf("AC2: output %q", out)
	}
	calls := gh.calls()
	if len(calls) != 3 || !strings.HasPrefix(calls[0], "issue list --state open") ||
		!strings.Contains(calls[1], "api repos/{owner}/{repo}/actions/workflows/regression.yml/runs?branch=main&status=success") ||
		!strings.HasPrefix(calls[2], "issue create --title "+IssueTitle+" --body-file ") {
		t.Fatalf("AC2: gh calls %q", calls)
	}
	body := gh.body()
	for _, want := range []string{
		"`" + h.head + "`",
		"https://example.com/run/1",
		"- `example.com/m/a` TestBroken\n",
		"- `example.com/m/a` TestBroken/sub\n",
		"- `example.com/m/b` (the package failed outside a test",
		"## Last passing commit\n\n`" + h.lastPass + "`",
		"Merge sto_aaaa: a landing",
		"Merge sto_bbbb: a landing",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("AC2: the issue body lacks %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{"a direct commit", "work on sto_aaaa", "TestGood", "example.com/m/c"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("AC2: the issue body lists %q:\n%s", unwanted, body)
		}
	}
	if strings.Index(body, "sto_bbbb") > strings.Index(body, "sto_aaaa") {
		t.Errorf("AC2: merges are not newest first:\n%s", body)
	}
}

func TestAC2FailingRunUpdatesTheOneOpenIssue(t *testing.T) {
	h := newHistory(t)
	gh := newGH(t, `[{"number":3,"title":"Regression: something else"},{"number":7,"title":"`+IssueTitle+`"}]`, `{"workflow_runs":[{"head_sha":"`+h.lastPass+`","conclusion":"success"}]}`)
	runCmd(t, "report", "-commit", h.head, "-vet", "failure", "-race", "success", "-test", "success", "-run-url", "https://example.com/run/2")
	calls := gh.calls()
	if len(calls) != 4 || !strings.HasPrefix(calls[2], "issue edit 7 --body-file ") || !strings.HasPrefix(calls[3], "issue comment 7 --body Still failing on commit `"+h.head+"`") {
		t.Fatalf("AC2: gh calls %q", calls)
	}
	for _, c := range calls {
		if strings.HasPrefix(c, "issue create") {
			t.Errorf("AC2: opened a second issue: %q", c)
		}
	}
	if body := gh.body(); !strings.Contains(body, "`go vet ./...`: failure") || !strings.Contains(body, "No failing test was recorded") {
		t.Errorf("AC2: body:\n%s", body)
	}
}

func TestAC2FailingRunWithNoPassingRunSaysSo(t *testing.T) {
	h := newHistory(t)
	gh := newGH(t, `[]`, `{"workflow_runs":[]}`)
	runCmd(t, "report", "-commit", h.head, "-vet", "success", "-race", "success", "-test", "failure", "-results", filepath.Join(t.TempDir(), "missing.json"))
	body := gh.body()
	if !strings.Contains(body, "None: no regression run has passed on main.") || !strings.Contains(body, "Not listed: there is no passing commit") {
		t.Errorf("AC2: body:\n%s", body)
	}
}

func TestAC2PassingRunClosesTheIssue(t *testing.T) {
	gh := newGH(t, `[{"number":7,"title":"`+IssueTitle+`"}]`, `{}`)
	out := runCmd(t, "report", "-commit", "abc123", "-vet", "success", "-race", "success", "-test", "success", "-run-url", "https://example.com/run/3")
	calls := gh.calls()
	if len(calls) != 2 || calls[1] != "issue close 7 --comment The full regression suite passed on commit `abc123`. https://example.com/run/3" {
		t.Fatalf("AC2: gh calls %q", calls)
	}
	if !strings.Contains(out, "closed #7") {
		t.Errorf("AC2: output %q", out)
	}

	gh = newGH(t, `[]`, `{}`)
	runCmd(t, "report", "-commit", "abc123", "-vet", "success", "-race", "success", "-test", "success")
	if calls := gh.calls(); len(calls) != 1 {
		t.Errorf("AC2: a passing run with no open issue made calls %q", calls)
	}
}

func TestAC2ReleaseIsRefusedWhileTheLatestNightlyRunFailedNamingThatRun(t *testing.T) {
	gh := newGH(t, `[]`, `{"workflow_runs":[
		{"id":303,"head_sha":"ccc","display_title":"Regression on ccc","conclusion":"cancelled","html_url":"https://example.com/run/303"},
		{"id":302,"head_sha":"bbb","display_title":"Regression on bbb","conclusion":"failure","html_url":"https://example.com/run/302"},
		{"id":301,"head_sha":"aaa","display_title":"Regression on aaa","conclusion":"success","html_url":"https://example.com/run/301"}]}`)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"nightly"}, &stdout, &stderr); code != 1 {
		t.Fatalf("AC2: nightly exits %d after a failed run, want 1; stdout %q", code, stdout.String())
	}
	if strings.Contains(stdout.String(), "notes=") {
		t.Errorf("AC2: a refused release still wrote notes: %q", stdout.String())
	}
	for _, want := range []string{"release refused", "302", "https://example.com/run/302", "bbb", "failure"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("AC2: the refusal lacks %q: %s", want, stderr.String())
		}
	}
	if calls := gh.calls(); len(calls) != 1 || calls[0] != "api repos/{owner}/{repo}/actions/workflows/regression.yml/runs?branch=main&status=completed&per_page=50" {
		t.Errorf("AC2: gh calls %q", calls)
	}
	for _, conclusion := range []string{"timed_out", "startup_failure"} {
		newGH(t, `[]`, `{"workflow_runs":[{"id":9,"head_sha":"ddd","conclusion":"`+conclusion+`"}]}`)
		if code := run([]string{"nightly"}, &bytes.Buffer{}, &bytes.Buffer{}); code != 1 {
			t.Errorf("AC2: a %s run lets the release go on", conclusion)
		}
	}
}

func TestAC2ReleaseIsRefusedWhenGitHubCannotBeAsked(t *testing.T) {
	newGH(t, `[]`, `not json`)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"nightly"}, &stdout, &stderr); code != 1 || stdout.Len() != 0 {
		t.Errorf("AC2: exit %d, stdout %q", code, stdout.String())
	}
}

func TestAC3AfterAPassingNightlyRunTheNotesNameItsIDCommitAndResult(t *testing.T) {
	newGH(t, `[]`, `{"workflow_runs":[
		{"id":405,"head_sha":"dispatched-ref","display_title":"Regression on abc123","conclusion":"skipped","html_url":"https://example.com/run/405"},
		{"id":404,"head_sha":"dispatched-ref","display_title":"Regression on abc123","conclusion":"success","html_url":"https://example.com/run/404"},
		{"id":403,"head_sha":"old","conclusion":"failure"}]}`)
	out := runCmd(t, "nightly")
	for _, want := range []string{"run=404\n", "commit=abc123\n", "result=success\n",
		"notes=Nightly regression (go test -race over the concurrent packages, go test over the rest): run 404 (https://example.com/run/404) on commit abc123 of main: success.\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC3: output lacks %q:\n%s", want, out)
		}
	}
	newGH(t, `[]`, `{"workflow_runs":[{"id":7,"head_sha":"eee","display_title":"Regression","conclusion":"success"}]}`)
	if out := runCmd(t, "nightly"); !strings.Contains(out, "commit=eee\n") {
		t.Errorf("AC3: a scheduled run's commit is its head: %s", out)
	}
}

func TestAC3WithNoNightlyRunYetTheReleaseGoesOnAndItsNotesSaySo(t *testing.T) {
	for _, runs := range []string{`{"workflow_runs":[]}`, `{"workflow_runs":[{"id":1,"head_sha":"a","conclusion":"cancelled"}]}`} {
		newGH(t, `[]`, runs)
		out := runCmd(t, "nightly")
		if !strings.Contains(out, "result=none\n") || !strings.Contains(out, "notes=Nightly regression (go test -race over the concurrent packages, go test over the rest): none has run on main yet.\n") {
			t.Errorf("AC3: with runs %s the output is:\n%s", runs, out)
		}
	}
}
