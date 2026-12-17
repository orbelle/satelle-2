package gate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/policy"
)

const FailureLines = 40

const MaxReruns = 10

type failedTest struct {
	Package, Name string
	Lines         []string
}

func (t failedTest) id() string {
	return t.Package + " " + t.Name
}

func (t failedTest) tail() []string {
	return t.Lines[max(0, len(t.Lines)-FailureLines):]
}

func RunPattern(name string) string {
	parts := strings.Split(name, "/")
	for i, p := range parts {
		parts[i] = "^" + regexp.QuoteMeta(p) + "$"
	}
	return strings.Join(parts, "/")
}

type testReport struct {
	Tests        []failedTest
	Unattributed bool
	Race         bool
}

func (r testReport) rerunnable() bool {
	if len(r.Tests) == 0 || len(r.Tests) > MaxReruns || r.Unattributed || r.Race {
		return false
	}
	return !slices.ContainsFunc(r.Tests, func(t failedTest) bool { return t.Package == "" })
}

var (
	failHeader    = regexp.MustCompile(`^--- FAIL: (\S+) \(`)
	resultHeader  = regexp.MustCompile(`^--- (PASS|SKIP): `)
	packageFailed = regexp.MustCompile(`^FAIL\t(\S+)`)
	packageResult = regexp.MustCompile("^(ok  |FAIL|\\?   )\t\\S+")
)

func (r *testReport) note(line string) {
	r.Race = r.Race || strings.Contains(line, "WARNING: DATA RACE")
	r.Unattributed = r.Unattributed || strings.HasPrefix(strings.TrimSpace(line), "panic: test timed out")
}

type testEvent struct {
	Action, Package, Test, Output string
}

func parseTests(output string) testReport {
	var rep testReport
	var pending []*failedTest
	var current *failedTest
	var tests []*failedTest
	jsonLines := map[string][]string{}
	jsonFailed := map[string]bool{}
	for line := range strings.SplitSeq(output, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "{") {
			var e testEvent
			if json.Unmarshal([]byte(line), &e) == nil && e.Action != "" {
				key := e.Package + " " + e.Test
				switch {
				case e.Action == "output":
					rep.note(e.Output)
					if e.Test != "" {
						jsonLines[key] = append(jsonLines[key], strings.TrimSuffix(e.Output, "\n"))
					}
				case e.Action == "fail" && e.Test != "":
					t := &failedTest{Package: e.Package, Name: e.Test, Lines: jsonLines[key]}
					tests = append(tests, t)
					jsonFailed[e.Package] = true
				case e.Action == "fail" && !jsonFailed[e.Package]:
					rep.Unattributed = true
				}
				continue
			}
		}
		rep.note(line)
		trimmed := strings.TrimSpace(line)
		switch m := failHeader.FindStringSubmatch(trimmed); {
		case m != nil:
			current = &failedTest{Name: m[1], Lines: []string{line}}
			pending = append(pending, current)
		case resultHeader.MatchString(trimmed), strings.HasPrefix(trimmed, "=== "), trimmed == "FAIL", trimmed == "PASS":
			current = nil
		case packageResult.MatchString(line):
			current = nil
			if pm := packageFailed.FindStringSubmatch(line); pm != nil {
				if len(pending) == 0 || strings.Contains(line, "[build failed]") || strings.Contains(line, "[setup failed]") {
					rep.Unattributed = true
				}
				for _, t := range pending {
					t.Package = pm[1]
				}
				tests = append(tests, pending...)
			}
			pending = nil
		case current != nil:
			current.Lines = append(current.Lines, line)
		}
	}
	tests = append(tests, pending...)
	for _, t := range tests {
		if !slices.ContainsFunc(tests, func(o *failedTest) bool {
			return o.Package == t.Package && strings.HasPrefix(o.Name, t.Name+"/")
		}) && !slices.ContainsFunc(rep.Tests, func(o failedTest) bool { return o.id() == t.id() }) {
			rep.Tests = append(rep.Tests, *t)
		}
	}
	return rep
}

func testFindings(r *factory.CheckResult, rep testReport, declared int) {
	if len(rep.Tests) == 0 {
		return
	}
	r.Findings = r.Findings[:declared]
	for _, t := range rep.Tests {
		r.Findings = append(r.Findings, factory.Finding{ID: r.Gate + ":test", Location: t.Package, Test: t.Name,
			Text: fmt.Sprintf("%s failed; the last lines of its failure:\n%s", t.Name, strings.Join(t.tail(), "\n"))})
	}
}

func (c check) rerun(parent context.Context, dir string, scripts *policy.Scripts, r *factory.CheckResult, rep testReport, declared int, output *capture) {
	var again, flaky []failedTest
	for _, t := range rep.Tests {
		fmt.Fprintf(output, "\nSATELLE-RERUN %s %s\n", t.Package, t.Name)
		ok, err := c.runAlone(parent, dir, scripts, t, output)
		if parent.Err() != nil {
			r.Result, r.Cause, r.Exit = "wait", "launch", -1
			return
		}
		if err != nil {
			fmt.Fprintf(output, "SATELLE-RERUN not run: %v\n", err)
		}
		if ok {
			flaky = append(flaky, t)
		} else {
			again = append(again, t)
		}
	}
	findings := slices.Clone(r.Findings[:declared])
	if len(again) == 0 {
		r.Result, r.Exit, r.Cause = "pass", 0, ""
		findings = nil
	}
	for _, t := range again {
		findings = append(findings, factory.Finding{ID: r.Gate + ":test", Location: t.Package, Test: t.Name,
			Text: fmt.Sprintf("%s failed, and failed again when run alone; the last lines of its failure:\n%s", t.Name, strings.Join(t.tail(), "\n"))})
	}
	for _, t := range flaky {
		findings = append(findings, factory.Finding{ID: r.Gate + ":flake", Location: t.Package, Test: t.Name, Flake: true,
			Text: fmt.Sprintf("%s failed, then passed when run again alone: a flake", t.Name)})
	}
	r.Findings = findings
}

func (c check) runAlone(parent context.Context, dir string, scripts *policy.Scripts, t failedTest, output *capture) (bool, error) {
	ctx, cancel := context.WithTimeout(parent, c.timeout)
	defer cancel()
	cmd := Command(ctx, dir, "sh", "-c", scripts.Expand(c.rerunCommand))
	if scripts != nil {
		cmd.Env = append(cmd.Env, scripts.Env())
	}
	cmd.Env = append(cmd.Env, "SATELLE_TEST="+t.Name, "SATELLE_TEST_PACKAGE="+t.Package, "SATELLE_TEST_RUN="+RunPattern(t.Name))
	cmd.Stdout, cmd.Stderr = output, output
	err := cmd.Run()
	Finish(cmd)
	switch {
	case ctx.Err() != nil:
		return false, ctx.Err()
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		return true, nil
	case cmd.ProcessState != nil && !cmd.ProcessState.Success():
		return false, nil
	default:
		return false, err
	}
}
