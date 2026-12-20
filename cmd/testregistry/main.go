package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

var errStale = errors.New("stale requirement rows")

func run(args []string, out io.Writer) error {
	fl := flag.NewFlagSet("testregistry", flag.ContinueOnError)
	fl.SetOutput(out)
	root := fl.String("root", ".", "the module root holding "+registryFile)
	listStale := fl.Bool("stale", false, "list the rows whose test no longer exists and the requirement rows whose SPEC statement or story criterion does not exist, and write nothing")
	storyDir := fl.String("stories", "", "a directory of story files (satelle story export) to find story criteria in")
	criteriaHeading := fl.String("criteria", "Acceptance criteria", "the heading of the story section whose list items are the criteria AC1, AC2, ... (the story kind's criteria)")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if fl.NArg() != 0 {
		return fmt.Errorf("usage: testregistry [-root DIR] [-stale [-stories DIR [-criteria HEADING]]]")
	}
	previous, exists, err := readRegistry(*root)
	if err != nil {
		return err
	}
	if *listStale {
		if !exists {
			return fmt.Errorf("no %s under %s: run testregistry first", registryFile, *root)
		}
		s, err := readSpec(filepath.Join(*root, "docs", "SPEC.md"))
		if err != nil {
			return err
		}
		var st stories
		if *storyDir != "" {
			if st, err = readStories(*storyDir, *criteriaHeading); err != nil {
				return err
			}
		}
		lines, err := missingTests(*root, previous)
		if err != nil {
			return err
		}
		lines = append(lines, stale(previous, s, st)...)
		for _, l := range lines {
			fmt.Fprintln(out, l)
		}
		if len(lines) != 0 {
			return fmt.Errorf("%w: %d", errStale, len(lines))
		}
		return nil
	}
	tests, err := scan(*root)
	if err != nil {
		return err
	}
	rows := generate(tests, previous)
	if err := os.WriteFile(filepath.Join(*root, registryFile), format(rows), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s: %d tests\n", registryFile, len(rows))
	return nil
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "testregistry:", err)
		os.Exit(1)
	}
}
