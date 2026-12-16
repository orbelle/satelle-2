package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/policy"
)

// The claude harness files (.claude/settings.json and
// .satelle/harness/claude.manifest) are generated from the policy and
// tracked. They are part of the change that changes the policy: the process
// story runs satelle install --harness claude in its worktree and commits them
// with the policy; satelle validate refuses a tree whose committed files
// differ from what its policy generates (drift); and satelle policy apply,
// which only records the revision, refuses a drifted revision and never
// writes them in the control checkout, so git pull and git merge --ff-only
// keep working there.

// harnessFix is the repair every drift message names.
const harnessFix = "run satelle install --harness claude and commit"

// harnessFilesAt reads the generated files committed at commit, or from the
// working tree when commit is "" (nil: absent).
func harnessFilesAt(repo, commit string) (settings, manifest []byte, err error) {
	read := func(rel string) ([]byte, error) {
		if commit == "" {
			b, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(rel)))
			if os.IsNotExist(err) {
				return nil, nil
			}
			return b, err
		}
		listed, err := gitx.Raw(repo, nil, "ls-tree", "--full-tree", "--name-only", commit, "--", rel)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(string(listed)) == "" {
			return nil, nil
		}
		b, err := gitx.Raw(repo, nil, "cat-file", "blob", commit+":"+rel)
		if b == nil && err == nil {
			b = []byte{}
		}
		return b, err
	}
	if settings, err = read(hook.SettingsFile); err != nil {
		return nil, nil, err
	}
	manifest, err = read(hook.ManifestFile)
	return settings, manifest, err
}

// harnessDrift checks the generated files of the tree at commit ("" for the
// working tree) against p. checked is false when the tree carries no manifest
// a policy was generated into (not installed, or a blank install). A file
// that cannot be read is an error with checked true: the check fails closed.
func harnessDrift(repo, commit string, p *policy.Policy) (drift []string, checked bool, err error) {
	settings, manifest, err := harnessFilesAt(repo, commit)
	if err != nil {
		return nil, true, fmt.Errorf("read the claude harness files: %w", err)
	}
	return hook.Drift(settings, manifest, p, gitOrigin(repo))
}

// validateHarness is satelle validate's drift check (AC2 of sto_b1a7c306).
// With --rev it reads the files of the commit policy.Validate resolved
// (p.Revision), never resolving rev a second time.
func validateHarness(repo, rev string, p *policy.Policy) error {
	commit := ""
	if rev != "" {
		if commit = p.Revision; commit == "" {
			return fmt.Errorf("the policy at %s carries no resolved commit; cannot check its claude harness files", rev)
		}
	}
	drift, checked, err := harnessDrift(repo, commit, p)
	switch {
	case err != nil:
		return fmt.Errorf("the claude harness files cannot be checked against this tree's policy: %w; fix it, then %s", err, harnessFix)
	case !checked, len(drift) == 0:
		return nil
	}
	return fmt.Errorf("harness drift: %s differ from what this tree's policy generates; %s (in the process story's worktree, with the policy change)", strings.Join(drift, ", "), harnessFix)
}

// applyHarness is the check policy apply makes on the policy it is applying,
// at the one commit it resolved (p.Revision), before the ledger or any file
// changes. When that commit carries generated harness files (a manifest a
// policy was generated into), they must be exactly what its policy
// generates, or the apply is refused (err is non-nil). Then committed is true
// and apply writes no tracked file. Otherwise (not installed, untracked, or a
// blank install's manifest at the first apply) committed is false and the
// files are regenerated in place after the apply, as before.
func applyHarness(repo string, p *policy.Policy) (committed bool, err error) {
	commit := short(p.Revision)
	if p.Revision == "" {
		return false, errors.New("the policy being applied carries no resolved commit; cannot check its claude harness files")
	}
	drift, checked, err := harnessDrift(repo, p.Revision, p)
	switch {
	case err != nil:
		return true, fmt.Errorf("the claude harness files at %s cannot be checked against its policy: %w; nothing was applied: a process story must fix them with the policy (in its worktree, %s)", commit, err, harnessFix)
	case !checked:
		return false, nil
	case len(drift) > 0:
		return true, fmt.Errorf("harness drift at %s: %s differ from what its policy generates; nothing was applied: a process story must commit them with the policy (in its worktree, %s), then apply the merged revision", commit, strings.Join(drift, ", "), harnessFix)
	}
	return true, nil
}

// afterApplyHarness runs after a successful apply of a revision whose harness
// files are committed: it writes only the launch settings (runtime, never
// tracked) and reports whether the control checkout already holds the
// revision's files. It writes no tracked file.
func afterApplyHarness(repo, rev string, w io.Writer) {
	opts := installOptions(repo)
	var err error
	if opts.Policy, err = policy.Load(repo, rev); err != nil {
		fmt.Fprintf(w, "warning: claude harness: %v\n", err)
		return
	}
	if !opts.Policy.Requires("claude") {
		fmt.Fprintf(w, "harness claude is no longer required (required: %s), but the claude harness files are committed at %s; a process story removes them with satelle install in its worktree\n", orNoneList(opts.Policy.RequiredHarnesses()), short(opts.Policy.Revision))
		return
	}
	if _, err := hook.LaunchSettings(repo, opts.Policy, opts.Origin); err != nil {
		fmt.Fprintf(w, "warning: the policy is applied, but its launch settings were not written: %v; run satelle install --harness claude\n", err)
	}
	if path, err := hook.OrchestratorSettings(repo, opts.Policy); err != nil {
		fmt.Fprintf(w, "warning: the policy is applied, but its orchestrator settings were not written: %v; run satelle install\n", err)
	} else {
		fmt.Fprintf(w, "wrote the orchestrator settings %s (start it with satelle orchestrate)\n", path)
	}
	want, wantManifest, err := harnessFilesAt(repo, opts.Policy.Revision)
	if err != nil {
		fmt.Fprintf(w, "warning: claude harness: %v\n", err)
		return
	}
	have, haveManifest, err := harnessFilesAt(repo, "")
	if err != nil {
		fmt.Fprintf(w, "warning: claude harness: %v\n", err)
		return
	}
	var behind []string
	if !bytes.Equal(want, have) {
		behind = append(behind, hook.SettingsFile)
	}
	if !bytes.Equal(wantManifest, haveManifest) {
		behind = append(behind, hook.ManifestFile)
	}
	if len(behind) == 0 {
		fmt.Fprintf(w, "the claude harness files committed at %s match its policy; nothing written\n", short(opts.Policy.Revision))
		return
	}
	fmt.Fprintf(w, "the claude harness files committed at %s match its policy, but this checkout's %s differ from them; nothing written: update the checkout (git merge --ff-only)\n", short(opts.Policy.Revision), strings.Join(behind, ", "))
}

func short(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}
