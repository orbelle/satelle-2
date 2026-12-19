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
	maxRaceLines   = 60
	nightlyNotes   = "Nightly regression (go test -race over the concurrent packages, go test over the rest)"
)

var RacePackages = []string{"./driver/...", "./factory/...", "./gate/...", "./hub/...", "./replica/...", "./server/..."}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: regression nightly | regression packages race|rest | regression raced -results FILE | regression report -commit SHA -vet OUTCOME -race OUTCOME -test OUTCOME [-race-results FILE] [-results FILE] [-run-url URL]")
		return 2
	}
	var err error
	switch args[0] {
	case "nightly":
		err = nightly(args[1:], stdout)
	case "packages":
		err = packages(args[1:], stdout)
	case "raced":
		err = raced(args[1:], stdout)
	case "report":
		err = report(args[1:], stdout)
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
		fmt.Fprintln(stdout, "notes="+nightlyNotes+": none has run on main yet.")
		return nil
	}
	if latest.Conclusion != "success" {
		return fmt.Errorf("release refused: the latest nightly regression run %d (%s) on commit %s of main failed (%s); fix main and dispatch regression.yml on main, or wait for the next nightly run",
			latest.ID, latest.HTMLURL, latest.TestedCommit(), latest.Conclusion)
	}
	fmt.Fprintf(stdout, "run=%d\n", latest.ID)
	fmt.Fprintf(stdout, "commit=%s\n", latest.TestedCommit())
	fmt.Fprintln(stdout, "result=success")
	fmt.Fprintf(stdout, "notes=%s: run %d (%s) on commit %s of main: success.\n", nightlyNotes, latest.ID, latest.HTMLURL, latest.TestedCommit())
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

func goList(patterns ...string) ([]string, error) {
	out, err := command("go", append([]string{"list", "-e"}, patterns...)...)
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

func SplitPackages() (race, rest []string, err error) {
	all, err := goList("./...")
	if err != nil {
		return nil, nil, err
	}
	concurrent, err := goList(RacePackages...)
	if err != nil {
		return nil, nil, err
	}
	under := map[string]bool{}
	for _, p := range concurrent {
		under[p] = true
	}
	for _, p := range all {
		if under[p] {
			race = append(race, p)
		} else {
			rest = append(rest, p)
		}
	}
	if len(race) == 0 {
		return nil, nil, fmt.Errorf("no package matches %s", strings.Join(RacePackages, " "))
	}
	return race, rest, nil
}

func packages(args []string, stdout io.Writer) error {
	if len(args) != 1 || (args[0] != "race" && args[0] != "rest") {
		return errors.New("packages needs race (the packages the race detector runs over) or rest (every other package)")
	}
	race, rest, err := SplitPackages()
	if err != nil {
		return err
	}
	list := race
	if args[0] == "rest" {
		list = rest
	}
	for _, p := range list {
		fmt.Fprintln(stdout, p)
	}
	return nil
}

type testEvent struct {
	Action  string
	Package string
	Test    string
	Output  string
}

func scanEvents(r io.Reader, each func(testEvent)) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		var event testEvent
		if json.Unmarshal(scanner.Bytes(), &event) == nil && event.Package != "" {
			each(event)
		}
	}
	return scanner.Err()
}

func RanTests(r io.Reader) (map[string][]string, error) {
	seen := map[string]map[string]bool{}
	err := scanEvents(r, func(e testEvent) {
		if e.Test == "" || strings.Contains(e.Test, "/") || (e.Action != "pass" && e.Action != "fail" && e.Action != "skip") {
			return
		}
		if seen[e.Package] == nil {
			seen[e.Package] = map[string]bool{}
		}
		seen[e.Package][e.Test] = true
	})
	out := map[string][]string{}
	for pkg, tests := range seen {
		for test := range tests {
			out[pkg] = append(out[pkg], test)
		}
		sort.Strings(out[pkg])
	}
	return out, err
}

type Race struct {
	Package string
	Test    string
	Report  string
}

func Races(r io.Reader) ([]Race, error) {
	type key struct{ pkg, test string }
	open := map[key]*strings.Builder{}
	lines := map[key]int{}
	var out []Race
	err := scanEvents(r, func(e testEvent) {
		if e.Action != "output" {
			return
		}
		k := key{e.Package, e.Test}
		text := strings.TrimRight(e.Output, "\n")
		if b := open[k]; b != nil {
			if strings.HasPrefix(text, "==================") {
				out = append(out, Race{Package: k.pkg, Test: k.test, Report: strings.TrimRight(b.String(), "\n")})
				delete(open, k)
				return
			}
			if lines[k]++; lines[k] <= maxRaceLines {
				b.WriteString(text + "\n")
			}
			return
		}
		if strings.HasPrefix(text, "WARNING: DATA RACE") {
			open[k] = &strings.Builder{}
			open[k].WriteString(text + "\n")
			lines[k] = 1
		}
	})
	for k, b := range open {
		out = append(out, Race{Package: k.pkg, Test: k.test, Report: strings.TrimRight(b.String(), "\n")})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Package != out[j].Package {
			return out[i].Package < out[j].Package
		}
		return out[i].Test < out[j].Test
	})
	return out, err
}

