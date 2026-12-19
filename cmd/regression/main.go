package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
)

const (
	IssueTitle     = "Regression: the full suite fails on main"
	workflowFile   = "regression.yml"
	runTitlePrefix = "Regression on "
	maxListed      = 200
	maxRaces       = 20
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: regression nightly | regression report -commit SHA -vet OUTCOME -test OUTCOME [-race OUTCOME] [-results FILE] [-race-results FILE] [-run-url URL] | regression packages -race|-plain | regression ran -results FILE | regression bounds")
		return 2
	}
	var err error
	switch args[0] {
	case "nightly":
		err = nightly(args[1:], stdout)
	case "report":
		err = report(args[1:], stdout)
	case "packages":
		err = packages(args[1:], stdout)
	case "bounds":
		err = bounds(stdout)
	case "ran":
		err = ran(args[1:], stdout)
	default:
		fmt.Fprintf(stderr, "regression: unknown command %q\n", args[0])
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "regression:", err)
		return 1
	}
	return 0
}

type workflowRun struct {
	ID           int64  `json:"id"`
	HeadSHA      string `json:"head_sha"`
	DisplayTitle string `json:"display_title"`
	Conclusion   string `json:"conclusion"`
	HTMLURL      string `json:"html_url"`
}

type workflowRuns struct {
	Runs []workflowRun `json:"workflow_runs"`
}

func (r workflowRun) TestedCommit() string {
	if commit, ok := strings.CutPrefix(r.DisplayTitle, runTitlePrefix); ok && strings.TrimSpace(commit) != "" {
		return strings.TrimSpace(commit)
	}
	return r.HeadSHA
}

func listRuns(query string) (workflowRuns, error) {
	var runs workflowRuns
	out, err := command("gh", "api", "repos/{owner}/{repo}/actions/workflows/"+workflowFile+"/runs?"+query)
	if err != nil {
		return runs, err
	}
	if err := json.Unmarshal(out, &runs); err != nil {
		return runs, fmt.Errorf("reading the workflow runs: %w", err)
	}
	return runs, nil
}

var failedConclusions = map[string]bool{"failure": true, "timed_out": true, "startup_failure": true}

func LatestResult(runs []workflowRun) (workflowRun, bool) {
	for _, r := range runs {
		if r.Conclusion == "success" || failedConclusions[r.Conclusion] {
			return r, true
		}
	}
	return workflowRun{}, false
}

func nightly(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("nightly", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	runs, err := listRuns("branch=main&status=completed&per_page=50")
	if err != nil {
		return err
	}
	latest, ok := LatestResult(runs.Runs)
	if !ok {
		fmt.Fprintln(stdout, "run=")
		fmt.Fprintln(stdout, "commit=")
		fmt.Fprintln(stdout, "result=none")
		fmt.Fprintln(stdout, "notes=Nightly regression (go test -race): none has run on main yet.")
		return nil
	}
	if latest.Conclusion != "success" {
		return fmt.Errorf("release refused: the latest nightly regression run %d (%s) on commit %s of main failed (%s); fix main and dispatch regression.yml on main, or wait for the next nightly run",
			latest.ID, latest.HTMLURL, latest.TestedCommit(), latest.Conclusion)
	}
	fmt.Fprintf(stdout, "run=%d\n", latest.ID)
	fmt.Fprintf(stdout, "commit=%s\n", latest.TestedCommit())
	fmt.Fprintln(stdout, "result=success")
	fmt.Fprintf(stdout, "notes=Nightly regression (go test -race): run %d (%s) on commit %s of main: success.\n", latest.ID, latest.HTMLURL, latest.TestedCommit())
	return nil
}

func lastPassingCommit() (string, error) {
	runs, err := listRuns("branch=main&status=success&per_page=20")
	if err != nil {
		return "", err
	}
	for _, r := range runs.Runs {
		if r.Conclusion == "success" && r.TestedCommit() != "" {
			return r.TestedCommit(), nil
		}
	}
	return "", nil
}

type Failure struct {
	Package string
	Test    string
}

func Failures(r io.Reader) ([]Failure, error) {
	failedTests := map[string]map[string]bool{}
	failedPackages := map[string]bool{}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		var event struct {
			Action  string
			Package string
			Test    string
		}
		if json.Unmarshal(scanner.Bytes(), &event) != nil || event.Action != "fail" || event.Package == "" {
			continue
		}
		if event.Test == "" {
			failedPackages[event.Package] = true
			continue
		}
		if failedTests[event.Package] == nil {
			failedTests[event.Package] = map[string]bool{}
		}
		failedTests[event.Package][event.Test] = true
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	var out []Failure
	for pkg := range failedPackages {
		if len(failedTests[pkg]) == 0 {
			out = append(out, Failure{Package: pkg})
		}
	}
	for pkg, tests := range failedTests {
		for test := range tests {
			out = append(out, Failure{Package: pkg, Test: test})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Package != out[j].Package {
			return out[i].Package < out[j].Package
		}
		return out[i].Test < out[j].Test
	})
	return out, nil
}

func MergesSince(last, commit string) ([]string, error) {
	out, err := command("git", "log", "--merges", "--first-parent", "--format=%h %s", last+".."+commit)
	if err != nil {
		return nil, err
	}
	var merges []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line != "" {
			merges = append(merges, line)
		}
	}
	return merges, nil
}

