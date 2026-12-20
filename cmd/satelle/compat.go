package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/replica"
)

const candidateTimeout = 2 * time.Minute

type validateReport struct {
	Revision    string             `json:"revision,omitempty"`
	Version     string             `json:"version"`
	Diagnostics kernel.Diagnostics `json:"diagnostics"`
	Error       string             `json:"error,omitempty"`
	Unavailable string             `json:"unavailable,omitempty"`
}

func printValidateJSON(repo, rev string, auth kernel.Authority, ledger *factory.State, runtime string, evidence *factory.State) error {
	report := validateReport{Revision: rev, Version: Version, Diagnostics: kernel.Diagnostics{}}
	_, ds, unavailable, err := validationChecksWith(repo, rev, auth, ledger, runtime, evidence)
	if err == nil {
		ds = append(ds, cycleDiagnostics(evidence)...)
	}
	report.Unavailable = unavailable
	if ds != nil {
		report.Diagnostics = ds
	}
	if err != nil {
		report.Error = err.Error()
	}
	if perr := printJSON(report); perr != nil {
		return perr
	}
	switch {
	case err != nil:
		return exitStatus(1)
	case ds.HasErrors():
		return exitStatus(2)
	}
	return nil
}

func currentDiagnostics(control, rev string, auth kernel.Authority, state *factory.State) (kernel.Diagnostics, error) {
	_, ds, err := validationChecks(control, rev, auth, state)
	if err != nil {
		return nil, err
	}
	return append(ds, cycleDiagnostics(state)...), nil
}

type compatResult struct {
	Revision string
	Current  kernel.Diagnostics
	Fresh    kernel.Diagnostics
}

func diagnosticIdentity(d kernel.Diagnostic) string {
	return d.File + "\x00" + d.Location + "\x00" + d.Message
}

func freshErrors(current, candidate kernel.Diagnostics) kernel.Diagnostics {
	known := map[string]bool{}
	for _, d := range current.Errors() {
		known[diagnosticIdentity(d)] = true
	}
	var out kernel.Diagnostics
	for _, d := range candidate.Errors() {
		if !known[diagnosticIdentity(d)] {
			out = append(out, d)
		}
	}
	return out
}

func controlState(control string) (*factory.State, error) {
	s, err := replica.Snapshot(filepath.Join(control, ".satelle", "runtime"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return s, err
}

func appliedRevisionOf(s *factory.State) string {
	if s == nil || s.Policy == nil {
		return ""
	}
	return s.Policy.Revision
}

func checkCandidate(ctx context.Context, control, rev, bin string) (compatResult, error) {
	state, err := controlState(control)
	if err != nil {
		return compatResult{}, &currentUnreadable{err}
	}
	if rev == "" {
		rev = appliedRevisionOf(state)
	}
	if rev == "" {
		return compatResult{}, errors.New("no policy is applied in " + control + ": nothing to check the candidate against (pass --rev)")
	}
	var auth kernel.Authority
	if state != nil {
		auth = state.Authority
	}
	current, err := currentDiagnostics(control, rev, auth, state)
	if err != nil {
		return compatResult{}, &currentUnreadable{fmt.Errorf("this build cannot read the policy at %s: %w", short(rev), err)}
	}
	candidate, err := candidateDiagnostics(ctx, bin, control, rev)
	if err != nil {
		return compatResult{}, err
	}
	return compatResult{Revision: rev, Current: current, Fresh: freshErrors(current, candidate)}, nil
}

func candidateEnv() []string {
	var env []string
	for _, v := range os.Environ() {
		name, _, _ := strings.Cut(v, "=")
		switch name {
		case "SATELLE_ITEM", "SATELLE_EPOCH", "SATELLE_SESSION", hook.SessionDirEnv:
			continue
		}
		env = append(env, v)
	}
	return env
}

func candidateDiagnostics(ctx context.Context, bin, control, rev string) (kernel.Diagnostics, error) {
	ctx, cancel := context.WithTimeout(ctx, candidateTimeout)
	defer cancel()
	run := func(args ...string) ([]byte, []byte, error) {
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir, cmd.Env = control, candidateEnv()
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		return stdout.Bytes(), stderr.Bytes(), err
	}
	out, _, err := run("validate", "--rev", rev, "--json")
	if ctx.Err() != nil {
		return nil, fmt.Errorf("the candidate %s did not validate the policy at %s within %s", bin, short(rev), candidateTimeout)
	}
	var report validateReport
	if jerr := json.Unmarshal(out, &report); jerr == nil {
		if report.Error != "" {
			return kernel.Diagnostics{rejection(rev, "the candidate cannot read the policy: "+report.Error)}, nil
		}
		return report.Diagnostics, nil
	}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return nil, fmt.Errorf("the candidate %s cannot run: %w", bin, err)
	}
	out, errOut, err := run("validate", "--rev", rev)
	if ctx.Err() != nil {
		return nil, fmt.Errorf("the candidate %s did not validate the policy at %s within %s", bin, short(rev), candidateTimeout)
	}
	if err == nil {
		return nil, nil
	}
	if !errors.As(err, &exitErr) {
		return nil, fmt.Errorf("the candidate %s cannot run: %w", bin, err)
	}
	text := strings.TrimSpace(string(errOut))
	if text == "" {
		text = strings.TrimSpace(string(out))
	}
	return kernel.Diagnostics{rejection(rev, text)}, nil
}

func rejection(rev, text string) kernel.Diagnostic {
	return kernel.Diagnostic{Severity: kernel.SeverityError, File: ".satelle", Location: "revision " + short(rev), Message: text,
		Consequence: "the candidate refuses the applied policy", Suggestion: "keep the rule an advisory until the policy is migrated (satelle help kaikaku)"}
}

var mergedStory = regexp.MustCompile(`^Merge ([a-z]+_[0-9a-f]+)(?::|$)`)

func mergedStories(dir, base string) []string {
	if base == "" {
		return nil
	}
	out, err := gitx.Run(dir, "log", "--first-parent", "--merges", "--reverse", "--format=%s", base+"..HEAD")
	if err != nil {
		return nil
	}
	var ids []string
	for line := range strings.Lines(out) {
		if m := mergedStory.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			ids = append(ids, m[1])
		}
	}
	return ids
}

