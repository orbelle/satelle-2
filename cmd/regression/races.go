package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
)

const (
	raceStart     = "WARNING: DATA RACE"
	raceEnd       = "=================="
	maxRaceReport = 60
)

type DataRace struct {
	Package string
	Test    string
	Report  string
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
		var e testEvent
		if json.Unmarshal(scanner.Bytes(), &e) == nil && e.Package != "" {
			each(e)
		}
	}
	return scanner.Err()
}

func DataRaces(r io.Reader) ([]DataRace, error) {
	var out []DataRace
	open := map[string]*DataRace{}
	lines := map[string][]string{}
	err := scanEvents(r, func(e testEvent) {
		if e.Action != "output" {
			return
		}
		line := strings.TrimRight(e.Output, "\n")
		race := open[e.Package]
		switch {
		case race == nil && strings.TrimSpace(line) == raceStart:
			open[e.Package] = &DataRace{Package: e.Package, Test: e.Test}
			lines[e.Package] = []string{line}
		case race != nil && strings.TrimSpace(line) == raceEnd:
			race.Report = strings.Join(lines[e.Package], "\n")
			out = append(out, *race)
			delete(open, e.Package)
		case race != nil:
			if race.Test == "" {
				race.Test = e.Test
			}
			if len(lines[e.Package]) < maxRaceReport {
				lines[e.Package] = append(lines[e.Package], line)
			}
		}
	})
	for pkg, race := range open {
		race.Report = strings.Join(lines[pkg], "\n")
		out = append(out, *race)
	}
	return out, err
}

func readResults(path string) ([]Failure, []DataRace, error) {
	if path == "" {
		return nil, nil, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	failures, err := Failures(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	races, err := DataRaces(bytes.NewReader(raw))
	return failures, races, err
}

type TestRun struct {
	Package string
	Test    string
	Result  string
}

func Ran(r io.Reader) ([]TestRun, error) {
	var out []TestRun
	err := scanEvents(r, func(e testEvent) {
		if e.Test == "" || strings.Contains(e.Test, "/") {
			return
		}
		if e.Action == "pass" || e.Action == "fail" || e.Action == "skip" {
			out = append(out, TestRun{Package: e.Package, Test: e.Test, Result: e.Action})
		}
	})
	slices.SortFunc(out, func(a, b TestRun) int {
		if c := strings.Compare(a.Package, b.Package); c != 0 {
			return c
		}
		return strings.Compare(a.Test, b.Test)
	})
	return out, err
}

func RanSummary(runs []TestRun) string {
	packages := map[string]bool{}
	for _, r := range runs {
		packages[r.Package] = true
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Tests that ran under the race detector\n\n%d tests in %d packages ran under `go test -race`; every other package and the integration package ran without it.\n\n", len(runs), len(packages))
	b.WriteString("<details><summary>The tests run under the race detector</summary>\n\n")
	for _, r := range runs {
		fmt.Fprintf(&b, "- `%s` %s: %s\n", r.Package, r.Test, r.Result)
	}
	b.WriteString("\n</details>\n")
	return b.String()
}

func ran(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("ran", flag.ContinueOnError)
	results := fs.String("results", "", "the go test -race -json output")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *results == "" {
		return errors.New("ran needs -results")
	}
	f, err := os.Open(*results)
	if err != nil {
		return err
	}
	defer f.Close()
	runs, err := Ran(f)
	if err != nil {
		return err
	}
	_, err = io.WriteString(stdout, RanSummary(runs))
	return err
}
