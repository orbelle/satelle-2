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

func check(ids []string, events io.Reader, report io.Writer) error {
	passed := map[string]bool{}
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
		case "fail", "skip":
			return fmt.Errorf("%s: %s %s", e.Action, e.Package, e.Test)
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
	if missing != 0 {
		return fmt.Errorf("%d required results missing", missing)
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