func introducedBy(stories []string) string {
	switch len(stories) {
	case 0:
		return "introduced by this revision"
	case 1:
		return "introduced by " + stories[0]
	}
	return "introduced by one of " + strings.Join(stories, ", ") + " (the train's isolation names which)"
}

func reportCandidate(w io.Writer, bin string, res compatResult, stories []string) error {
	if len(res.Fresh) == 0 {
		fmt.Fprintf(w, "compatible: the candidate %s reports no error on the applied policy %s that this build (%s) does not\n", bin, short(res.Revision), Version)
		return nil
	}
	by := introducedBy(stories)
	for _, d := range res.Fresh {
		fmt.Fprintf(w, "SATELLE-FINDING policy-compat the candidate rejects the applied policy %s, %s: %s\n", short(res.Revision), by, d.String())
	}
	fmt.Fprintf(w, "incompatible: the candidate %s reports %d error(s) on the applied policy %s that this build (%s) does not, %s; report a new rule as an advisory naming the release it becomes an error in (satelle help kaikaku, COMPATIBILITY)\n",
		bin, len(res.Fresh), short(res.Revision), Version, by)
	return exitStatus(2)
}

func candidateCommand(ctx context.Context, bin, control, rev, base string) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	if control == "" {
		control = os.Getenv("SATELLE_CONTROL")
	}
	if control == "" {
		project, err := findProject(cwd)
		if err != nil {
			return err
		}
		if project == "" {
			return errors.New("validate --candidate needs the control checkout: run it there, or pass --control or SATELLE_CONTROL")
		}
		control = filepath.Dir(project)
	}
	if rev == "" {
		rev = os.Getenv("SATELLE_POLICY")
	}
	if base == "" {
		base = os.Getenv("SATELLE_BASE")
	}
	if abs, err := filepath.Abs(bin); err == nil {
		bin = abs
	}
	res, err := checkCandidate(ctx, control, rev, bin)
	if err != nil {
		return err
	}
	return reportCandidate(os.Stdout, bin, res, mergedStories(cwd, base))
}

func admitBuild(ctx context.Context, control, rev, bin string) error {
	res, err := checkCandidate(ctx, control, rev, bin)
	var current *currentUnreadable
	switch {
	case errors.As(err, &current):
		return nil
	case err != nil:
		return err
	case len(res.Fresh) > 0:
		return res.Fresh
	}
	return nil
}

type currentUnreadable struct{ err error }

func (e *currentUnreadable) Error() string { return e.err.Error() }
func (e *currentUnreadable) Unwrap() error { return e.err }

var invalidCache struct {
	sync.Mutex
	key     string
	at      time.Time
	invalid *frame.InvalidPolicy
}

func appliedInvalid(s *factory.State, project string) *frame.InvalidPolicy {
	if project == "" || s == nil || s.Policy == nil || s.Policy.Revision == "" {
		return nil
	}
	control := filepath.Dir(project)
	key := control + " " + s.Policy.Revision
	invalidCache.Lock()
	defer invalidCache.Unlock()
	if invalidCache.key == key && time.Since(invalidCache.at) < 30*time.Second {
		return invalidCache.invalid
	}
	_, ds, err := validationChecks(control, s.Policy.Revision, s.Authority, s)
	var invalid *frame.InvalidPolicy
	if err == nil {
		invalid = frame.InvalidOf(s.Policy.Revision, Version, ds)
	}
	invalidCache.key, invalidCache.at, invalidCache.invalid = key, time.Now(), invalid
	return invalid
}