type Report struct {
	Commit       string
	RunURL       string
	Vet          string
	Test         string
	Race         string
	Failures     []Failure
	RaceFailures []Failure
	Races        []DataRace
	LastPass     string
	Merges       []string
	MergesNote   string
}

func (r Report) Body() string {
	var b strings.Builder
	fmt.Fprintf(&b, "The full regression suite failed on commit `%s` of main.\n\n", r.Commit)
	if r.RunURL != "" {
		fmt.Fprintf(&b, "Run: %s\n\n", r.RunURL)
	}
	fmt.Fprintf(&b, "- `go vet ./...`: %s\n", r.Vet)
	if r.Race == "" {
		fmt.Fprintf(&b, "- `go test -count=1`: %s\n\n", r.Test)
	} else {
		fmt.Fprintf(&b, "- `go test -race -count=1` over the concurrent packages: %s\n- `go test -count=1` over the other packages and the integration package, without the race detector: %s\n\n", r.Race, r.Test)
	}
	b.WriteString("## Failing tests\n\n")
	if len(r.Failures) == 0 && len(r.RaceFailures) == 0 {
		b.WriteString("No failing test was recorded: see the run's log.\n")
	}
	listFailures(&b, r.RaceFailures, " (under the race detector)")
	listFailures(&b, r.Failures, "")
	if len(r.Races) > 0 {
		fmt.Fprintf(&b, "\n## Data races\n\n%d data race(s) reported by the race detector:\n", len(r.Races))
		for i, race := range r.Races {
			if i == maxRaces {
				fmt.Fprintf(&b, "\nand %d more: see the run's log.\n", len(r.Races)-maxRaces)
				break
			}
			fmt.Fprintf(&b, "\n### `%s` %s\n\n```\n%s\n```\n", race.Package, race.Test, race.Report)
		}
	}
	b.WriteString("\n## Last passing commit\n\n")
	if r.LastPass == "" {
		b.WriteString("None: no regression run has passed on main.\n")
	} else {
		fmt.Fprintf(&b, "`%s`\n", r.LastPass)
	}
	b.WriteString("\n## Merge commits since\n\n")
	switch {
	case r.MergesNote != "":
		b.WriteString(r.MergesNote + "\n")
	case len(r.Merges) == 0:
		b.WriteString("None.\n")
	}
	for _, m := range r.Merges {
		sha, subject, _ := strings.Cut(m, " ")
		fmt.Fprintf(&b, "- `%s` %s\n", sha, subject)
	}
	return b.String()
}

