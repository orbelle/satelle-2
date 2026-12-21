package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	checksWorkflow = "platforms.yml"
	checkedName    = "checked"
)

type pull struct {
	Number         int     `json:"number"`
	MergedAt       *string `json:"merged_at"`
	MergeCommitSHA string  `json:"merge_commit_sha"`
	HTMLURL        string  `json:"html_url"`
	Head           struct {
		SHA string `json:"sha"`
	} `json:"head"`
}

func MergedPull(pulls []pull, commit string) (pull, bool) {
	for _, p := range pulls {
		if p.MergedAt != nil && *p.MergedAt != "" && p.MergeCommitSHA == commit {
			return p, true
		}
	}
	return pull{}, false
}

func CheckedRun(tree string, runs []workflowRun, treeOf func(workflowRun) (string, error)) (workflowRun, bool) {
	for _, r := range runs {
		if r.Conclusion != "success" {
			continue
		}
		got, err := treeOf(r)
		if err == nil && strings.TrimSpace(got) == tree {
			return r, true
		}
	}
	return workflowRun{}, false
}

type Reuse struct {
	Checked bool
	Record  string
	Notes   string
}

func (r Reuse) Write(w io.Writer) {
	fmt.Fprintf(w, "checked=%t\n", r.Checked)
	fmt.Fprintf(w, "record=%s\n", r.Record)
	fmt.Fprintf(w, "notes=%s\n", r.Notes)
}

func Decide(commit, tree string, pulls []pull, runsOf func(pull) ([]workflowRun, error), artifactOf func(workflowRun) (string, string, error)) (Reuse, error) {
	pr, ok := MergedPull(pulls, commit)
	if !ok {
		return Reuse{Notes: fmt.Sprintf("Checks: no merged pull request has %s as its merge commit, so this release ran go test and the server load test on it.", commit)}, nil
	}
	runs, err := runsOf(pr)
	if err != nil {
		return Reuse{}, err
	}
	records := map[int64]string{}
	run, ok := CheckedRun(tree, runs, func(r workflowRun) (string, error) {
		t, record, err := artifactOf(r)
		records[r.ID] = record
		return t, err
	})
	if !ok || strings.TrimSpace(records[run.ID]) == "" {
		return Reuse{Notes: fmt.Sprintf("Checks: no passing Native platform checks run of pull request #%d checked tree %s of %s, so this release ran go test and the server load test on it.", pr.Number, tree, commit)}, nil
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, []byte(records[run.ID])); err != nil {
		return Reuse{Notes: fmt.Sprintf("Checks: the load record of run %d of pull request #%d is not JSON (%v), so this release ran go test and the server load test on %s.", run.ID, pr.Number, err, commit)}, nil
	}
	return Reuse{
		Checked: true,
		Record:  compact.String(),
		Notes: fmt.Sprintf("Checks: pull request #%d (%s) passed the native checks and the server load test in run %d (%s) on tree %s, the tree of %s, so this release reused them and did not run go test or the load test again.",
			pr.Number, pr.HTMLURL, run.ID, run.HTMLURL, tree, commit),
	}, nil
}

func checked(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("checked", flag.ContinueOnError)
	commit := fs.String("commit", "", "commit of main the release publishes")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *commit == "" {
		return fmt.Errorf("checked needs -commit")
	}
	full, err := command("git", "rev-parse", "--verify", *commit+"^{commit}")
	if err != nil {
		return err
	}
	tree, err := command("git", "rev-parse", "--verify", *commit+"^{tree}")
	if err != nil {
		return err
	}
	sha := strings.TrimSpace(string(full))
	out, err := command("gh", "api", "repos/{owner}/{repo}/commits/"+sha+"/pulls")
	if err != nil {
		return err
	}
	var pulls []pull
	if err := json.Unmarshal(out, &pulls); err != nil {
		return fmt.Errorf("reading the pull requests of %s: %w", sha, err)
	}
	reuse, err := Decide(sha, strings.TrimSpace(string(tree)), pulls, pullRuns, downloadChecked)
	if err != nil {
		return err
	}
	reuse.Write(stdout)
	return nil
}

func pullRuns(pr pull) ([]workflowRun, error) {
	var runs workflowRuns
	out, err := command("gh", "api", "repos/{owner}/{repo}/actions/workflows/"+checksWorkflow+"/runs?event=pull_request&status=success&per_page=20&head_sha="+pr.Head.SHA)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(out, &runs); err != nil {
		return nil, fmt.Errorf("reading the checks runs of pull request #%d: %w", pr.Number, err)
	}
	return runs.Runs, nil
}

func downloadChecked(r workflowRun) (string, string, error) {
	dir, err := os.MkdirTemp("", "checked-")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(dir)
	if _, err := command("gh", "run", "download", fmt.Sprint(r.ID), "-n", checkedName, "-D", dir); err != nil {
		return "", "", err
	}
	return readChecked(dir)
}

func readChecked(dir string) (string, string, error) {
	tree, err := os.ReadFile(filepath.Join(dir, "tree"))
	if err != nil {
		return "", "", err
	}
	record, err := os.ReadFile(filepath.Join(dir, "server-load.json"))
	if err != nil {
		return "", "", err
	}
	return string(tree), string(record), nil
}
