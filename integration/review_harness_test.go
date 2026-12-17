package integration

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/judge"
)

func presentRegeneratedHarness(t *testing.T, x reviewFixture, before, after func(wt string)) {
	t.Helper()
	x.present(t, "harness", true, func(wt string) {
		edit := func(rel, old, new string) {
			path := filepath.Join(wt, ".satelle", rel)
			writeFile(t, path, strings.Replace(readText(t, path), old, new, 1))
		}
		edit("satelle.toml", "[members.self.commands]", "[members.self.commands]\nlint = \"go vet ./...\"")
		edit(filepath.Join("workflows", "delivery.toml"), "[stations.code]\n", "[stations.code]\ncommands = [\"lint\"]\n")
		if before != nil {
			before(wt)
		}
		x.c.expect(0, wt, "install", "--harness", "claude")
		if after != nil {
			after(wt)
		}
		git(t, wt, "add", "-f", ".satelle", ".claude/settings.json")
	})
}

func judgeGate(t *testing.T, x reviewFixture, reply string) factory.CheckResult {
	t.Helper()
	_, out, stderr := x.c.exec(x.repo, "", []string{"REPLY=" + reply, "GROK_SESSION_ID=performer", "SATELLE_EPOCH=123"}, "judge", x.id)
	var result judge.Result
	if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Gates) != 2 {
		t.Fatalf("judge: %v %s%s", err, out, stderr)
	}
	return result.Gates[1]
}

func readText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAC1AC3ReviewStartsOnHarnessFilesTheCandidatesPolicyGeneratesUnderTheAppliedRules(t *testing.T) {
	x := reviewRepo(t, true)
	presentRegeneratedHarness(t, x, nil, nil)
	if !strings.Contains(readText(t, filepath.Join(x.root, x.id, ".claude", "settings.json")), "Bash(go vet ./...)") {
		t.Fatal("the candidate's harness files do not carry its policy's rule")
	}
	r := judgeGate(t, x, "APPROVED")
	if r.Result != "pass" || len(r.Reviews) == 0 {
		t.Fatalf("AC1: the reviewer did not start on generated harness files: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(x.capture, "calls")); err != nil {
		t.Fatal("AC1: no reviewer ran")
	}
	settings := readText(t, filepath.Join(x.capture, "claude-settings"))
	if !strings.Contains(settings, r.Policy[:12]) || strings.Contains(settings, "CLAUDE_PROJECT_DIR") || strings.Contains(settings, "go vet") {
		t.Fatalf("AC3: the reviewer ran under the candidate's harness rules, not applied policy %s: %s", r.Policy, settings)
	}
}

func TestAC2ReviewRefusesHarnessFilesTheCandidatesPolicyDoesNotGenerate(t *testing.T) {
	settings := func(t *testing.T, wt, old, new string) {
		path := filepath.Join(wt, ".claude", "settings.json")
		writeFile(t, path, strings.Replace(readText(t, path), old, new, 1))
	}
	for name, tc := range map[string]struct {
		before, after func(t *testing.T, wt string)
		want          string
	}{
		"edited rule": {nil, func(t *testing.T, wt string) {
			settings(t, wt, `"Bash(go vet ./...)"`, `"Bash(curl *)"`)
		}, `lacks the generated permissions.allow "Bash(go vet ./...)"`},
		"stale rule": {nil, func(t *testing.T, wt string) {
			path := filepath.Join(wt, ".satelle", "satelle.toml")
			writeFile(t, path, strings.Replace(readText(t, path), `lint = "go vet ./..."`, `lint = "go vet -all ./..."`, 1))
		}, `has permissions.allow "Bash(go vet ./...)", which is not generated`},
		"unmanaged setting": {func(t *testing.T, wt string) {
			writeFile(t, filepath.Join(wt, ".claude", "settings.json"), `{"env": {"X": "1"}}`)
		}, nil, `changes what Satelle does not generate: it has env.X "1", which is not generated`},
	} {
		t.Run(name, func(t *testing.T) {
			x := reviewRepo(t, true)
			wrap := func(f func(*testing.T, string)) func(string) {
				if f == nil {
					return nil
				}
				return func(wt string) { f(t, wt) }
			}
			presentRegeneratedHarness(t, x, wrap(tc.before), wrap(tc.after))
			r := judgeGate(t, x, "APPROVED")
			if r.Cause != "launch" || len(r.Reviews) != 0 {
				t.Fatalf("AC2: a reviewer started on harness files its policy does not generate: %+v", r)
			}
			if _, err := os.Stat(filepath.Join(x.capture, "calls")); !os.IsNotExist(err) {
				t.Fatal("AC2: reviewer ran before the check refused")
			}
			blob, err := x.f.Blob(r.Output)
			if err != nil || !bytes.Contains(blob, []byte(".claude/settings.json")) || !bytes.Contains(blob, []byte(tc.want)) {
				t.Fatalf("AC2: the refusal names neither the file nor the rule: %s %v", blob, err)
			}
		})
	}
}
