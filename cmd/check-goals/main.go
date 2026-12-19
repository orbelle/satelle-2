// check-goals runs the candidate's tests and verifies coverage of the release
// contract. It is a development tool, not part of the Satelle kernel.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
)

// Change only with an explicit amendment to the original release contract.
const baseline = "6b06a90877fe088e6bb66c800b701757405110104dfd6e28a187fcc4db62430e"
const module = "github.com/orbelle/satelle/v2/"

func goals(doc []byte) ([]string, error) {
	if fmt.Sprintf("%x", sha256.Sum256(doc)) != baseline {
		return nil, fmt.Errorf("docs/GOALS.md differs from the release baseline; check for an authorised amendment")
	}
	headings := regexp.MustCompile(`(?m)^## (G[0-9]+) .+$`).FindAllSubmatch(doc, -1)
	if len(headings) == 0 {
		return nil, fmt.Errorf("no release goals")
	}
	var ids []string
	for _, h := range headings {
		ids = append(ids, string(h[1]))
	}
	return ids, nil
}

// problem is one fail or skip event from the test stream.
type problem struct{ action, pkg, test string }

func (p problem) String() string {
	return strings.TrimSpace(fmt.Sprintf("%s: %s %s", p.action, p.pkg, p.test))
}

// check reads a go test -json stream and reports every required result as
// PASS or MISSING. It does not stop at the first fail or skip: it collects
// them all, so one run names every package and test to fix, and returns them
// sorted by package, one per line, with their count, alongside the count of
// missing required results.
func check(ids []string, events io.Reader, report io.Writer) error {
	passed := map[string]bool{}
	noTestFiles := map[string]bool{}
	var problems []problem
	dec := json.NewDecoder(events)
	for {
		var e struct{ Action, Package, Test, Output string }
		err := dec.Decode(&e)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch e.Action {
		case "output":
			if e.Test == "" && strings.HasSuffix(strings.TrimRight(e.Output, "\n"), "\t[no test files]") {
				noTestFiles[e.Package] = true
			}
		case "skip":
			if e.Test == "" && noTestFiles[e.Package] {
				continue
			}
			problems = append(problems, problem{e.Action, e.Package, e.Test})
		case "fail":
			problems = append(problems, problem{e.Action, e.Package, e.Test})
		case "pass":
			if e.Test == "" || strings.Contains(e.Test, "/") {
				continue
			}
			switch {
			case e.Package == module+"acceptance":
				passed[e.Test] = true
			case e.Package == module+"integration", strings.HasPrefix(e.Package, module+"integration/"):
				passed["integration"] = true
			default:
				passed["unit"] = true
			}
		}
	}
	required := []string{"unit", "integration"}
	for _, id := range ids {
		required = append(required, "Test"+id)
	}
	missing := 0
	for _, name := range required {
		if !passed[name] {
			fmt.Fprintln(report, "MISSING", name)
			missing++
		} else {
			fmt.Fprintln(report, "PASS", name)
		}
	}
	var parts []string
	if len(problems) != 0 {
		sort.Slice(problems, func(i, j int) bool {
			a, b := problems[i], problems[j]
			if a.pkg != b.pkg {
				return a.pkg < b.pkg
			}
			if a.test != b.test {
				return a.test < b.test
			}
			return a.action < b.action
		})
		lines := make([]string, len(problems))
		for i, p := range problems {
			lines[i] = p.String()
		}
		parts = append(parts, fmt.Sprintf("%d skipped or failed:\n%s", len(problems), strings.Join(lines, "\n")))
	}
	if missing != 0 {
		parts = append(parts, fmt.Sprintf("%d required results missing", missing))
	}
	if len(parts) != 0 {
		return fmt.Errorf("%s", strings.Join(parts, "\n"))
	}
	return nil
}

func run(args []string, report io.Writer) error {
	if len(args) > 1 {
		return fmt.Errorf("usage: check-goals [test-json-file]")
	}
	doc, err := os.ReadFile("docs/GOALS.md")
	if err != nil {
		return err
	}
	ids, err := goals(doc)
	if err != nil {
		return err
	}
	var events io.Reader
	if len(args) == 1 {
		if args[0] == "-" {
			events = os.Stdin
		} else {
			f, err := os.Open(args[0])
			if err != nil {
				return err
			}
			defer f.Close()
			events = f
		}
	} else {
		cmd := exec.Command("go", "test", "-count=1", "-json", "./...")
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			// Name every failed and skipped test, not only that the run failed.
			if len(out) != 0 {
				if cerr := check(ids, bytes.NewReader(out), report); cerr != nil {
					return fmt.Errorf("test suite failed: %w\n%v", err, cerr)
				}
			}
			return fmt.Errorf("test suite failed: %w; run make test for details", err)
		}
		events = bytes.NewReader(out)
	}
	return check(ids, events, report)
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "RELEASE BLOCKED:", err)
		os.Exit(1)
	}
	fmt.Println("Required tests passed. Independent outcome validation still required.")
}
