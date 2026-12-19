package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/tui"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func packControl(t *testing.T, pack string) (string, string) {
	t.Helper()
	control := t.TempDir()
	gitIn(t, control, "init", "-q", "-b", "main")
	src, err := fs.Sub(policy.Packs, "packs/"+pack)
	if err != nil {
		t.Fatal(err)
	}
	err = fs.WalkDir(src, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(src, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(control, ".satelle", filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, control, "add", ".")
	gitIn(t, control, "commit", "-q", "-m", pack)
	return control, gitIn(t, control, "rev-parse", "HEAD")
}

const unbuiltDelivery = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "backlog"

[stations]
backlog = { gates = ["story-shape"], return = "backlog", rounds = 2, next = "plan" }
plan = { gates = ["story-shape"], outputs = ["plan"], return = "backlog", rounds = 2, next = "code" }
unit = { gates = ["unit", "vet"], return = "code", rounds = 3, next = "pr" }
pr = { action = "rebase", command = "pr", gates = ["unit", "vet"], return = "code", rounds = 2, next = "approval" }
approval = { gates = ["cold-review", "approve"], return = "code", rounds = 3, next = "approved" }
approved = { action = "deploy", next = "done" }
done = { terminal = true }

[stations.code]
role = "developer"
agent = "claude"
skill = "coder"
worktree = true
scope.write = ["**"]
scope.deny = [".satelle/**"]
commands = ["test", "vet"]
gates = ["scope"]
return = "code"
rounds = 3
next = "unit"
`

func invalidControl(t *testing.T) (string, string) {
	t.Helper()
	control, _ := packControl(t, "jidoka-delivery")
	if err := os.WriteFile(filepath.Join(control, ".satelle", "workflows", "delivery.toml"), []byte(unbuiltDelivery), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, control, "commit", "-q", "-am", "unbuilt stations")
	return control, gitIn(t, control, "rev-parse", "HEAD")
}

func fakeCandidate(t *testing.T, script string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "satelle")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func jsonCandidate(t *testing.T, ds kernel.Diagnostics) string {
	t.Helper()
	data, err := json.Marshal(validateReport{Version: "2.9.0", Diagnostics: ds})
	if err != nil {
		t.Fatal(err)
	}
	report := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(report, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return fakeCandidate(t, `case "$*" in *--json*) cat '`+report+`'; exit 2;; esac; exit 9`+"\n")
}

var tightened = kernel.Diagnostic{Severity: kernel.SeverityError, File: ".satelle/workflows/release.toml", Location: `flow.stations["approved-prs"].select.workflow`,
	Message: "ambiguous selection: workflows delivery, driven", Consequence: "c", Suggestion: "set select.workflow"}

func mergedMember(t *testing.T, story string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "base")
	base := gitIn(t, dir, "rev-parse", "HEAD")
	gitIn(t, dir, "checkout", "-q", "-b", "story")
	if err := os.WriteFile(filepath.Join(dir, "b"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "tighten")
	gitIn(t, dir, "checkout", "-q", "main")
	gitIn(t, dir, "merge", "-q", "--no-ff", "-m", "Merge "+story+": Tighten the select rule", "story")
	return dir, base
}

func TestAC1ACandidateReportingAnErrorThisBuildDoesNotFailsNamingTheDiagnosticAndTheStory(t *testing.T) {
	control, rev := packControl(t, "release-train")
	_, current, err := validationChecks(control, rev, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	same, err := checkCandidate(t.Context(), control, rev, jsonCandidate(t, current))
	if err != nil || len(same.Fresh) != 0 {
		t.Fatalf("a candidate reporting what this build reports: %+v %v", same, err)
	}
	var out bytes.Buffer
	if err := reportCandidate(&out, "cand", same, nil); err != nil || !strings.Contains(out.String(), "compatible") {
		t.Fatalf("%v %s", err, out.String())
	}
	bin := jsonCandidate(t, append(append(kernel.Diagnostics{}, current...), tightened))
	res, err := checkCandidate(t.Context(), control, rev, bin)
	if err != nil || len(res.Fresh) != 1 || res.Fresh[0].Message != tightened.Message || res.Revision != rev {
		t.Fatalf("fresh %+v %v", res, err)
	}
	member, base := mergedMember(t, "sto_b609940b")
	out.Reset()
	err = reportCandidate(&out, bin, res, mergedStories(member, base))
	if err != exitStatus(2) {
		t.Fatalf("exit %v", err)
	}
	for _, want := range []string{"SATELLE-FINDING policy-compat", tightened.Message, tightened.Location, "introduced by sto_b609940b", "incompatible", short(rev)} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in:\n%s", want, out.String())
		}
	}
	out.Reset()
	_ = reportCandidate(&out, bin, res, []string{"sto_aaaaaaaa", "sto_bbbbbbbb"})
	if !strings.Contains(out.String(), "one of sto_aaaaaaaa, sto_bbbbbbbb") {
		t.Fatalf("several stories:\n%s", out.String())
	}
}

func TestAC1ACandidateWithoutJSONIsJudgedByItsExitStatus(t *testing.T) {
	control, rev := packControl(t, "release-train")
	rejecting := fakeCandidate(t, `case "$*" in *--json*) echo "flag provided but not defined: -json" >&2; exit 2;; esac; echo "error: .satelle/x.toml:y: refused" >&2; exit 2`+"\n")
	res, err := checkCandidate(t.Context(), control, rev, rejecting)
	if err != nil || len(res.Fresh) != 1 || !strings.Contains(res.Fresh[0].String(), "refused") {
		t.Fatalf("%+v %v", res, err)
	}
	accepting := fakeCandidate(t, `case "$*" in *--json*) echo "flag provided but not defined: -json" >&2; exit 2;; esac; echo valid; exit 0`+"\n")
	if res, err := checkCandidate(t.Context(), control, rev, accepting); err != nil || len(res.Fresh) != 0 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestAC3TheServeAdmissionRefusesABuildThatRejectsTheAppliedPolicy(t *testing.T) {
	control, rev := packControl(t, "release-train")
	_, current, err := validationChecks(control, rev, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := admitBuild(t.Context(), control, rev, jsonCandidate(t, current)); err != nil {
		t.Fatalf("a compatible build was refused: %v", err)
	}
	err = admitBuild(t.Context(), control, rev, jsonCandidate(t, append(append(kernel.Diagnostics{}, current...), tightened)))
	if err == nil || !strings.Contains(err.Error(), tightened.Message) {
		t.Fatalf("an incompatible build was admitted: %v", err)
	}
}

func TestAC4StatusSaysTheAppliedPolicyIsInvalidOnItsFirstLines(t *testing.T) {
	control, rev := invalidControl(t)
	s := &factory.State{Items: map[string]*factory.Item{}, Policy: &factory.AppliedPolicy{Revision: rev, Branch: "main"}}
	fr, err := monitorFrame(s, filepath.Join(control, ".satelle"), "")
	if err != nil {
		t.Fatal(err)
	}
	if fr.Invalid == nil || fr.Invalid.Revision != rev || len(fr.Invalid.Diagnostics) != 3 {
		t.Fatalf("invalid %+v", fr.Invalid)
	}
	lines := tui.Render(fr, tui.View{}, 80, 0)
	n := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "  policy "+rev[:6]) })
	if n < 3 {
		t.Fatalf("the header is not below the invalid policy:\n%s", strings.Join(lines, "\n"))
	}
	head := strings.Join(lines[:n], "\n")
	if !strings.HasPrefix(lines[0], "POLICY INVALID: the applied policy "+rev[:12]+" has 3 error(s)") ||
		!strings.Contains(strings.Join(strings.Fields(head), ""), strings.Join(strings.Fields(fr.Invalid.Diagnostics[0].Message), "")) ||
		!strings.Contains(head, "  error: .satelle/workflows/delivery.toml:") || !strings.Contains(head, "  repair: ") {
		t.Fatalf("first lines:\n%s", head)
	}
	for _, l := range lines {
		if len(l) > 80 {
			t.Fatalf("line wider than the status: %q", l)
		}
	}
	valid, vrev := packControl(t, "release-train")
	ok := &factory.State{Items: map[string]*factory.Item{}, Policy: &factory.AppliedPolicy{Revision: vrev, Branch: "main"}}
	if fr, err := monitorFrame(ok, filepath.Join(valid, ".satelle"), ""); err != nil || fr.Invalid != nil {
		t.Fatalf("a valid applied policy reported invalid: %+v %v", fr.Invalid, err)
	}
}

func TestAC4FactoryDoctorSaysTheAppliedPolicyIsInvalidOnItsFirstLines(t *testing.T) {
	control, rev := invalidControl(t)
	_, ds, err := validationChecks(control, rev, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := &factoryHost{control: control, rev: rev, applied: true, diags: ds}
	var out bytes.Buffer
	printDoctor(&out, h.invalid(), []hostCheck{pass("control", "origin", "ok")})
	lines := strings.Split(out.String(), "\n")
	if !strings.HasPrefix(lines[0], "POLICY INVALID: the applied policy "+rev[:12]) || !strings.HasPrefix(lines[1], "  error: ") ||
		!strings.HasPrefix(lines[2], "  repair: ") || !strings.Contains(out.String(), "factory doctor: 1 pass") {
		t.Fatalf("doctor:\n%s", out.String())
	}
	h.applied = false
	if h.invalid() != nil {
		t.Fatal("a policy not yet applied is reported as the applied one")
	}
}
