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
	IssueTitle   = "Regression: the full suite fails on main"
	workflowFile = "regression.yml"
	maxListed    = 200
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: regression passed -commit SHA | regression report -commit SHA -vet OUTCOME -test OUTCOME [-results FILE] [-run-url URL]")
		return 2
	}
	var err error
	switch args[0] {
	case "passed":
		err = passed(args[1:], stdout)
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

type workflowRuns struct {
	Runs []struct {
		HeadSHA    string `json:"head_sha"`
		Conclusion string `json:"conclusion"`
	} `json:"workflow_runs"`
}

func successfulRuns(query string) (workflowRuns, error) {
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

func passed(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("passed", flag.ContinueOnError)
	commit := fs.String("commit", "", "the commit a regression run must have passed on")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *commit == "" {
		return errors.New("passed needs -commit")
	}
	runs, err := successfulRuns("head_sha=" + *commit + "&status=success&per_page=100")
	if err != nil {
		return err
	}
	for _, r := range runs.Runs {
		if r.HeadSHA == *commit && r.Conclusion == "success" {
			fmt.Fprintln(stdout, "passed=true")
			return nil
		}
	}
	fmt.Fprintln(stdout, "passed=false")
	return nil
}

func lastPassingCommit() (string, error) {
	runs, err := successfulRuns("branch=main&status=success&per_page=20")
	if err != nil {
		return "", err
	}
	for _, r := range runs.Runs {
		if r.Conclusion == "success" && r.HeadSHA != "" {
			return r.HeadSHA, nil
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
	Commit     string
	RunURL     string
	Vet        string
	Test       string
	Failures   []Failure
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
	fmt.Fprintf(&b, "- `go vet ./...`: %s\n- `go test -race -count=1 ./...`: %s\n\n", r.Vet, r.Test)
	b.WriteString("## Failing tests\n\n")
	if len(r.Failures) == 0 {
		b.WriteString("No failing test was recorded: see the run's log.\n")
	}
	for i, f := range r.Failures {
		if i == maxListed {
			fmt.Fprintf(&b, "- and %d more\n", len(r.Failures)-maxListed)
			break
		}
		if f.Test == "" {
			fmt.Fprintf(&b, "- `%s` (the package failed outside a test: build, TestMain or timeout)\n", f.Package)
		} else {
			fmt.Fprintf(&b, "- `%s` %s\n", f.Package, f.Test)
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
	results := fs.String("results", "", "the go test -json output")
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
	if *vet == "success" && *test == "success" {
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
	r := Report{Commit: *commit, RunURL: *runURL, Vet: *vet, Test: *test}
	if *results != "" {
		if f, err := os.Open(*results); err == nil {
			r.Failures, err = Failures(f)
			f.Close()
			if err != nil {
				return err
			}
		}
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