func RacedSummary(ran map[string][]string, races []Race) string {
	var b strings.Builder
	b.WriteString("## Ran under the race detector\n\n")
	var pkgs []string
	total := 0
	for pkg, tests := range ran {
		pkgs = append(pkgs, pkg)
		total += len(tests)
	}
	sort.Strings(pkgs)
	if total == 0 {
		b.WriteString("No test ran under the race detector.\n")
	} else {
		fmt.Fprintf(&b, "`go test -race` ran %d tests in %d packages:\n\n", total, len(pkgs))
	}
	for _, pkg := range pkgs {
		fmt.Fprintf(&b, "- `%s` (%d): %s\n", pkg, len(ran[pkg]), strings.Join(ran[pkg], ", "))
	}
	writeRaces(&b, races)
	return b.String()
}

func writeRaces(b *strings.Builder, races []Race) {
	if len(races) == 0 {
		return
	}
	fmt.Fprintf(b, "\n## Data races\n\nThe race detector reported %d data race(s).\n", len(races))
	for _, r := range races {
		test := r.Test
		if test == "" {
			test = "outside a test"
		}
		fmt.Fprintf(b, "\n### `%s` %s\n\n```\n%s\n```\n", r.Package, test, r.Report)
	}
}

func raced(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("raced", flag.ContinueOnError)
	results := fs.String("results", "", "the go test -race -json output")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *results == "" {
		return errors.New("raced needs -results")
	}
	raw, err := os.ReadFile(*results)
	if err != nil {
		return err
	}
	ran, err := RanTests(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	races, err := Races(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	_, err = io.WriteString(stdout, RacedSummary(ran, races))
	return err
}

type Failure struct {
	Package string
	Test    string
	Raced   bool
}

func Failures(r io.Reader) ([]Failure, error) {
	failedTests := map[string]map[string]bool{}
	failedPackages := map[string]bool{}
	err := scanEvents(r, func(event testEvent) {
		if event.Action != "fail" {
			return
		}
		if event.Test == "" {
			failedPackages[event.Package] = true
			return
		}
		if failedTests[event.Package] == nil {
			failedTests[event.Package] = map[string]bool{}
		}
		failedTests[event.Package][event.Test] = true
	})
	if err != nil {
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
	Commit     string
	RunURL     string
	Vet        string
	Race       string
	Test       string
	Failures   []Failure
	Races      []Race
	LastPass   string
	Merges     []string
	MergesNote string
}

func (r Report) Body() string {
	var b strings.Builder
	fmt.Fprintf(&b, "The full regression suite failed on commit `%s` of main.\n\n", r.Commit)
	if r.RunURL != "" {
		fmt.Fprintf(&b, "Run: %s\n\n", r.RunURL)
	}
	fmt.Fprintf(&b, "- `go vet ./...`: %s\n- `go test -race -count=1` over the concurrent packages (%s): %s\n- `go test -count=1` over every other package, the integration package included: %s\n\n",
		r.Vet, strings.Join(RacePackages, " "), r.Race, r.Test)
	b.WriteString("## Failing tests\n\n")
	if len(r.Failures) == 0 {
		b.WriteString("No failing test was recorded: see the run's log.\n")
	}
	for i, f := range r.Failures {
		if i == maxListed {
			fmt.Fprintf(&b, "- and %d more\n", len(r.Failures)-maxListed)
			break
		}
		under := ""
		if f.Raced {
			under = " (under the race detector)"
		}
		if f.Test == "" {
			fmt.Fprintf(&b, "- `%s` (the package failed outside a test: build, TestMain or timeout)%s\n", f.Package, under)
		} else {
			fmt.Fprintf(&b, "- `%s` %s%s\n", f.Package, f.Test, under)
		}
	}
	writeRaces(&b, r.Races)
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
	race := fs.String("race", "", "the outcome of go test -race over the concurrent packages")
	test := fs.String("test", "", "the outcome of go test over every other package")
	raceResults := fs.String("race-results", "", "the go test -race -json output")
	results := fs.String("results", "", "the go test -json output")
	runURL := fs.String("run-url", "", "the run's URL")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *commit == "" || *vet == "" || *race == "" || *test == "" {
		return errors.New("report needs -commit, -vet, -race and -test")
	}
	number, err := openIssue()
	if err != nil {
		return err
	}
	if *vet == "success" && *race == "success" && *test == "success" {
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
	r := Report{Commit: *commit, RunURL: *runURL, Vet: *vet, Race: *race, Test: *test}
	if raw, err := os.ReadFile(*raceResults); *raceResults != "" && err == nil {
		failures, err := Failures(bytes.NewReader(raw))
		if err != nil {
			return err
		}
		for _, f := range failures {
			f.Raced = true
			r.Failures = append(r.Failures, f)
		}
		if r.Races, err = Races(bytes.NewReader(raw)); err != nil {
			return err
		}
	}
	if raw, err := os.ReadFile(*results); *results != "" && err == nil {
		failures, err := Failures(bytes.NewReader(raw))
		if err != nil {
			return err
		}
		r.Failures = append(r.Failures, failures...)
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
	var stderr bytes.Buffer
	cmd := exec.Command(name, args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}