func listFailures(b *strings.Builder, failures []Failure, note string) {
	for i, f := range failures {
		if i == maxListed {
			fmt.Fprintf(b, "- and %d more%s\n", len(failures)-maxListed, note)
			break
		}
		if f.Test == "" {
			fmt.Fprintf(b, "- `%s` (the package failed outside a test: build, TestMain or timeout)%s\n", f.Package, note)
		} else {
			fmt.Fprintf(b, "- `%s` %s%s\n", f.Package, f.Test, note)
		}
	}
}

func openIssue() (int, error) {
	out, err := command("gh", "issue", "list", "--state", "open", "--limit", "500", "--json", "number,title")
	if err != nil {
		return 0, err
	}
	var issues []struct {
		Number int
		Title  string
	}
	if err := json.Unmarshal(out, &issues); err != nil {
		return 0, fmt.Errorf("reading the open issues: %w", err)
	}
	for _, issue := range issues {
		if issue.Title == IssueTitle {
			return issue.Number, nil
		}
	}
	return 0, nil
}

func report(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	commit := fs.String("commit", "", "the commit the run tested")
	vet := fs.String("vet", "", "the outcome of go vet")
	test := fs.String("test", "", "the outcome of go test")
	race := fs.String("race", "", "the outcome of go test -race over the concurrent packages")
	results := fs.String("results", "", "the go test -json output")
	raceResults := fs.String("race-results", "", "the go test -race -json output")
	runURL := fs.String("run-url", "", "the run's URL")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *commit == "" || *vet == "" || *test == "" {
		return errors.New("report needs -commit, -vet and -test")
	}
	number, err := openIssue()
	if err != nil {
		return err
	}
	if *vet == "success" && *test == "success" && (*race == "" || *race == "success") {
		if number == 0 {
			fmt.Fprintf(stdout, "regression: passed on %s; no open issue\n", *commit)
			return nil
		}
		note := fmt.Sprintf("The full regression suite passed on commit `%s`. %s", *commit, *runURL)
		if _, err := command("gh", "issue", "close", fmt.Sprint(number), "--comment", strings.TrimSpace(note)); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "regression: passed on %s; closed #%d\n", *commit, number)
		return nil
	}
	r := Report{Commit: *commit, RunURL: *runURL, Vet: *vet, Test: *test, Race: *race}
	if r.Failures, _, err = readResults(*results); err != nil {
		return err
	}
	if r.RaceFailures, r.Races, err = readResults(*raceResults); err != nil {
		return err
	}
	if r.LastPass, err = lastPassingCommit(); err != nil {
		return err
	}
	if r.LastPass == "" {
		r.MergesNote = "Not listed: there is no passing commit to list them from."
	} else if r.Merges, err = MergesSince(r.LastPass, *commit); err != nil {
		r.MergesNote = fmt.Sprintf("Not listed: %v", err)
	}
	body, err := os.CreateTemp("", "regression-body-*.md")
	if err != nil {
		return err
	}
	defer os.Remove(body.Name())
	_, err = body.WriteString(r.Body())
	if err := errors.Join(err, body.Close()); err != nil {
		return err
	}
	if number == 0 {
		out, err := command("gh", "issue", "create", "--title", IssueTitle, "--body-file", body.Name())
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "regression: failed on %s; opened %s\n", *commit, strings.TrimSpace(string(out)))
		return nil
	}
	if _, err := command("gh", "issue", "edit", fmt.Sprint(number), "--body-file", body.Name()); err != nil {
		return err
	}
	note := fmt.Sprintf("Still failing on commit `%s`. %s", *commit, *runURL)
	if _, err := command("gh", "issue", "comment", fmt.Sprint(number), "--body", strings.TrimSpace(note)); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "regression: failed on %s; updated #%d\n", *commit, number)
	return nil
}

func command(name string, args ...string) ([]byte, error) {
	return commandIn("", name, args...)
}

func commandIn(dir, name string, args ...string) ([]byte, error) {
	var stderr bytes.Buffer
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}
